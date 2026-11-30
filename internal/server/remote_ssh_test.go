package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	"github.com/chxcode/clusternet-dashboard/internal/remotessh/sshtest"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
)

const terminalPassword = "node-only-secret"

// terminalLab serves the real handler in front of a stand-in parent cluster.
// Its child has four nodes: edge-a and edge-b run a host-network Pod and an
// SSH service, edge-c has no host-network Pod, and edge-d has no SSH service.
type terminalLab struct {
	t        *testing.T
	a, b     *sshtest.Node
	child    *kubetest.Child
	nodes    *nodeTerminals
	handler  http.Handler
	server   *httptest.Server
	endpoint string
}

func newTerminalLab(t *testing.T, gatewayKey string, extra ...Option) *terminalLab {
	t.Helper()
	lab := &terminalLab{t: t}
	lab.a = (&sshtest.Node{Hostname: "edge-a", User: "ubuntu", Password: terminalPassword}).Start(t)
	lab.b = (&sshtest.Node{Hostname: "edge-b", User: "ubuntu", Password: terminalPassword}).Start(t)
	lab.child = &kubetest.Child{
		Nodes: []corev1.Node{kubetest.Node("edge-a", "10.20.0.11", true), kubetest.Node("edge-b", "10.20.0.12", true),
			kubetest.Node("edge-c", "10.20.0.13", true), kubetest.Node("edge-d", "10.20.0.14", true)},
		Pods: []corev1.Pod{
			kubetest.Pod("infra", "nginx-a", "edge-a", true, corev1.PodRunning), kubetest.Pod("apps", "web-a", "edge-a", false, corev1.PodRunning),
			kubetest.Pod("infra", "nginx-b", "edge-b", true, corev1.PodRunning),
			kubetest.Pod("apps", "web-c", "edge-c", false, corev1.PodRunning),
			kubetest.Pod("infra", "nginx-d", "edge-d", true, corev1.PodRunning),
		},
		SSH: map[string]string{"edge-a": lab.a.Addr, "edge-b": lab.b.Addr},
	}
	parent, explorer := lab.child.Start(t)
	access, err := kube.NewNodeAccess(parent, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	lab.handler = New(config.Config{BasePath: "/console"}, append(extra, WithExplorer(explorer),
		WithNodeTerminal(access, gatewayKey, []string{"ops", " second-shift ", ""}), func(o *options) { lab.nodes = o.nodes })...)
	lab.server = httptest.NewServer(lab.handler)
	t.Cleanup(lab.server.Close)
	lab.endpoint = "ws" + strings.TrimPrefix(lab.server.URL, "http") + "/console/api/remote-diagnostics/ssh"
	return lab
}

// headers are what a browser sends through the authenticated gateway.
func (lab *terminalLab) headers(user string) http.Header {
	h := http.Header{"Origin": {lab.server.URL}}
	if lab.nodes.gatewayKey != "" {
		h.Set("X-Diagnostics-User", user)
		h.Set("X-Diagnostics-Gateway-Key", lab.nodes.gatewayKey)
	}
	return h
}

type terminalClient struct {
	t    *testing.T
	conn *websocket.Conn
	seen bytes.Buffer
}

func (lab *terminalLab) dial(user string) *terminalClient {
	lab.t.Helper()
	conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, lab.headers(user))
	if err != nil {
		lab.t.Fatalf("handshake: %v (%v)", err, res)
	}
	lab.t.Cleanup(func() { conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	return &terminalClient{t: lab.t, conn: conn}
}

func loginFrame(node, user, password string) map[string]any {
	return map[string]any{"type": "login", "clusterId": kubetest.ClusterID, "node": node, "username": user, "password": password, "cols": 100, "rows": 30}
}

// login submits credentials and returns the first control message.
func (lab *terminalLab) login(operator, node, user, password string) (*terminalClient, map[string]any) {
	lab.t.Helper()
	client := lab.dial(operator)
	if err := client.conn.WriteJSON(loginFrame(node, user, password)); err != nil {
		lab.t.Fatal(err)
	}
	return client, client.control()
}

// control returns the next JSON message and keeps terminal output for until.
func (c *terminalClient) control() map[string]any {
	c.t.Helper()
	for {
		kind, data, err := c.conn.ReadMessage()
		if err != nil {
			c.t.Fatalf("connection ended before a control message: %v\n%s", err, c.seen.String())
		}
		if kind == websocket.BinaryMessage {
			c.seen.Write(data)
			continue
		}
		var message map[string]any
		if err := json.Unmarshal(data, &message); err != nil {
			c.t.Fatalf("control message %q: %v", data, err)
		}
		return message
	}
}

func (c *terminalClient) until(want string) string {
	c.t.Helper()
	for !strings.Contains(c.seen.String(), want) {
		kind, data, err := c.conn.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			c.t.Fatalf("waiting for %q: kind %d, %q, %v\n%s", want, kind, data, err, c.seen.String())
		}
		c.seen.Write(data)
	}
	out := c.seen.String()
	c.seen.Reset()
	return out
}

func (c *terminalClient) run(command string) string {
	c.t.Helper()
	if err := c.conn.WriteMessage(websocket.BinaryMessage, []byte(command+"\r")); err != nil {
		c.t.Fatal(err)
	}
	return c.until("$ ")
}

// ended asserts that the server closed the connection after its last message.
func (c *terminalClient) ended() {
	c.t.Helper()
	if _, _, err := c.conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		c.t.Fatalf("expected a normal close, got %v", err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
	}
}

// idle reports that no session slot and no connection to a node is left.
func (lab *terminalLab) idle() bool {
	gate := lab.nodes.gate
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.total == 0 && len(gate.open) == 0 && lab.a.Connections() == 0 && lab.b.Connections() == 0
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureLog(t *testing.T) *lockedBuffer {
	t.Helper()
	previous, out := slog.Default(), &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return out
}

func TestNodeTerminalRunsCommandsOnTheSelectedNode(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	log := captureLog(t)
	a, ready := lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	if ready["type"] != "ready" || ready["node"] != "edge-a" || ready["user"] != "ubuntu" || ready["via"] != "infra/nginx-a" ||
		ready["hostKey"] != ssh.FingerprintSHA256(lab.a.HostKey) || ready["idleSeconds"] != float64(900) {
		t.Fatalf("ready message %v", ready)
	}
	a.until("ubuntu@edge-a:~$ ")
	if out := a.run("hostname"); !strings.Contains(out, "\r\nedge-a\r\n") {
		t.Errorf("hostname on A printed %q", out)
	}
	if out := a.run("whoami"); !strings.Contains(out, "\r\nubuntu\r\n") {
		t.Errorf("whoami on A printed %q", out)
	}
	if out := a.run("stty size"); !strings.Contains(out, "30 100\r\n") {
		t.Errorf("initial size %q", out)
	}
	if err := a.conn.WriteJSON(map[string]any{"type": "resize", "cols": 132, "rows": 43}); err != nil {
		t.Fatal(err)
	}
	// The test node applies a window change independently of its input.
	for attempt := 0; ; attempt++ {
		if out := a.run("stty size"); strings.Contains(out, "43 132\r\n") {
			break
		} else if attempt == 100 {
			t.Fatalf("resized terminal %q", out)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Leaving A for B closes the browser connection. A's shell must end with it.
	a.conn.Close()
	eventually(t, "node A dropped the abandoned session", lab.idle)
	b, ready := lab.login("ops", "edge-b", "ubuntu", terminalPassword)
	if ready["type"] != "ready" || ready["node"] != "edge-b" || ready["via"] != "infra/nginx-b" || ready["hostKey"] != ssh.FingerprintSHA256(lab.b.HostKey) {
		t.Fatalf("ready message for B %v", ready)
	}
	b.until("$ ")
	if out := b.run("hostname"); !strings.Contains(out, "\r\nedge-b\r\n") || strings.Contains(out, "edge-a") {
		t.Errorf("hostname on B printed %q", out)
	}
	if lab.a.Connections() != 0 || lab.b.Connections() != 1 {
		t.Fatalf("open node connections: A %d, B %d", lab.a.Connections(), lab.b.Connections())
	}

	// exit ends the shell, reports its status and closes the connection.
	if err := b.conn.WriteMessage(websocket.BinaryMessage, []byte("exit 7\r")); err != nil {
		t.Fatal(err)
	}
	if closed := b.control(); closed["type"] != "closed" || closed["reason"] != "exit" || closed["exitCode"] != float64(7) {
		t.Fatalf("closed message %v", closed)
	}
	b.ended()
	eventually(t, "all sessions were released", lab.idle)
	// Each login went through the host-network Pod of its own node to port 22.
	if forwards := lab.child.Forwards(); len(forwards) != 2 || forwards[0] != "infra/nginx-a:22" || forwards[1] != "infra/nginx-b:22" {
		t.Fatalf("forwards %v", forwards)
	}

	// The audit trail names who reached which node through which Pod. It holds
	// neither a credential nor anything typed into or printed by the terminal.
	audit := log.String()
	for _, want := range []string{
		`msg="node terminal opened" user=ops cluster=` + kubetest.ClusterID + ` node=edge-a login=ubuntu via=infra/nginx-a hostKey=SHA256:`,
		`msg="node terminal closed" user=ops cluster=` + kubetest.ClusterID + ` node=edge-a login=ubuntu via=infra/nginx-a reason=browser`,
		`node=edge-b login=ubuntu via=infra/nginx-b reason=exit`} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit log lacks %q:\n%s", want, audit)
		}
	}
	for _, secret := range []string{terminalPassword, kubetest.DeployerToken, kubetest.ParentToken, "whoami", "stty", "Welcome"} {
		if strings.Contains(audit, secret) {
			t.Errorf("audit log contains %q:\n%s", secret, audit)
		}
	}
}

func TestNodeTerminalWrongPasswordCanBeRetriedAndIsThrottled(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	log := captureLog(t)
	client, failed := lab.login("ops", "edge-a", "ubuntu", "wrong-guess")
	if failed["type"] != "error" || failed["code"] != "auth" || !strings.Contains(fmt.Sprint(failed["message"]), "认证失败") {
		t.Fatalf("wrong password answered %v", failed)
	}
	client.ended()
	if client.seen.Len() != 0 {
		t.Fatalf("terminal output without authentication: %q", client.seen.String())
	}
	eventually(t, "the failed login left no session", lab.idle)
	if lab.a.Attempts.Load() != 1 {
		t.Fatalf("one wrong login submitted the password %d times", lab.a.Attempts.Load())
	}

	client, ready := lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	if ready["type"] != "ready" {
		t.Fatalf("retry answered %v", ready)
	}
	client.until("$ ")
	client.conn.Close()

	// Five rejected passwords in the window stop further guesses at this node
	// by this operator before they reach the node. Other pairs are unaffected.
	for range 4 {
		if _, failed := lab.login("ops", "edge-a", "ubuntu", "wrong-guess"); failed["code"] != "auth" {
			t.Fatalf("wrong password answered %v", failed)
		}
	}
	before, forwards := lab.a.Attempts.Load(), len(lab.child.Forwards())
	if _, refused := lab.login("ops", "edge-a", "ubuntu", terminalPassword); refused["type"] != "error" || refused["code"] != "throttled" {
		t.Fatalf("sixth attempt answered %v", refused)
	}
	if lab.a.Attempts.Load() != before || len(lab.child.Forwards()) != forwards {
		t.Fatal("a throttled attempt reached the child cluster")
	}
	if _, ready := lab.login("ops", "edge-b", "ubuntu", terminalPassword); ready["type"] != "ready" {
		t.Fatalf("other node answered %v", ready)
	}
	// A login frame without a size gets a conventional terminal.
	sized := lab.dial("second-shift")
	if err := sized.conn.WriteJSON(map[string]any{"type": "login", "clusterId": kubetest.ClusterID, "node": "edge-a", "username": "ubuntu", "password": terminalPassword}); err != nil {
		t.Fatal(err)
	}
	if ready := sized.control(); ready["type"] != "ready" {
		t.Fatalf("other operator answered %v", ready)
	}
	sized.until("$ ")
	if out := sized.run("stty size"); !strings.Contains(out, "24 80\r\n") {
		t.Fatalf("default terminal size %q", out)
	}
	lab.nodes.gate.failureWindow = 0
	if _, ready := lab.login("ops", "edge-a", "ubuntu", terminalPassword); ready["type"] != "ready" {
		t.Fatalf("login after the window answered %v", ready)
	}
	if audit := log.String(); strings.Contains(audit, "wrong-guess") || strings.Contains(audit, terminalPassword) ||
		!strings.Contains(audit, `msg="node terminal login failed" user=ops cluster=`+kubetest.ClusterID+` node=edge-a reason=auth via=infra/nginx-a`) {
		t.Fatalf("unexpected audit log:\n%s", audit)
	}
}

func TestNodeTerminalExplainsNodesItCannotReach(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	log := captureLog(t)
	for name, tc := range map[string]struct{ node, code, hint string }{
		"no host-network pod": {"edge-c", "unavailable", "hostNetwork: true"},
		"unknown node":        {"edge-z", "unavailable", "hostNetwork: true"},
		"no SSH service":      {"edge-d", "unreachable", "没能连上该节点的 SSH 端口"},
	} {
		t.Run(name, func(t *testing.T) {
			client, answer := lab.login("ops", tc.node, "ubuntu", terminalPassword)
			if answer["type"] != "error" || answer["code"] != tc.code || !strings.Contains(fmt.Sprint(answer["message"]), tc.hint) {
				t.Fatalf("answer %v", answer)
			}
			client.ended()
		})
	}
	// The reason a forward failed is for the administrator, not the browser.
	if audit := log.String(); !strings.Contains(audit, "node=edge-d reason=unreachable via=infra/nginx-d cause=") || !strings.Contains(audit, "connection refused") {
		t.Fatalf("audit log lacks the refused port:\n%s", audit)
	}
	if lab.a.Attempts.Load() != 0 || lab.b.Attempts.Load() != 0 || !lab.idle() {
		t.Fatal("a refused login submitted the password to a node")
	}

	// The first frame alone fixes the target. Nothing in it may name an
	// address or a Pod, and nothing but a complete login is acted on.
	lists := lab.child.Lists()
	invalid := []any{
		map[string]any{"type": "login", "clusterId": kubetest.ClusterID, "node": "edge-a", "username": "ubuntu", "password": terminalPassword, "sshHost": "127.0.0.1"},
		map[string]any{"type": "login", "clusterId": kubetest.ClusterID, "node": "edge-a", "username": "ubuntu", "password": terminalPassword, "pod": "web-a"},
		map[string]any{"type": "login", "clusterId": "not a cluster", "node": "edge-a", "username": "ubuntu", "password": terminalPassword},
		map[string]any{"type": "login", "clusterId": "not-a-cluster", "node": "edge-a", "username": "ubuntu", "password": terminalPassword},
		map[string]any{"type": "resize", "cols": 80, "rows": 24},
		loginFrame("edge-a", "ubuntu", ""),
		loginFrame("edge-a", "-oProxyCommand=id", terminalPassword),
		loginFrame("edge-a", "ubuntu", strings.Repeat("p", 257)),
		loginFrame("edge-a,spec.nodeName=edge-b", "ubuntu", terminalPassword),
		loginFrame("", "ubuntu", terminalPassword),
	}
	for _, frame := range invalid {
		client := lab.dial("ops")
		if err := client.conn.WriteJSON(frame); err != nil {
			t.Fatal(err)
		}
		if answer := client.control(); answer["type"] != "error" || answer["code"] != "invalid" {
			t.Errorf("frame %v answered %v", frame, answer)
		}
		client.ended()
	}
	client := lab.dial("ops")
	raw, _ := json.Marshal(loginFrame("edge-a", "ubuntu", terminalPassword))
	if err := client.conn.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatal(err)
	}
	if answer := client.control(); answer["code"] != "invalid" {
		t.Errorf("binary login answered %v", answer)
	}
	if lab.child.Lists() != lists || lab.a.Attempts.Load() != 0 || !lab.idle() {
		t.Fatal("an invalid login reached the child cluster")
	}
}

func TestNodeTerminalNeedsAnOnlineChild(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	offline := &kubetest.Child{Offline: true}
	parent, explorer := offline.Start(t)
	access, err := kube.NewNodeAccess(parent, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	lab.nodes.access = access
	client, answer := lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	if answer["type"] != "error" || answer["code"] != "unavailable" || !strings.Contains(fmt.Sprint(answer["message"]), "离线") {
		t.Fatalf("offline child answered %v", answer)
	}
	client.ended()
	res := lab.post("nodes", lab.headers("ops"), `{"clusterId":"`+kubetest.ClusterID+`"}`)
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "离线") {
		t.Fatalf("offline child listed %d %s", res.Code, res.Body.String())
	}
}

func (lab *terminalLab) post(action string, headers http.Header, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/remote-diagnostics/"+action, strings.NewReader(body))
	req.Header = headers.Clone()
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if host := req.Header.Get("Host"); host != "" {
		req.Host = host
	}
	res := httptest.NewRecorder()
	lab.handler.ServeHTTP(res, req)
	return res
}

func TestNodeDirectoryListsNodesAndWhatTheyNeed(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	res := lab.post("nodes", lab.headers("ops"), `{"clusterId":"`+kubetest.ClusterID+`"}`)
	var body struct{ Nodes []kube.ChildNode }
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" || len(body.Nodes) != 4 {
		t.Fatalf("directory %d %s", res.Code, res.Body.String())
	}
	for i, want := range []kube.ChildNode{
		{Name: "edge-a", Address: "10.20.0.11", Ready: true, Terminal: true}, {Name: "edge-b", Address: "10.20.0.12", Ready: true, Terminal: true},
		{Name: "edge-c", Address: "10.20.0.13", Ready: true, Reason: kube.NoJumpPodHint}, {Name: "edge-d", Address: "10.20.0.14", Ready: true, Terminal: true},
	} {
		if body.Nodes[i] != want {
			t.Errorf("node %d: %+v", i, body.Nodes[i])
		}
	}
	if raw := res.Body.String(); strings.Contains(raw, kubetest.DeployerToken) || strings.Contains(raw, "nginx") {
		t.Fatalf("directory exposes server-side detail: %s", raw)
	}
	if len(lab.child.Forwards()) != 0 {
		t.Fatal("listing nodes opened a port forward")
	}

	context := workspaceGET(lab.handler, "/console/api/context")
	var flags map[string]any
	if err := json.Unmarshal(context.Body.Bytes(), &flags); err != nil || flags["nodeTerminal"] != true {
		t.Fatalf("capabilities %s", context.Body.String())
	}
	if disabled := workspaceGET(New(config.Config{BasePath: "/console"}), "/console/api/context"); !strings.Contains(disabled.Body.String(), `"nodeTerminal":false`) {
		t.Fatalf("capabilities without the feature %s", disabled.Body.String())
	}

	valid := `{"clusterId":"` + kubetest.ClusterID + `"}`
	for name, tc := range map[string]struct {
		edit   func(http.Header)
		body   string
		status int
	}{
		"no gateway key":  {func(h http.Header) { h.Del("X-Diagnostics-Gateway-Key") }, valid, 401},
		"not an operator": {func(h http.Header) { h.Set("X-Diagnostics-User", "visitor") }, valid, 403},
		"other origin":    {func(h http.Header) { h.Set("Origin", "https://attacker.invalid") }, valid, 403},
		"no origin":       {func(h http.Header) { h.Del("Origin") }, valid, 403},
		"form post":       {func(h http.Header) { h.Set("Content-Type", "text/plain") }, valid, 415},
		"extra field":     {func(http.Header) {}, `{"clusterId":"` + kubetest.ClusterID + `","node":"edge-a"}`, 400},
		"invalid cluster": {func(http.Header) {}, `{"clusterId":"../other"}`, 400},
		"unknown cluster": {func(http.Header) {}, `{"clusterId":"deadbeef-0000-0000-0000-000000000000"}`, 503},
	} {
		headers := lab.headers("ops")
		tc.edit(headers)
		if res := lab.post("nodes", headers, tc.body); res.Code != tc.status || strings.Contains(res.Body.String(), "edge-a") {
			t.Errorf("%s: %d %s", name, res.Code, res.Body.String())
		}
	}
	if res := lab.post("nodes", lab.headers("ops"), valid); res.Code != 200 {
		t.Fatalf("directory after refusals %d", res.Code)
	}
	disabled := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/remote-diagnostics/nodes", strings.NewReader(valid))
	req.Header = lab.headers("ops")
	req.Header.Set("Content-Type", "application/json")
	New(config.Config{BasePath: "/console"}).ServeHTTP(disabled, req)
	if disabled.Code != http.StatusForbidden {
		t.Fatalf("disabled deployment answered %d", disabled.Code)
	}
}

func TestNodeTerminalHandshakeRequiresAnOperatorAndSameOrigin(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	for name, tc := range map[string]struct {
		edit   func(http.Header)
		status int
	}{
		"no gateway key":    {func(h http.Header) { h.Del("X-Diagnostics-Gateway-Key") }, 401},
		"wrong gateway key": {func(h http.Header) { h.Set("X-Diagnostics-Gateway-Key", strings.Repeat("x", 40)) }, 401},
		"no user":           {func(h http.Header) { h.Del("X-Diagnostics-User") }, 401},
		"two users":         {func(h http.Header) { h.Add("X-Diagnostics-User", "ops") }, 401},
		"not an operator":   {func(h http.Header) { h.Set("X-Diagnostics-User", "visitor") }, 403},
		"empty list entry":  {func(h http.Header) { h.Set("X-Diagnostics-User", " ") }, 401},
		"other origin":      {func(h http.Header) { h.Set("Origin", "https://attacker.invalid") }, 403},
		"no origin":         {func(h http.Header) { h.Del("Origin") }, 403},
		"cross-site fetch":  {func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, 403},
	} {
		t.Run(name, func(t *testing.T) {
			headers := lab.headers("ops")
			tc.edit(headers)
			conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers)
			if err == nil {
				conn.Close()
				t.Fatal("handshake accepted")
			}
			if res == nil || res.StatusCode != tc.status || res.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("handshake answered %v, %v", res, err)
			}
		})
	}
	if lab.child.Lists() != 0 {
		t.Fatal("a refused handshake reached the child cluster")
	}
	// A plain request is not a terminal, and the feature is absent unless enabled.
	req := httptest.NewRequest(http.MethodGet, lab.server.URL+"/console/api/remote-diagnostics/ssh", nil)
	req.Header = lab.headers("ops")
	res := httptest.NewRecorder()
	lab.handler.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("plain GET answered %d", res.Code)
	}
	res = httptest.NewRecorder()
	New(config.Config{BasePath: "/console"}).ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("disabled deployment answered %d", res.Code)
	}
	if res := lab.post("ssh", lab.headers("ops"), `{}`); res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST login answered %d", res.Code)
	}
	// A gateway key that is too short to be a secret does not enable anything.
	if h := New(config.Config{BasePath: "/console"}, WithNodeTerminal(lab.nodes.access, "short", nil)); !strings.Contains(workspaceGET(h, "/console/api/context").Body.String(), `"nodeTerminal":false`) {
		t.Fatal("enabled with a weak gateway key")
	}
}

// Without a gateway the dashboard is a local tool: a browser on the same
// machine may use it, and a page of another site may not, whatever name that
// site makes the browser resolve to the loopback address.
func TestNodeTerminalOnLoopbackWithoutAGateway(t *testing.T) {
	lab := newTerminalLab(t, "")
	log := captureLog(t)
	valid := `{"clusterId":"` + kubetest.ClusterID + `"}`
	if res := lab.post("nodes", lab.headers(""), valid); res.Code != 200 || !strings.Contains(res.Body.String(), `"name":"edge-a"`) {
		t.Fatalf("local directory %d %s", res.Code, res.Body.String())
	}
	client, ready := lab.login("", "edge-a", "ubuntu", terminalPassword)
	if ready["type"] != "ready" || ready["via"] != "infra/nginx-a" {
		t.Fatalf("local login answered %v", ready)
	}
	client.until("$ ")
	if out := client.run("hostname"); !strings.Contains(out, "\r\nedge-a\r\n") {
		t.Fatalf("hostname printed %q", out)
	}
	client.conn.Close()
	eventually(t, "the local session was released", lab.idle)
	if !strings.Contains(log.String(), `msg="node terminal opened" user=local cluster=`) {
		t.Fatalf("audit log:\n%s", log.String())
	}

	for name, edit := range map[string]func(http.Header){
		"rebound host": func(h http.Header) {
			h.Set("Host", "dashboard.attacker.invalid")
			h.Set("Origin", "http://dashboard.attacker.invalid")
		},
		"public address":      func(h http.Header) { h.Set("Host", "203.0.113.7:8080"); h.Set("Origin", "http://203.0.113.7:8080") },
		"other site's script": func(h http.Header) { h.Set("Origin", "https://attacker.invalid") },
		"no origin":           func(h http.Header) { h.Del("Origin") },
	} {
		headers := lab.headers("")
		edit(headers)
		if res := lab.post("nodes", headers, valid); res.Code != http.StatusForbidden {
			t.Errorf("%s: directory answered %d", name, res.Code)
		}
		conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers)
		if err == nil {
			conn.Close()
			t.Errorf("%s: handshake accepted", name)
		} else if res == nil || res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: handshake answered %v, %v", name, res, err)
		}
	}
	// Gateway headers mean nothing here, and do not turn into an identity.
	spoofed := lab.headers("")
	spoofed.Set("X-Diagnostics-User", "root")
	if res := lab.post("nodes", spoofed, valid); res.Code != 200 {
		t.Fatalf("local request with a user header answered %d", res.Code)
	}
}

func TestNodeTerminalExpiresWhenIdle(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	lab.nodes.gate.idle = 400 * time.Millisecond
	client, ready := lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	if ready["type"] != "ready" {
		t.Fatalf("answer %v", ready)
	}
	client.until("$ ")
	// Typing keeps the session. Output alone does not.
	for range 4 {
		time.Sleep(150 * time.Millisecond)
		client.run("hostname")
	}
	started := time.Now()
	if closed := client.control(); closed["type"] != "closed" || closed["reason"] != "idle" || !strings.Contains(fmt.Sprint(closed["message"]), "已过期") {
		t.Fatalf("idle session answered %v", closed)
	}
	if waited := time.Since(started); waited < 300*time.Millisecond {
		t.Fatalf("expired %s after the last key", waited)
	}
	client.ended()
	eventually(t, "the expired session was released", lab.idle)

	lab.nodes.gate.idle, lab.nodes.gate.lifetime = time.Hour, 200*time.Millisecond
	client, _ = lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	client.until("$ ")
	if closed := client.control(); closed["reason"] != "expired" {
		t.Fatalf("session past its lifetime answered %v", closed)
	}
	eventually(t, "the session past its lifetime was released", lab.idle)
}

func TestNodeTerminalReportsNodeLossAndLimitsSessions(t *testing.T) {
	lab := newTerminalLab(t, testGatewayKey)
	lab.nodes.gate.maxPerUser = 1
	first, ready := lab.login("ops", "edge-a", "ubuntu", terminalPassword)
	if ready["type"] != "ready" {
		t.Fatalf("answer %v", ready)
	}
	first.until("$ ")
	if _, refused := lab.login("ops", "edge-b", "ubuntu", terminalPassword); refused["code"] != "busy" {
		t.Fatalf("second session answered %v", refused)
	}
	if lab.b.Attempts.Load() != 0 {
		t.Fatal("a session over the limit reached the node")
	}
	lab.a.Stop()
	if closed := first.control(); closed["type"] != "closed" || closed["reason"] != "lost" {
		t.Fatalf("lost node answered %v", closed)
	}
	first.ended()
	eventually(t, "the lost session was released", lab.idle)
	if _, unreachable := lab.login("ops", "edge-a", "ubuntu", terminalPassword); unreachable["code"] != "unreachable" {
		t.Fatalf("stopped node answered %v", unreachable)
	}
	if _, ready := lab.login("ops", "edge-b", "ubuntu", terminalPassword); ready["type"] != "ready" {
		t.Fatalf("freed slot answered %v", ready)
	}
}
