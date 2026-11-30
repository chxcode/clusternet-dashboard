package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type remoteAccess interface {
	kube.RemoteReader
	Namespaces(clusterID, user string) []string
	HasRemoteDiagnostics() bool
	HasHostConnections() bool
	HostConnections(clusterID, user string) ([]kube.RemoteHost, error)
}

type remoteDiagnostics struct {
	access     remoteAccess
	gatewayKey string
}

func WithRemoteDiagnostics(access remoteAccess, gatewayKey string) Option {
	return func(o *options) {
		if access != nil && len(gatewayKey) >= 32 {
			o.remote = &remoteDiagnostics{access: access, gatewayKey: gatewayKey}
		}
	}
}

// gatewayUser returns the identity asserted by the authenticated gateway, or
// "" when the request did not come through it.
func gatewayUser(r *http.Request, gatewayKey string) string {
	user := r.Header.Get("X-Diagnostics-User")
	if len(r.Header.Values("X-Diagnostics-User")) != 1 || user == "" || strings.TrimSpace(user) != user || len(user) > 256 ||
		len(r.Header.Values("X-Diagnostics-Gateway-Key")) != 1 ||
		subtle.ConstantTimeCompare([]byte(gatewayKey), []byte(r.Header.Get("X-Diagnostics-Gateway-Key"))) != 1 {
		return ""
	}
	return user
}

// sameOrigin rejects a request that a browser attributes to another site.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, r.Host) ||
			u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return true
}

type remoteRequest struct {
	kube.RemoteIdentity
	Namespace string `json:"namespace"`
	Command   string `json:"command"`
	PodName   string `json:"podName"`
	PodUID    string `json:"podUID"`
	Container string `json:"container"`
	Previous  bool   `json:"previous"`
	TailLines int64  `json:"tailLines"`
}

// readRemoteRequest validates the gateway assertion before decoding any target.
func (o options) readRemoteRequest(w http.ResponseWriter, r *http.Request, payload any) string {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if o.remote == nil {
		http.Error(w, "远程运维未启用", http.StatusForbidden)
		return ""
	}
	user := gatewayUser(r, o.remote.gatewayKey)
	if user == "" {
		http.Error(w, "请通过已认证的诊断网关访问", http.StatusUnauthorized)
		return ""
	}
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return ""
	}
	if !sameOrigin(r) {
		http.Error(w, "仅允许同源请求", http.StatusForbidden)
		return ""
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(payload); err != nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		http.Error(w, "无效的诊断请求", http.StatusBadRequest)
		return ""
	}
	return user
}

func (o options) hostConnections(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClusterID string `json:"clusterId"`
	}
	user := o.readRemoteRequest(w, r, &req)
	if user == "" {
		return
	}
	hosts, err := o.remote.access.HostConnections(req.ClusterID, user)
	if !apierrors.IsBadRequest(err) {
		slog.Info("remote host directory", "user", user, "cluster", req.ClusterID, "allowed", err == nil)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(map[string]any{"hosts": hosts})(w, r)
}

func (o options) remoteDiagnosis(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req remoteRequest
		user := o.readRemoteRequest(w, r, &req)
		if user == "" {
			return
		}
		if o.explorer == nil || !o.remote.access.HasRemoteDiagnostics() {
			http.Error(w, "子集群远程诊断未启用", http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		target, err := o.explorer.ResolveRemoteTarget(ctx, req.RemoteIdentity)
		if err != nil {
			writeError(w, err)
			return
		}
		target.Namespaces = o.remote.access.Namespaces(target.ClusterID, user)
		ns := req.Namespace
		allowed := len(target.Namespaces) > 0
		if target.Namespace != "" {
			allowed = slices.Contains(target.Namespaces, target.Namespace) && (ns == "" || target.Namespace == ns)
			target.Namespaces = []string{target.Namespace}
		}
		if action != "target" {
			allowed = allowed && ns != "" && slices.Contains(target.Namespaces, ns)
		}
		if !allowed {
			slog.Info("remote diagnostics denied", "user", user, "action", action, "cluster", target.ClusterID, "namespace", ns)
			http.Error(w, "当前用户未获该集群或命名空间的诊断权限", http.StatusForbidden)
			return
		}
		if action == "target" {
			writeJSON(target)(w, r)
			return
		}
		result, err := runRemoteAction(ctx, o.remote.access, action, req, target)
		// Audit the operator and scope, without writing commands, credentials or
		// potentially sensitive child log/event content to the dashboard log.
		slog.Info("remote diagnostics", "user", user, "action", action, "cluster", target.ClusterID, "namespace", ns, "result", result.Kind, "success", err == nil)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(result)(w, r)
	}
}

func runRemoteAction(ctx context.Context, reader kube.RemoteReader, action string, req remoteRequest, target kube.RemoteTarget) (kube.RemoteResult, error) {
	id, ns := target.ClusterID, req.Namespace
	switch action {
	case "command":
		return kube.RunRemoteCommand(ctx, reader, id, ns, req.Command)
	case "pods":
		if target.ReleaseName != "" {
			return kube.RemoteReleasePods(ctx, reader, id, ns, target.ReleaseName)
		}
		return kube.RunRemoteCommand(ctx, reader, id, ns, "kubectl get pods")
	case "events":
		return kube.RemotePodEvents(ctx, reader, id, ns, req.PodName, req.PodUID, target.ReleaseName)
	case "logs":
		if req.TailLines == 0 {
			req.TailLines = 200
		}
		return kube.RemotePodLogs(ctx, reader, id, ns, req.PodName, req.PodUID, req.Container, req.TailLines, req.Previous, target.ReleaseName)
	default:
		return kube.RemoteResult{}, apierrors.NewBadRequest("未知诊断操作")
	}
}
