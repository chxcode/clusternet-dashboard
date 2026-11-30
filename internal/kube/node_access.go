package kube

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// The Secret Clusternet keeps in a child's dedicated parent namespace. Its
// token is what `kubectl clusternet --child-kubeconfig` scripts log in with.
const deployerSecret = "child-cluster-deployer"

// NoJumpPodHint tells an operator what a node needs before it can be reached.
const NoJumpPodHint = "该节点上没有可用于转发的 Pod。网页终端需要节点上有一个运行中、使用主机网络（hostNetwork: true）的 Pod，" +
	"看台通过它把连接转发到节点的 SSH 端口。可以把 clusternet-agent 或入口控制器这类常驻组件部署为主机网络。"

// ChildNode is one node of a child cluster and whether a terminal can reach it.
type ChildNode struct {
	Name     string `json:"name"`
	Address  string `json:"address,omitempty"`
	Ready    bool   `json:"ready"`
	Terminal bool   `json:"terminal"`
	Reason   string `json:"reason,omitempty"`
}

// JumpPod is the host-network Pod a connection was forwarded through.
type JumpPod struct{ Namespace, Name string }

func (p JumpPod) String() string { return p.Namespace + "/" + p.Name }

// NodeAccess reaches the nodes of child clusters the way a `kubectl clusternet
// port-forward` does: through the parent's socket proxy, with the child's
// deployer identity, to a Pod that shares the node's network namespace.
// It only lists nodes and Pods and forwards to the one configured SSH port.
type NodeAccess struct {
	explorer *Explorer
	parent   *rest.Config
	endpoint *url.URL
	client   *http.Client
	sshPort  int
}

func NewNodeAccess(parent *rest.Config, explorer *Explorer, sshPort int) (*NodeAccess, error) {
	if explorer == nil || explorer.client == nil || explorer.dynamic == nil || parent == nil {
		return nil, errors.New("node terminal requires a parent API client")
	}
	if sshPort < 1 || sshPort > 65535 {
		return nil, errors.New("node terminal requires a valid SSH port")
	}
	// The deployer token travels to the parent API as an impersonation extra.
	endpoint, err := url.Parse(parent.Host)
	if parent.Insecure || err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("node terminal requires a verified HTTPS parent connection")
	}
	cfg := rest.CopyConfig(parent)
	cfg.Impersonate = rest.ImpersonationConfig{}
	cfg.Wrap(func(base http.RoundTripper) http.RoundTripper { return remoteCredentialTransport{base} })
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, errors.New("cannot initialize parent transport for the node terminal")
	}
	private := *client
	private.Timeout = 15 * time.Second
	private.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &NodeAccess{explorer: explorer, parent: parent, endpoint: endpoint, client: &private, sshPort: sshPort}, nil
}

// deployer confirms the registration and reads the child's deployer token.
// The token is never returned to a browser or written to a log.
func (a *NodeAccess) deployer(ctx context.Context, clusterID string) (string, error) {
	_, token, err := a.registered(ctx, clusterID)
	return token, err
}

func (a *NodeAccess) registered(ctx context.Context, clusterID string) (RemoteTarget, string, error) {
	target, err := a.explorer.ResolveRemoteTarget(ctx, RemoteIdentity{ClusterID: clusterID})
	if err != nil {
		return target, "", err
	}
	secret, err := a.explorer.client.CoreV1().Secrets(target.ParentNamespace).Get(ctx, deployerSecret, metav1.GetOptions{})
	switch {
	case apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err):
		return target, "", apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, deployerSecret, errors.New("看台无权读取该子集群在父集群中的部署凭证"))
	case err != nil:
		return target, "", apierrors.NewServiceUnavailable("父集群中没有读到该子集群的部署凭证 " + deployerSecret)
	}
	token := string(secret.Data["token"])
	if token == "" || strings.IndexFunc(token, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return target, "", apierrors.NewServiceUnavailable("该子集群的部署凭证中没有可用的令牌")
	}
	return target, token, nil
}

func (a *NodeAccess) childRoot(clusterID string) *url.URL {
	root := a.endpoint.JoinPath("apis/proxies.clusternet.io/v1alpha1/sockets", clusterID, "proxy/direct")
	// Joining onto a host without a path leaves the result relative.
	root.Path, root.RawPath = "/"+strings.TrimPrefix(root.Path, "/"), ""
	return root
}

func (a *NodeAccess) proxy(clusterID string, path ...string) *url.URL {
	return a.childRoot(clusterID).JoinPath("api/v1").JoinPath(path...)
}

func (a *NodeAccess) list(ctx context.Context, clusterID, token, resource string, query url.Values, into any) error {
	target := a.proxy(clusterID, resource)
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(context.WithValue(ctx, childTokenContextKey{}, token), http.MethodGet, target.String(), nil)
	if err != nil {
		return apierrors.NewBadRequest("无效的子集群请求")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return apierrors.NewTimeoutError("查询子集群超时", 0)
		}
		return apierrors.NewServiceUnavailable("无法通过父集群连接子集群 API")
	}
	defer resp.Body.Close()
	// Upstream error text can quote the token. Report the status only.
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", errors.New("父集群代理或子集群拒绝了查询，请检查看台的代理权限和子集群部署凭证"))
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		if strings.Contains(string(body), "agent is disconnected") {
			return apierrors.NewServiceUnavailable("子集群 Agent 的代理通道已断开")
		}
		return apierrors.NewServiceUnavailable("父集群代理或子集群 API 暂时不可用（HTTP " + strconv.Itoa(resp.StatusCode) + "）")
	}
	const limit = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, into) != nil {
		return apierrors.NewServiceUnavailable("子集群返回了无法读取的结果")
	}
	return nil
}

// jumpPods returns the running host-network Pods, of one node when given.
// A port forward to such a Pod connects inside the node's own network
// namespace, which is where the node's SSH service listens.
func (a *NodeAccess) jumpPods(ctx context.Context, clusterID, token, node string) ([]corev1.Pod, error) {
	selector := "status.phase=Running"
	if node != "" {
		selector += ",spec.nodeName=" + node
	}
	query := url.Values{"fieldSelector": {selector}, "limit": {"500"}}
	var out []corev1.Pod
	for range 20 {
		var page corev1.PodList
		if err := a.list(ctx, clusterID, token, "pods", query, &page); err != nil {
			return nil, err
		}
		for _, pod := range page.Items {
			if pod.Spec.HostNetwork && pod.DeletionTimestamp == nil && pod.Status.Phase == corev1.PodRunning &&
				pod.Spec.NodeName != "" && (node == "" || pod.Spec.NodeName == node) {
				out = append(out, pod)
			}
		}
		if page.Continue == "" {
			break
		}
		query.Set("continue", page.Continue)
	}
	return out, nil
}

// Nodes lists the child's nodes and states which of them a terminal can reach.
func (a *NodeAccess) Nodes(ctx context.Context, clusterID string) ([]ChildNode, error) {
	token, err := a.deployer(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	var nodes corev1.NodeList
	if err := a.list(ctx, clusterID, token, "nodes", url.Values{"limit": {"500"}}, &nodes); err != nil {
		return nil, err
	}
	pods, err := a.jumpPods(ctx, clusterID, token, "")
	if err != nil {
		return nil, err
	}
	reachable := make(map[string]bool, len(pods))
	for _, pod := range pods {
		reachable[pod.Spec.NodeName] = true
	}
	out := make([]ChildNode, 0, len(nodes.Items))
	for _, node := range nodes.Items {
		item := ChildNode{Name: node.Name, Terminal: reachable[node.Name]}
		for _, address := range node.Status.Addresses {
			if address.Type == corev1.NodeInternalIP && item.Address == "" {
				item.Address = address.Address
			}
		}
		for _, condition := range node.Status.Conditions {
			if condition.Type == corev1.NodeReady {
				item.Ready = condition.Status == corev1.ConditionTrue
			}
		}
		if !item.Terminal {
			item.Reason = NoJumpPodHint
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(x, y ChildNode) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

// DialNode forwards a connection to the SSH port of one node. With several
// suitable Pods on the node it uses any one of them.
func (a *NodeAccess) DialNode(ctx context.Context, clusterID, node string) (net.Conn, JumpPod, error) {
	if len(validation.IsDNS1123Subdomain(node)) != 0 {
		return nil, JumpPod{}, apierrors.NewBadRequest("请选择有效的节点")
	}
	token, err := a.deployer(ctx, clusterID)
	if err != nil {
		return nil, JumpPod{}, err
	}
	pods, err := a.jumpPods(ctx, clusterID, token, node)
	if err != nil {
		return nil, JumpPod{}, err
	}
	if len(pods) == 0 {
		return nil, JumpPod{}, apierrors.NewServiceUnavailable(NoJumpPodHint)
	}
	pick := pods[rand.IntN(len(pods))]
	jump := JumpPod{Namespace: pick.Namespace, Name: pick.Name}
	conn, err := a.forward(ctx, clusterID, token, jump)
	return conn, jump, err
}

// A fixed identity for one upgraded connection. Like remoteCredentialTransport
// it sits beneath client-go's debugging middleware, which would print these
// headers at high verbosity.
type deployerIdentity struct {
	base  http.RoundTripper
	token string
}

func (t deployerIdentity) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set("Impersonate-User", "clusternet")
	out.Header.Set("Impersonate-Extra-Clusternet-Token", t.token)
	return t.base.RoundTrip(out)
}

// ForwardError is a failed port forward. Detail is for the server log: it is
// upstream text with the deployer token removed, and is not shown to browsers.
type ForwardError struct{ Detail string }

func (e *ForwardError) Error() string { return "port forward failed: " + e.Detail }

func redact(text, token string) string {
	text = strings.ReplaceAll(text, token, "<token>")
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "") + "…"
	}
	return text
}

func (a *NodeAccess) forward(ctx context.Context, clusterID, token string, jump JumpPod) (net.Conn, error) {
	cfg := rest.CopyConfig(a.parent)
	cfg.Impersonate = rest.ImpersonationConfig{}
	cfg.Wrap(func(base http.RoundTripper) http.RoundTripper { return deployerIdentity{base, token} })
	transport, upgrader, err := spdy.RoundTripperFor(cfg)
	if err != nil {
		return nil, &ForwardError{"cannot initialize the upgrade transport"}
	}
	target := a.proxy(clusterID, "namespaces", jump.Namespace, "pods", jump.Name, "portforward")
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, target)

	type upgraded struct {
		conn httpstream.Connection
		err  error
	}
	result := make(chan upgraded, 1)
	go func() {
		conn, _, err := dialer.Dial(portforward.PortForwardProtocolV1Name)
		result <- upgraded{conn, err}
	}()
	var streams httpstream.Connection
	select {
	case done := <-result:
		if done.err != nil {
			return nil, &ForwardError{redact(done.err.Error(), token)}
		}
		streams = done.conn
	case <-ctx.Done():
		go func() {
			if late := <-result; late.conn != nil {
				_ = late.conn.Close()
			}
		}()
		return nil, &ForwardError{"timed out opening the forward"}
	}

	headers := http.Header{}
	headers.Set(corev1.PortHeader, strconv.Itoa(a.sshPort))
	headers.Set(corev1.PortForwardRequestIDHeader, "0")
	headers.Set(corev1.StreamType, corev1.StreamTypeError)
	failures, err := streams.CreateStream(headers)
	if err != nil {
		_ = streams.Close()
		return nil, &ForwardError{redact(err.Error(), token)}
	}
	_ = failures.Close() // nothing is written to the error stream
	headers.Set(corev1.StreamType, corev1.StreamTypeData)
	data, err := streams.CreateStream(headers)
	if err != nil {
		_ = streams.Close()
		return nil, &ForwardError{redact(err.Error(), token)}
	}
	conn := &forwardedConn{Stream: data, streams: streams, reported: make(chan struct{}), peer: jump.String()}
	go func() {
		// The node's runtime reports a port nobody listens on here.
		defer close(conn.reported)
		if message, _ := io.ReadAll(io.LimitReader(failures, 4<<10)); len(message) > 0 {
			text := redact(string(message), token)
			conn.failure.Store(&text)
			_ = conn.Close()
		}
	}()
	return conn, nil
}

// forwardedConn presents the data stream of a port forward as a net.Conn.
type forwardedConn struct {
	httpstream.Stream
	streams  httpstream.Connection
	failure  atomic.Pointer[string]
	reported chan struct{}
	peer     string
	close    sync.Once
}

func (c *forwardedConn) Read(p []byte) (int, error) {
	n, err := c.Stream.Read(p)
	if err != nil {
		// A refused port ends the data stream just before its reason arrives.
		select {
		case <-c.reported:
		case <-time.After(300 * time.Millisecond):
		}
		if text := c.failure.Load(); text != nil {
			return n, &ForwardError{*text}
		}
	}
	return n, err
}

func (c *forwardedConn) Close() error {
	c.close.Do(func() {
		_ = c.Stream.Reset()
		_ = c.streams.Close()
	})
	return nil
}

type forwardAddr string

func (forwardAddr) Network() string  { return "portforward" }
func (a forwardAddr) String() string { return string(a) }

func (c *forwardedConn) LocalAddr() net.Addr            { return forwardAddr("dashboard") }
func (c *forwardedConn) RemoteAddr() net.Addr           { return forwardAddr(c.peer) }
func (*forwardedConn) SetDeadline(time.Time) error      { return nil }
func (*forwardedConn) SetReadDeadline(time.Time) error  { return nil }
func (*forwardedConn) SetWriteDeadline(time.Time) error { return nil }
