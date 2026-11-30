package kube_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func childWithConfig(t *testing.T) *kubetest.Child {
	t.Helper()
	child, _ := edgeChild(t)
	child.ConfigMaps = map[string]map[string]string{"infra/app": {"mode": "blue"}, "infra/other": {"x": "1"}}
	return child
}

func call(handler http.Handler, method, target string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1"+target, strings.NewReader(body))
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestChildAPIServesOneChildWithTheDeployerIdentity(t *testing.T) {
	child := childWithConfig(t)
	api, target, err := access(t, child).ChildAPI(t.Context(), kubetest.ClusterID, false)
	if err != nil || target.ClusterName != "edge" || target.ClusterID != kubetest.ClusterID {
		t.Fatalf("target %+v, %v", target, err)
	}
	if res := call(api, "GET", "/api/v1/namespaces/infra/configmaps/app", nil, ""); res.Code != 200 || !strings.Contains(res.Body.String(), `"mode":"blue"`) {
		t.Fatalf("read %d %s", res.Code, res.Body.String())
	}

	// Whatever identity the client claims, the child sees the deployer.
	res := call(api, "GET", "/echo?labelSelector=app%3Dweb&limit=5", map[string]string{
		"Authorization": "Bearer from-the-client", "Impersonate-User": "admin", "Impersonate-Group": "system:masters",
		"Impersonate-Extra-Clusternet-Token": "another-token", "Impersonate-Extra-Scopes": "everything", "Impersonate-Uid": "0",
	}, "")
	var echo struct {
		Headers http.Header
		Query   string
	}
	if err := json.Unmarshal(res.Body.Bytes(), &echo); err != nil || res.Code != 200 {
		t.Fatalf("echo %d %s", res.Code, res.Body.String())
	}
	if echo.Headers.Get("Authorization") != "Bearer "+kubetest.ParentToken || echo.Headers.Get("Impersonate-User") != "clusternet" ||
		echo.Headers.Get("Impersonate-Extra-Clusternet-Token") != kubetest.DeployerToken || echo.Headers.Get("Impersonate-Group") != "" ||
		echo.Headers.Get("Impersonate-Extra-Scopes") != "" || echo.Headers.Get("Impersonate-Uid") != "" || echo.Query != "labelSelector=app%3Dweb&limit=5" {
		t.Fatalf("forwarded request %+v", echo)
	}

	// Nothing leaves the child's own prefix on the parent.
	before := len(child.Requests())
	for _, escape := range []string{"/api/v1/../../../../../../../api/v1/secrets", "/../../other-cluster-id/proxy/direct/api/v1/pods", "/api/v1/namespaces/..", "/..", "//api/v1/pods"} {
		if res := call(api, "GET", escape, nil, ""); res.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d", escape, res.Code)
		}
	}
	if len(child.Requests()) != before {
		t.Fatalf("an escaping path was forwarded: %v", child.Requests()[before:])
	}

	// With write access, changes go through.
	if res := call(api, "PATCH", "/api/v1/namespaces/infra/configmaps/app", map[string]string{"Content-Type": "application/merge-patch+json"}, `{"data":{"mode":"green"}}`); res.Code != 200 {
		t.Fatalf("patch %d %s", res.Code, res.Body.String())
	}
	if res := call(api, "DELETE", "/api/v1/namespaces/infra/configmaps/other", nil, ""); res.Code != 200 {
		t.Fatalf("delete %d %s", res.Code, res.Body.String())
	}
	if child.ConfigMap("infra/app")["mode"] != "green" || child.ConfigMap("infra/other") != nil {
		t.Fatal("changes did not reach the child")
	}
}

func TestReadOnlyChildAPIRefusesEveryChange(t *testing.T) {
	child := childWithConfig(t)
	api, _, err := access(t, child).ChildAPI(t.Context(), kubetest.ClusterID, true)
	if err != nil {
		t.Fatal(err)
	}
	if res := call(api, "GET", "/api/v1/namespaces/infra/configmaps", nil, ""); res.Code != 200 || !strings.Contains(res.Body.String(), "blue") {
		t.Fatalf("read %d %s", res.Code, res.Body.String())
	}
	before := len(child.Requests())
	for _, change := range [][2]string{
		{"DELETE", "/api/v1/namespaces/infra/configmaps/app"}, {"PUT", "/api/v1/namespaces/infra/configmaps/app"},
		{"PATCH", "/api/v1/namespaces/infra/configmaps/app"}, {"POST", "/api/v1/namespaces/infra/configmaps"},
		{"DELETE", "/api/v1/namespaces/infra/configmaps"}, {"POST", "/api/v1/namespaces/infra/pods/web/eviction"},
		// Running a command in a container, or tunnelling into it, is not a read.
		{"POST", "/api/v1/namespaces/infra/pods/web/exec"}, {"GET", "/api/v1/namespaces/infra/pods/web/exec"},
		{"GET", "/api/v1/namespaces/infra/pods/web/attach"}, {"GET", "/api/v1/namespaces/infra/pods/web/portforward"},
		{"GET", "/api/v1/namespaces/infra/pods/web/proxy/admin"}, {"GET", "/api/v1/nodes/edge-a/proxy/logs/"},
		{"GET", "/api/v1/nodes/edge-a/proxy"}, {"GET", "/api/v1/namespaces/proxy/pods/web/exec"},
		{"GET", "/api/v1/namespaces/infra/services/web:80/proxy/"}, {"GET", "/api/v1/proxy/namespaces/infra/pods/web/"},
		{"GET", "/api/v1/watch/namespaces/infra/pods/web/attach"}, {"GET", "/apis/apps/v1/namespaces/infra/deployments/web/exec"},
		{"POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews"}, {"TRACE", "/api/v1/namespaces/infra/configmaps/app"},
	} {
		res := call(api, change[0], change[1], map[string]string{"Content-Type": "application/json"}, `{"data":{"mode":"red"}}`)
		if res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "只读") {
			t.Errorf("%s %s answered %d %s", change[0], change[1], res.Code, res.Body.String())
		}
	}
	if len(child.Requests()) != before || child.ConfigMap("infra/app")["mode"] != "blue" {
		t.Fatalf("a change reached the child: %v", child.Requests()[before:])
	}
	// A namespace or an object may be called like one of these subresources:
	// reading it is still reading.
	for _, read := range []string{
		"/api/v1/namespaces/proxy/pods", "/api/v1/namespaces/proxy", "/api/v1/namespaces/proxy/pods/web", "/api/v1/namespaces/infra/services/proxy",
		"/api/v1/namespaces/infra/pods/exec", "/api/v1/namespaces/infra/pods/exec/log", "/api/v1/namespaces/exec/status", "/api/v1/nodes/proxy",
		"/apis/apps/v1/namespaces/attach/deployments", "/api/v1/watch/namespaces/proxy/pods", "/api/v1/namespaces/infra/pods/web/log",
	} {
		if res := call(api, "GET", read, nil, ""); res.Code == http.StatusForbidden {
			t.Errorf("GET %s was refused as a change: %s", read, res.Body.String())
		}
	}
	before = len(child.Requests())
	// "May I?" is a question, not a change.
	call(api, "POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", nil, `{}`)
	if requests := child.Requests(); len(requests) != before+1 || requests[before] != "POST /apis/authorization.k8s.io/v1/selfsubjectaccessreviews" {
		t.Fatalf("permission check was not forwarded: %v", requests[before:])
	}
}

func TestChildAPIDoesNotPassTheTokenBackOrServeUnregisteredChildren(t *testing.T) {
	child := childWithConfig(t)
	config, explorer := child.Start(t)
	config.BearerToken = "an-identity-the-parent-refuses"
	nodes, err := kube.NewNodeAccess(config, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	api, _, err := nodes.ChildAPI(t.Context(), kubetest.ClusterID, false)
	if err != nil {
		t.Fatal(err)
	}
	res := call(api, "GET", "/api/v1/namespaces/infra/configmaps", nil, "")
	if res.Code != http.StatusForbidden || strings.Contains(res.Body.String(), kubetest.DeployerToken) || !strings.Contains(res.Body.String(), `\"<token>\" is forbidden`) {
		t.Fatalf("refused request answered %d %s", res.Code, res.Body.String())
	}

	if _, _, err := access(t, child).ChildAPI(t.Context(), "deadbeef-0000-0000-0000-000000000000", false); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("unregistered child: %v", err)
	}
	offline := childWithConfig(t)
	offline.Offline = true
	if _, _, err := access(t, offline).ChildAPI(t.Context(), kubetest.ClusterID, true); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("offline child: %v", err)
	}
}
