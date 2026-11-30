package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

const testClusterID = "11111111-2222-4333-8444-555555555555"
const testGatewayKey = "diagnostics-test-gateway-key-for-loopback"

type simulatedChild struct {
	requests []kube.RemoteQuery
}

func (*simulatedChild) HasRemoteDiagnostics() bool { return true }
func (*simulatedChild) HasHostConnections() bool   { return false }
func (*simulatedChild) HostConnections(_, _ string) ([]kube.RemoteHost, error) {
	return nil, nil
}

func (*simulatedChild) Namespaces(id, user string) []string {
	if id == testClusterID && user == "support" {
		return []string{"demo", "other"}
	}
	return nil
}

func (s *simulatedChild) Read(_ context.Context, _, _ string, q kube.RemoteQuery) ([]byte, error) {
	s.requests = append(s.requests, q)
	const pod = `{"metadata":{"name":"web-0","uid":"pod-uid","namespace":"demo","labels":{"app.kubernetes.io/instance":"web"}},"spec":{"containers":[{"name":"app"}]}}`
	switch {
	case q.Log && q.Previous:
		return []byte("previous container exited"), nil
	case q.Log:
		return []byte("current container started"), nil
	case q.Resource == "events":
		return []byte(`{"items":[{"metadata":{"namespace":"demo"},"involvedObject":{"kind":"Pod","name":"web-0","uid":"pod-uid"},"reason":"BackOff"}]}`), nil
	case q.Name != "":
		return []byte(pod), nil
	default:
		return []byte(`{"items":[` + pod + `]}`), nil
	}
}

func diagnosticHandler(t *testing.T, releaseIDLabel bool) (http.Handler, *simulatedChild) {
	t.Helper()
	const idLabel = "clusters.clusternet.io/cluster-id"
	mc := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "clusters.clusternet.io/v1beta1", "kind": "ManagedCluster",
		"metadata": map[string]any{"name": "edge", "namespace": "managed-edge", "labels": map[string]any{idLabel: testClusterID}},
		"spec":     map[string]any{"clusterId": testClusterID},
		"status":   map[string]any{"useSocket": true, "readyz": true, "apiserverURL": "https://child.invalid"},
	}}
	ns := &unstructured.Unstructured{Object: map[string]any{
		"kind": "Namespace", "apiVersion": "v1", "metadata": map[string]any{"name": "managed-edge", "labels": map[string]any{idLabel: testClusterID}},
	}}
	release := &unstructured.Unstructured{Object: map[string]any{
		"kind": "HelmRelease", "apiVersion": "apps.clusternet.io/v1alpha1",
		"metadata": map[string]any{"name": "web", "uid": "release-uid", "namespace": "managed-edge"},
		"spec":     map[string]any{"targetNamespace": "demo"}, "status": map[string]any{"phase": "failed"},
	}}
	if releaseIDLabel {
		release.SetLabels(map[string]string{idLabel: testClusterID})
	}
	mcGVR := schema.GroupVersionResource{Group: "clusters.clusternet.io", Version: "v1beta1", Resource: "managedclusters"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{mcGVR: "ManagedClusterList"}, ns, release, mc)
	child := &simulatedChild{}
	return New(config.Config{BasePath: "/console"}, WithExplorer(kube.NewExplorer(nil, nil, dyn)), WithRemoteDiagnostics(child, testGatewayKey)), child
}

func remotePost(t *testing.T, h http.Handler, action, key, user string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/console/api/remote-diagnostics/"+action, strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Diagnostics-Gateway-Key", key)
	req.Header.Set("X-Diagnostics-User", user)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestRemoteDiagnosticsFromFailedRelease(t *testing.T) {
	for _, label := range []bool{true, false} {
		h, child := diagnosticHandler(t, label)
		body := map[string]any{"releaseNamespace": "managed-edge", "releaseName": "web", "releaseUID": "release-uid", "namespace": "demo"}
		call := func(action, contains string) {
			t.Helper()
			w := remotePost(t, h, action, testGatewayKey, "support", body)
			if w.Code != 200 || !strings.Contains(w.Body.String(), contains) || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("label %v %s = %d %s", label, action, w.Code, w.Body.String())
			}
		}
		call("target", `"namespaces":["demo"]`)
		call("pods", "web-0")
		if len(child.requests) != 1 || child.requests[0].LabelSelector != "app.kubernetes.io/instance=web" {
			t.Fatal("missing Helm instance filter")
		}
		body["podName"], body["podUID"], body["container"] = "web-0", "pod-uid", "app"
		call("events", "BackOff")
		call("logs", "current container started")
		body["previous"] = true
		call("logs", "previous container exited")
	}
}

func TestRemoteDiagnosticsRejectsWrongScopeBeforeChildRequest(t *testing.T) {
	h, child := diagnosticHandler(t, true)
	direct := map[string]any{"clusterId": testClusterID, "namespace": "demo", "command": "kubectl get pods"}
	release := map[string]any{"releaseNamespace": "managed-edge", "releaseName": "web", "releaseUID": "release-uid", "namespace": "other"}
	for _, tc := range []struct {
		action, key, user string
		body              map[string]any
		code              int
	}{
		{"command", "", "support", direct, 401},
		{"command", testGatewayKey, "stranger", direct, 403},
		{"command", testGatewayKey, "support", map[string]any{"clusterId": testClusterID, "namespace": "forbidden", "command": "kubectl get pods"}, 403},
		{"command", testGatewayKey, "support", map[string]any{"clusterId": testClusterID, "namespace": "demo", "command": "kubectl delete pod web-0"}, 400},
		{"pods", testGatewayKey, "support", release, 403},
		{"pods", testGatewayKey, "support", map[string]any{"clusterId": testClusterID, "releaseName": "other"}, 400},
		{"target", testGatewayKey, "support", map[string]any{"releaseName": "web", "releaseUID": "replaced", "releaseNamespace": "managed-edge"}, 410},
	} {
		w := remotePost(t, h, tc.action, tc.key, tc.user, tc.body)
		if w.Code != tc.code {
			t.Errorf("%s expected %d: %d %s", tc.action, tc.code, w.Code, w.Body.String())
		}
	}
	if len(child.requests) != 0 {
		t.Fatalf("unexpected child requests: %v", child.requests)
	}
	w := remotePost(t, h, "command", testGatewayKey, "support", direct)
	if w.Code != 200 || len(child.requests) != 1 {
		t.Fatal("expected one authorized read")
	}
}
