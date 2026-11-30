package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
)

// Exercise the real directory and gateway checks with no parent Kubernetes
// client at all. A host lookup must never depend on or reconnect to its agent.
func TestRemoteHostsThroughAuthenticatedGateway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "targets.json")
	if err := os.WriteFile(path, []byte(`{"clusters":{"`+testClusterID+`":{"hosts":[{"name":"edge node","sshHost":"node.invalid","readers":["host-support"]}]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	rt, err := kube.NewRemoteTransport(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	h := New(config.Config{BasePath: "/console"}, WithRemoteDiagnostics(rt, testGatewayKey))
	ctx := workspaceGET(h, "/console/api/context")
	var flags map[string]any
	if err := json.Unmarshal(ctx.Body.Bytes(), &flags); err != nil || flags["remoteDiagnostics"] != false || flags["hostConnections"] != true {
		t.Fatalf("unexpected capabilities %s", ctx.Body.String())
	}
	valid := map[string]any{"clusterId": testClusterID}
	ok := remotePost(t, h, "hosts", testGatewayKey, "host-support", valid)
	if ok.Code != 200 || ok.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(ok.Body.String()) != `{"hosts":[{"name":"edge node","sshHost":"node.invalid"}]}` {
		t.Fatalf("public directory response: %d %s", ok.Code, ok.Body.String())
	}
	for _, tc := range []struct {
		key, user string
		body      map[string]any
		status    int
	}{
		{"", "host-support", valid, 401}, {testGatewayKey, "another-user", valid, 403},
		{testGatewayKey, "host-support", map[string]any{"clusterId": "deadbeef-0000-0000-0000-000000000000"}, 403},
		{testGatewayKey, "host-support", map[string]any{"clusterId": testClusterID, "sshHost": "operator.invalid"}, 400},
		{testGatewayKey, "host-support", map[string]any{"clusterId": testClusterID, "user": "spoofed"}, 400},
	} {
		w := remotePost(t, h, "hosts", tc.key, tc.user, tc.body)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "node.invalid") {
			t.Errorf("denied lookup: %d %s", w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/console/api/remote-diagnostics/hosts", strings.NewReader(`{"clusterId":"`+testClusterID+`"}`))
	req.Header.Set("Origin", "https://other.invalid")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Diagnostics-Gateway-Key", testGatewayKey)
	req.Header.Set("X-Diagnostics-User", "host-support")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("cross-origin response %d", w.Code)
	}
	if res := remotePost(t, h, "command", testGatewayKey, "host-support", map[string]any{"clusterId": testClusterID, "namespace": "shop", "command": "kubectl get pods"}); res.Code != 403 {
		t.Fatalf("host-only query status %d", res.Code)
	}
}
