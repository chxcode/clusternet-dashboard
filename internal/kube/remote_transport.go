package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
)

// RemoteQuery describes namespaced GETs supported by the diagnostics UI.
// Neither arbitrary request paths nor arbitrary API parameters are accepted.
type RemoteQuery struct {
	Resource, Name, Container    string
	LabelSelector, FieldSelector string
	Log, Previous                bool
	TailLines                    int64
}

type remoteClusterAccess struct {
	Token   string              `json:"token"`
	Readers map[string][]string `json:"readers"`
	Hosts   []remoteHostAccess  `json:"hosts"`
}

type RemoteTransport struct {
	parent   *url.URL
	client   *http.Client
	clusters map[string]remoteClusterAccess
}

// The mounted Secret is read once. Restart after replacing credentials or ACLs.
func NewRemoteTransport(parent *rest.Config, credentialsPath string) (*RemoteTransport, error) {
	if credentialsPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(credentialsPath)
	if err != nil {
		return nil, errors.New("cannot read remote diagnostics credentials file")
	}
	var config struct {
		Clusters map[string]remoteClusterAccess `json:"clusters"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&config) != nil || dec.Decode(new(any)) != io.EOF || len(config.Clusters) == 0 {
		return nil, errors.New("invalid remote diagnostics credentials file")
	}
	rt := &RemoteTransport{clusters: config.Clusters}
	hasReaders := false
	for id, cluster := range config.Clusters {
		if !clusterUUID.MatchString(id) {
			return nil, errors.New("invalid cluster ID in remote access configuration")
		}
		if err := validateRemoteHosts(cluster.Hosts); err != nil {
			return nil, err
		}
		if len(cluster.Readers) == 0 {
			if cluster.Token != "" || len(cluster.Hosts) == 0 {
				return nil, errors.New("cluster requires host connections or a child token and namespace readers")
			}
			continue
		}
		hasReaders = true
		if cluster.Token == "" || strings.IndexFunc(cluster.Token, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
			return nil, errors.New("invalid remote diagnostics token")
		}
		for reader, namespaces := range cluster.Readers {
			if !validRemoteReader(reader) || len(namespaces) == 0 {
				return nil, errors.New("invalid remote diagnostics reader or namespace list")
			}
			for _, ns := range namespaces {
				if len(validation.IsDNS1123Label(ns)) != 0 {
					return nil, errors.New("invalid remote diagnostics namespace")
				}
			}
			slices.Sort(namespaces)
			cluster.Readers[reader] = slices.Compact(namespaces)
		}
	}

	if !hasReaders {
		return rt, nil
	}
	if parent == nil || parent.Insecure {
		return nil, errors.New("remote diagnostics requires a verified HTTPS parent connection")
	}
	endpoint, err := url.Parse(parent.Host)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("remote diagnostics requires an HTTPS parent API endpoint")
	}

	cfg := rest.CopyConfig(parent)
	cfg.Impersonate = rest.ImpersonationConfig{}
	cfg.Wrap(func(base http.RoundTripper) http.RoundTripper { return remoteCredentialTransport{base} })
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, errors.New("cannot initialize parent transport for remote diagnostics")
	}
	// HTTPClientFor may return http.DefaultClient. Never mutate a shared client.
	privateClient := *client
	privateClient.Timeout = 15 * time.Second
	privateClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	rt.parent, rt.client = endpoint, &privateClient
	return rt, nil
}

type childTokenContextKey struct{}
type remoteCredentialTransport struct{ base http.RoundTripper }

func (t remoteCredentialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token, ok := req.Context().Value(childTokenContextKey{}).(string)
	if !ok || token == "" {
		return nil, errors.New("missing child read identity")
	}
	// Insert the credential beneath client-go's debugging middleware. It only
	// masks Authorization and would print custom impersonation headers at V(7).
	out := req.Clone(req.Context())
	out.Header.Set("Impersonate-User", "clusternet")
	out.Header.Set("Impersonate-Extra-Clusternet-Token", token)
	return t.base.RoundTrip(out)
}

func (t *RemoteTransport) Namespaces(clusterID, reader string) []string {
	if t == nil {
		return nil
	}
	return slices.Clone(t.clusters[clusterID].Readers[reader])
}

func remoteDenied() error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: "remote-diagnostics"}, "", errors.New("当前身份或目标命名空间未获远程诊断授权"))
}

func (t *RemoteTransport) Read(ctx context.Context, clusterID, namespace string, q RemoteQuery) ([]byte, error) {
	if t == nil {
		return nil, apierrors.NewServiceUnavailable("远程诊断未启用")
	}
	cluster, ok := t.clusters[clusterID]
	if !ok {
		return nil, remoteDenied()
	}
	// The handler has already checked the authenticated reader. Recheck the
	// credential's configured namespace scope before constructing a request.
	allowed := false
	for _, namespaces := range cluster.Readers {
		if slices.Contains(namespaces, namespace) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, remoteDenied()
	}
	params, err := q.parameters()
	if err != nil {
		return nil, err
	}

	target := t.parent.JoinPath("apis/proxies.clusternet.io/v1alpha1/sockets", clusterID, "proxy/direct/api/v1/namespaces", namespace, q.Resource)
	if q.Name != "" {
		target = target.JoinPath(q.Name)
	}
	if q.Log {
		target = target.JoinPath("log")
	}
	target.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(context.WithValue(ctx, childTokenContextKey{}, cluster.Token), http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, apierrors.NewBadRequest("无效的远程诊断请求")
	}
	req.Header.Set("Accept", "application/json")
	if q.Log {
		// The API server negotiates a registered serializer before opening the
		// raw log stream. An exclusively text/plain Accept can produce HTTP 406.
		req.Header.Set("Accept", "application/json, */*")
	}
	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, apierrors.NewTimeoutError("子集群远程诊断请求超时", 0)
		}
		return nil, apierrors.NewServiceUnavailable("无法通过父集群连接子集群 API")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, remoteResponseError(resp)
	}
	const maxResourceBytes = 4 << 20
	limit := int64(maxResourceBytes)
	if q.Log {
		limit = remoteLogLimit
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, apierrors.NewServiceUnavailable("子集群响应中断")
	}
	if int64(len(body)) > limit && !q.Log {
		return nil, apierrors.NewRequestEntityTooLargeError("子集群资源结果超出读取上限")
	}
	return body[:min(int64(len(body)), limit)], nil
}

func (q RemoteQuery) parameters() (url.Values, error) {
	invalid := apierrors.NewBadRequest("只允许读取命名空间中的 Pod、事件或有限行数的日志")
	if q.Resource != "pods" && q.Resource != "events" {
		return nil, invalid
	}
	if q.Name != "" && (q.Resource != "pods" || len(validation.IsDNS1123Subdomain(q.Name)) != 0 || q.LabelSelector != "" || q.FieldSelector != "") {
		return nil, invalid
	}
	params := make(url.Values)
	if q.Log {
		if q.Name == "" || q.TailLines < 1 || q.TailLines > 500 || (q.Container != "" && len(validation.IsDNS1123Label(q.Container)) != 0) {
			return nil, invalid
		}
		if q.Container != "" {
			params.Set("container", q.Container)
		}
		if q.Previous {
			params.Set("previous", "true")
		}
		params.Set("tailLines", strconv.FormatInt(q.TailLines, 10))
		params.Set("limitBytes", strconv.Itoa(remoteLogLimit))
	} else if q.Container != "" || q.TailLines != 0 || q.Previous {
		return nil, invalid
	} else if q.Name == "" {
		params.Set("limit", strconv.Itoa(remoteListLimit))
		if q.LabelSelector != "" {
			params.Set("labelSelector", q.LabelSelector)
		}
		if q.FieldSelector != "" {
			params.Set("fieldSelector", q.FieldSelector)
		}
	}
	return params, nil
}

func remoteResponseError(resp *http.Response) error {
	// RBAC failures may quote a child token used as an impersonation extra.
	// Never surface upstream error text or forward a redirect.
	switch resp.StatusCode {
	case http.StatusBadRequest:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		if bytes.Contains(body, []byte("agent is disconnected")) {
			return apierrors.NewServiceUnavailable("子集群 Agent 的代理通道已断开")
		}
		return apierrors.NewBadRequest("子集群拒绝了查询，请检查 Pod、容器或上次日志是否可用")
	case http.StatusUnauthorized, http.StatusForbidden:
		return apierrors.NewForbidden(schema.GroupResource{Resource: "remote-diagnostics"}, "", errors.New("请检查父集群代理权限及子集群的只读凭据和 RBAC"))
	case http.StatusNotFound:
		return apierrors.NewNotFound(schema.GroupResource{Resource: "子集群资源或代理接口"}, "")
	case http.StatusTooManyRequests:
		return apierrors.NewTooManyRequests("子集群查询过于频繁，请稍后重试", 0)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return apierrors.NewTimeoutError("子集群远程诊断请求超时", 0)
	}
	return apierrors.NewServiceUnavailable("父集群代理或子集群 API 暂时不可用")
}
