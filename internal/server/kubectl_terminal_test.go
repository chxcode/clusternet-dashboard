package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	"github.com/chxcode/clusternet-dashboard/internal/kubectlterm"
	"github.com/gorilla/websocket"
)

// The test binary doubles as a stand-in for kubectl and as the editor that a
// `kubectl edit` starts, so these tests need no installed kubectl.
func TestMain(m *testing.M) {
	switch {
	case filepath.Base(os.Args[0]) == "kubectl":
		os.Exit(kubectlStandIn(os.Args[1:]))
	case kubectlterm.EditorRequested():
		os.Exit(kubectlterm.RunEditor(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func kubectlStandIn(args []string) int {
	raw, _ := os.ReadFile(os.Getenv("KUBECONFIG"))
	var kubeconfig struct {
		Clusters []struct {
			Cluster struct{ Server string }
		}
	}
	if json.Unmarshal(raw, &kubeconfig) != nil || len(kubeconfig.Clusters) != 1 || len(args) != 2 {
		fmt.Println("stand-in kubectl:", args)
		return 2
	}
	call := func(method string, body []byte) (int, []byte) {
		req, _ := http.NewRequest(method, kubeconfig.Clusters[0].Cluster.Server+args[1], bytes.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, []byte(err.Error())
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	code, body := 0, []byte(nil)
	switch args[0] {
	case "get":
		code, body = call("GET", nil)
	case "delete":
		code, body = call("DELETE", nil)
	case "logs":
		fmt.Println("following")
		time.Sleep(time.Minute)
	case "edit":
		if code, body = call("GET", nil); code == 200 {
			file, _ := os.CreateTemp("", "kubectl-edit-*.yaml")
			file.Write(body)
			file.Close()
			if exec.Command(os.Getenv("KUBE_EDITOR"), file.Name()).Run() != nil {
				fmt.Println("error: the editor failed")
				return 1
			}
			edited, _ := os.ReadFile(file.Name())
			if bytes.Equal(edited, body) {
				fmt.Println("Edit cancelled, no changes made.")
				return 0
			}
			code, body = call("PUT", edited)
		}
	}
	fmt.Printf("%s\n", bytes.TrimSpace(body))
	if code != 200 {
		return 1
	}
	return 0
}

const appConfig = "/api/v1/namespaces/infra/configmaps/app"

type kubectlLab struct {
	*terminalLab
	windows *kubectlTerminals
}

func newKubectlLab(t *testing.T, write bool, gatewayKey string, extra ...Option) *kubectlLab {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	kubectl := filepath.Join(t.TempDir(), "kubectl")
	if err := os.Symlink(self, kubectl); err != nil {
		t.Fatal(err)
	}
	lab := &kubectlLab{terminalLab: &terminalLab{t: t}}
	lab.child = &kubetest.Child{ConfigMaps: map[string]map[string]string{"infra/app": {"mode": "blue"}}}
	parent, explorer := lab.child.Start(t)
	access, err := kube.NewNodeAccess(parent, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	lab.handler = New(config.Config{BasePath: "/console"}, append(extra, WithExplorer(explorer),
		WithKubectlTerminal(access, kubectl, self, write, gatewayKey, []string{"ops"}), func(o *options) { lab.windows = o.kubectl })...)
	lab.nodes = &nodeTerminals{operators: lab.windows.operators} // for the shared header helper
	lab.server = httptest.NewServer(lab.handler)
	t.Cleanup(lab.server.Close)
	lab.endpoint = "ws" + strings.TrimPrefix(lab.server.URL, "http") + "/console/api/remote-diagnostics/kubectl"
	return lab
}

// open starts a session and returns after the first prompt.
func (lab *kubectlLab) open(user string) (*terminalClient, map[string]any) {
	lab.t.Helper()
	client := lab.dial(user)
	if err := client.conn.WriteJSON(map[string]any{"type": "start", "clusterId": kubetest.ClusterID, "cols": 120, "rows": 30}); err != nil {
		lab.t.Fatal(err)
	}
	ready := client.control()
	if ready["type"] == "ready" {
		client.until("$ ")
		// A test that ends with its window open waits until the server has
		// stopped the session and removed its directory.
		lab.t.Cleanup(func() {
			client.conn.Close()
			eventually(lab.t, "the window was released", lab.released)
		})
	}
	return client, ready
}

func (lab *kubectlLab) released() bool {
	gate := lab.windows.gate
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.total == 0 && len(gate.open) == 0
}

func TestKubectlWindowRunsCommandsAndEditsThroughThePage(t *testing.T) {
	lab := newKubectlLab(t, true, testGatewayKey)
	log := captureLog(t)
	client, ready := lab.open("ops")
	if ready["type"] != "ready" || ready["cluster"] != "edge" || ready["mode"] != "readwrite" || ready["idleSeconds"] != float64(900) {
		t.Fatalf("ready message %v", ready)
	}
	if out := client.run("kubectl get " + appConfig); !strings.Contains(out, `"mode":"blue"`) {
		t.Fatalf("get printed %q", out)
	}

	// kubectl edit hands the document to the page and applies what comes back.
	if err := client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl edit "+appConfig+"\r")); err != nil {
		t.Fatal(err)
	}
	edit := client.control()
	content, _ := edit["content"].(string)
	if edit["type"] != "edit" || edit["title"] != "kubectl edit "+appConfig || !strings.Contains(content, `"mode":"blue"`) {
		t.Fatalf("edit request %v", edit)
	}
	client.conn.WriteJSON(map[string]any{"type": "edited", "id": edit["id"], "content": strings.Replace(content, "blue", "green", 1)})
	client.until("$ ")
	if lab.child.ConfigMap("infra/app")["mode"] != "green" {
		t.Fatalf("the edit did not reach the child: %v", lab.child.ConfigMap("infra/app"))
	}
	// Cancelling in the page changes nothing.
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl edit "+appConfig+"\r"))
	edit = client.control()
	client.conn.WriteJSON(map[string]any{"type": "edit-cancel", "id": edit["id"]})
	if out := client.until("$ "); !strings.Contains(out, "Edit cancelled") || lab.child.ConfigMap("infra/app")["mode"] != "green" {
		t.Fatalf("cancelled edit printed %q", out)
	}

	// A change asks first, and happens only after "y".
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl delete "+appConfig+"\r"))
	client.until("输入 y 执行，其他取消: ")
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("n\r"))
	if out := client.until("$ "); !strings.Contains(out, "已取消") || lab.child.ConfigMap("infra/app") == nil {
		t.Fatalf("declined delete printed %q", out)
	}
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl delete "+appConfig+"\r"))
	client.until("输入 y 执行，其他取消: ")
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("y\r"))
	client.until("$ ")
	if lab.child.ConfigMap("infra/app") != nil {
		t.Fatal("the confirmed delete did not reach the child")
	}

	client.conn.WriteMessage(websocket.BinaryMessage, []byte("exit\r"))
	if closed := client.control(); closed["type"] != "closed" || closed["reason"] != "exit" {
		t.Fatalf("closed message %v", closed)
	}
	client.ended()
	eventually(t, "the session was released", lab.released)

	// Who ran what where, without document contents or credentials.
	audit := log.String()
	for _, want := range []string{
		`msg="kubectl terminal opened" user=ops cluster=` + kubetest.ClusterID + ` mode=readwrite`,
		`msg="kubectl terminal command" user=ops cluster=` + kubetest.ClusterID + ` command="get ` + appConfig + `" mutating=false exit=0`,
		`command="edit ` + appConfig + `" mutating=true exit=0`, `command="delete ` + appConfig + `" mutating=true exit=0`,
		`msg="kubectl terminal closed" user=ops cluster=` + kubetest.ClusterID + ` reason=exit`} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit log lacks %q:\n%s", want, audit)
		}
	}
	for _, secret := range []string{"blue", "green", kubetest.DeployerToken, kubetest.ParentToken} {
		if strings.Contains(audit, secret) {
			t.Errorf("audit log contains %q:\n%s", secret, audit)
		}
	}
	if strings.Count(audit, "kubectl terminal command") != 4 {
		t.Errorf("declined commands were recorded as run:\n%s", audit)
	}
}

func TestReadOnlyKubectlWindowChangesNothing(t *testing.T) {
	lab := newKubectlLab(t, false, testGatewayKey)
	client, ready := lab.open("ops")
	if ready["mode"] != "readonly" {
		t.Fatalf("ready message %v", ready)
	}
	if !strings.Contains(workspaceGET(lab.handler, "/console/api/context").Body.String(), `"childKubectl":"readonly"`) {
		t.Fatal("the capability does not say read-only")
	}
	for _, line := range []string{"kubectl delete " + appConfig, "kubectl edit " + appConfig} {
		if out := client.run(line); !strings.Contains(out, "只读模式") {
			t.Fatalf("%s printed %q", line, out)
		}
	}
	if out := client.run("kubectl get " + appConfig); !strings.Contains(out, `"mode":"blue"`) {
		t.Fatalf("get printed %q", out)
	}
	for _, request := range lab.child.Requests() {
		if !strings.HasPrefix(request, "GET ") {
			t.Fatalf("a read-only window sent %s", request)
		}
	}
	if lab.child.ConfigMap("infra/app")["mode"] != "blue" {
		t.Fatal("the object changed")
	}
}

func TestKubectlWindowAccessAndLifecycle(t *testing.T) {
	lab := newKubectlLab(t, true, testGatewayKey)
	for name, tc := range map[string]struct {
		edit   func(http.Header)
		status int
	}{
		"no gateway key":   {func(h http.Header) { h.Del("X-Diagnostics-Gateway-Key") }, 401},
		"not an operator":  {func(h http.Header) { h.Set("X-Diagnostics-User", "visitor") }, 403},
		"other origin":     {func(h http.Header) { h.Set("Origin", "https://attacker.invalid") }, 403},
		"no origin":        {func(h http.Header) { h.Del("Origin") }, 403},
		"cross-site fetch": {func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, 403},
	} {
		headers := lab.headers("ops")
		tc.edit(headers)
		conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers)
		if err == nil {
			conn.Close()
			t.Fatalf("%s: handshake accepted", name)
		}
		if res == nil || res.StatusCode != tc.status {
			t.Fatalf("%s: handshake answered %v, %v", name, res, err)
		}
	}
	for _, frame := range []any{
		map[string]any{"type": "login", "clusterId": kubetest.ClusterID},
		map[string]any{"type": "start", "clusterId": "not a cluster"},
		map[string]any{"type": "start"},
	} {
		client := lab.dial("ops")
		client.conn.WriteJSON(frame)
		if answer := client.control(); answer["type"] != "error" || answer["code"] != "invalid" {
			t.Errorf("frame %v answered %v", frame, answer)
		}
	}
	client := lab.dial("ops")
	client.conn.WriteJSON(map[string]any{"type": "start", "clusterId": "deadbeef-0000-0000-0000-000000000000"})
	if answer := client.control(); answer["code"] != "unavailable" || !strings.Contains(fmt.Sprint(answer["message"]), "子集群登记") {
		t.Fatalf("unregistered child answered %v", answer)
	}
	if len(lab.child.Requests()) != 0 || !lab.released() {
		t.Fatal("a refused session reached the child or kept a slot")
	}

	// Leaving the page stops what still runs and frees the slot.
	lab.windows.gate.maxPerUser = 1
	running, _ := lab.open("ops")
	running.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl logs "+appConfig+"\r"))
	running.until("following")
	second := lab.dial("ops")
	second.conn.WriteJSON(map[string]any{"type": "start", "clusterId": kubetest.ClusterID})
	if answer := second.control(); answer["code"] != "busy" {
		t.Fatalf("second window answered %v", answer)
	}
	running.conn.Close()
	eventually(t, "the abandoned window was released", lab.released)

	// A window nobody types in expires.
	lab.windows.gate.idle = 300 * time.Millisecond
	idle, _ := lab.open("ops")
	if closed := idle.control(); closed["type"] != "closed" || closed["reason"] != "idle" {
		t.Fatalf("idle window answered %v", closed)
	}
	eventually(t, "the expired window was released", lab.released)

	// Without a gateway, only a browser on the same machine gets in.
	local := newKubectlLab(t, false, "")
	if _, ready := local.open(""); ready["type"] != "ready" {
		t.Fatalf("local window answered %v", ready)
	}
	rebound := local.headers("")
	rebound.Set("Host", "dashboard.attacker.invalid")
	rebound.Set("Origin", "http://dashboard.attacker.invalid")
	if conn, res, err := websocket.DefaultDialer.Dial(local.endpoint, rebound); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("rebound host answered %v, %v", res, err)
	}
	if h := New(config.Config{BasePath: "/console"}); !strings.Contains(workspaceGET(h, "/console/api/context").Body.String(), `"childKubectl":""`) {
		t.Fatal("enabled by default")
	}
}
