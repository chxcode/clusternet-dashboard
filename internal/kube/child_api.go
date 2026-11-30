package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"path"
	"slices"
	"strconv"
	"strings"

	"k8s.io/client-go/rest"
)

// ChildAPI serves the Kubernetes API of one child cluster the way `kubectl
// proxy` serves a cluster: the caller sends plain requests and this handler
// adds the route and the identity. Requests travel through the parent's socket
// proxy with the child's deployer credential, as `kubectl clusternet` does.
//
// With readOnly the handler refuses everything that could change the child,
// whatever the client asks for. It is meant for a kubectl process on the same
// host and must not be exposed without its own authentication.
func (a *NodeAccess) ChildAPI(ctx context.Context, clusterID string, readOnly bool) (http.Handler, RemoteTarget, error) {
	target, token, err := a.registered(ctx, clusterID)
	if err != nil {
		return nil, target, err
	}
	cfg := rest.CopyConfig(a.parent)
	cfg.Impersonate = rest.ImpersonationConfig{}
	// exec, attach and port-forward upgrade the connection, which HTTP/2 cannot.
	cfg.NextProtos = []string{"http/1.1"}
	cfg.Wrap(func(base http.RoundTripper) http.RoundTripper { return deployerIdentity{base, token} })
	transport, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, target, &ForwardError{"cannot initialize the child API transport"}
	}
	root := a.childRoot(clusterID)
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // logs -f and watches stream
		Rewrite: func(r *httputil.ProxyRequest) {
			out := *root
			out.Path, out.RawPath, out.RawQuery = root.Path+path.Clean("/"+r.In.URL.Path), "", r.In.URL.RawQuery
			r.Out.URL, r.Out.Host = &out, root.Host
			// The caller chooses neither the identity nor who it acts as.
			for name := range r.Out.Header {
				if lower := strings.ToLower(name); lower == "authorization" || strings.HasPrefix(lower, "impersonate-") {
					r.Out.Header.Del(name)
				}
			}
		},
		// The parent API quotes the token in its RBAC errors.
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode < 400 {
				return nil
			}
			const limit = 256 << 10
			body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
			_ = resp.Body.Close()
			if err != nil || len(body) > limit {
				body = statusBody(resp.StatusCode, "the child API returned an error that was too large to pass on")
			}
			body = bytes.ReplaceAll(body, []byte(token), []byte("<token>"))
			resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeStatus(w, http.StatusBadGateway, "无法通过父集群连接子集群 API")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A path that climbs out of the child's prefix would reach the
		// parent API with the dashboard's own identity.
		if clean := path.Clean("/" + r.URL.Path); strings.Contains(r.URL.Path, "..") || (r.URL.Path != clean && r.URL.Path != clean+"/") {
			writeStatus(w, http.StatusBadRequest, "invalid request path")
			return
		}
		if readOnly && !readsOnly(r) {
			writeStatus(w, http.StatusForbidden, "看台对该子集群处于只读模式，已拒绝这个修改请求")
			return
		}
		proxy.ServeHTTP(w, r)
	}), target, nil
}

// readsOnly reports whether a request can only read the child. Running a
// command in a container or tunnelling into a Pod is not reading.
func readsOnly(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return !slices.Contains([]string{"exec", "attach", "portforward", "proxy"}, subresource(r.URL.Path))
	case http.MethodPost:
		// "May I?" questions create a review object that is never stored.
		return strings.HasPrefix(r.URL.Path, "/apis/authorization.k8s.io/") && strings.Contains(path.Base(r.URL.Path), "selfsubject")
	}
	return false
}

// subresource returns the subresource that a path names, read the way the
// API server reads it: a namespace or an object may itself be called "proxy".
func subresource(requestPath string) string {
	parts := strings.FieldsFunc(requestPath, func(r rune) bool { return r == '/' })
	switch {
	case len(parts) >= 2 && parts[0] == "api":
		parts = parts[2:]
	case len(parts) >= 3 && parts[0] == "apis":
		parts = parts[3:]
	default:
		return ""
	}
	// Prefixes of old API servers: /api/v1/watch/... and /api/v1/proxy/...
	if len(parts) > 0 && parts[0] == "watch" {
		parts = parts[1:]
	}
	if len(parts) > 0 && parts[0] == "proxy" {
		return "proxy"
	}
	if len(parts) > 2 && parts[0] == "namespaces" && parts[2] != "status" && parts[2] != "finalize" {
		parts = parts[2:]
	}
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
}

func statusBody(code int, message string) []byte {
	body, _ := json.Marshal(map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "message": message, "code": code})
	return body
}

func writeStatus(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(statusBody(code, message))
}
