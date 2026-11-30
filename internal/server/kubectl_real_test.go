package server

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	"github.com/gorilla/websocket"
	"net/http/httptest"
)

// Runs the installed kubectl through a command window against the stand-in
// child. It depends on the kubectl version of the machine, so it only runs
// when asked for: KUBECTL_E2E=1 go test -run RealKubectl ./internal/server/
func TestRealKubectlThroughTheCommandWindow(t *testing.T) {
	if os.Getenv("KUBECTL_E2E") == "" {
		t.Skip("set KUBECTL_E2E=1 to run the installed kubectl")
	}
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		t.Skip("kubectl is not installed")
	}
	self, _ := os.Executable()
	lab := &kubectlLab{terminalLab: &terminalLab{t: t}}
	lab.child = &kubetest.Child{ConfigMaps: map[string]map[string]string{"infra/app": {"mode": "blue"}, "infra/other": {"k": "v"}}}
	parent, explorer := lab.child.Start(t)
	access, err := kube.NewNodeAccess(parent, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	lab.handler = New(config.Config{BasePath: "/console"}, WithExplorer(explorer),
		WithKubectlTerminal(access, kubectl, self, true, "", nil), func(o *options) { lab.windows = o.kubectl })
	lab.nodes = &nodeTerminals{operators: lab.windows.operators}
	lab.server = httptest.NewServer(lab.handler)
	t.Cleanup(lab.server.Close)
	lab.endpoint = "ws" + strings.TrimPrefix(lab.server.URL, "http") + "/console/api/remote-diagnostics/kubectl"

	client, ready := lab.open("")
	if ready["type"] != "ready" {
		t.Fatalf("ready %v", ready)
	}
	out := client.run("kubectl version --short")
	t.Logf("version:\n%s", out)
	if out = client.run("kubectl get cm -n infra"); !strings.Contains(out, "app") || !strings.Contains(out, "other") {
		t.Fatalf("get cm printed:\n%s", out)
	}
	if out = client.run("kubectl get cm app -n infra -o yaml"); !strings.Contains(out, "mode: blue") {
		t.Fatalf("get -o yaml printed:\n%s", out)
	}
	if out = client.run("kc get cm -n infra -o jsonpath='{.items[*].metadata.name}'"); !strings.Contains(out, "app other") && !strings.Contains(out, "other app") {
		t.Fatalf("jsonpath printed:\n%s", out)
	}

	client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl edit cm app -n infra\r"))
	edit := client.control()
	content, _ := edit["content"].(string)
	if edit["type"] != "edit" || !strings.Contains(content, "mode: blue") {
		t.Fatalf("edit request %v", edit)
	}
	t.Logf("document handed to the page:\n%s", content)
	client.conn.WriteJSON(map[string]any{"type": "edited", "id": edit["id"], "content": strings.Replace(content, "mode: blue", "mode: green", 1)})
	out = client.until("$ ")
	t.Logf("after saving: %s", out)
	if lab.child.ConfigMap("infra/app")["mode"] != "green" || !strings.Contains(out, "edited") {
		t.Fatalf("edit result %v:\n%s", lab.child.ConfigMap("infra/app"), out)
	}

	client.conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl delete cm other -n infra\r"))
	client.until("输入 y 执行，其他取消: ")
	client.conn.WriteMessage(websocket.BinaryMessage, []byte("y\r"))
	out = client.until("$ ")
	if lab.child.ConfigMap("infra/other") != nil || !strings.Contains(out, "deleted") {
		t.Fatalf("delete result:\n%s", out)
	}
	if out = client.run("kubectl get cm -n infra --kubeconfig /dev/null"); !strings.Contains(out, "身份由看台决定") {
		t.Fatalf("redirected kubectl printed:\n%s", out)
	}
	t.Logf("requests that reached the child: %v", lab.child.Requests())
}
