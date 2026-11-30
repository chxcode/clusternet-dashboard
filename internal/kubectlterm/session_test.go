package kubectlterm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"
)

// The test binary doubles as the two programs a session starts: a stand-in
// for kubectl, so these tests do not depend on an installed kubectl or its
// version, and the editor that kubectl launches.
func TestMain(m *testing.M) {
	switch {
	case filepath.Base(os.Args[0]) == "kubectl":
		os.Exit(standIn(os.Args[1:]))
	case EditorRequested():
		os.Exit(RunEditor(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func standIn(args []string) int {
	raw, err := os.ReadFile(os.Getenv("KUBECONFIG"))
	var config struct {
		Clusters []struct {
			Cluster struct{ Server string }
		}
	}
	if err != nil || json.Unmarshal(raw, &config) != nil || len(config.Clusters) != 1 {
		fmt.Println("no kubeconfig")
		return 3
	}
	server := config.Clusters[0].Cluster.Server
	do := func(method, path string, body []byte) (int, []byte) {
		req, _ := http.NewRequest(method, server+path, bytes.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, []byte(err.Error())
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	report := func(code int, body []byte) int {
		fmt.Printf("%s\n", body)
		if code != 200 {
			return 1
		}
		return 0
	}
	switch {
	case len(args) == 2 && args[0] == "get":
		return report(do("GET", args[1], nil))
	case len(args) == 2 && args[0] == "delete":
		return report(do("DELETE", args[1], nil))
	case len(args) == 2 && args[0] == "edit":
		code, body := do("GET", args[1], nil)
		if code != 200 {
			return report(code, body)
		}
		file, _ := os.CreateTemp("", "kubectl-edit-*.yaml")
		file.Write(body)
		file.Close()
		editor := exec.Command(os.Getenv("KUBE_EDITOR"), file.Name())
		editor.Stdin, editor.Stdout, editor.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := editor.Run(); err != nil {
			fmt.Println("error: the editor failed:", err)
			return 1
		}
		edited, _ := os.ReadFile(file.Name())
		if bytes.Equal(edited, body) {
			fmt.Println("Edit cancelled, no changes made.")
			return 0
		}
		return report(do("PUT", args[1], edited))
	case slices.Equal(args, []string{"logs", "sleep"}):
		fmt.Printf("sleeping pid=%d.\n", os.Getpid())
		time.Sleep(time.Minute)
	case slices.Equal(args, []string{"version", "env"}):
		names := os.Environ()
		sort.Strings(names)
		dir, _ := os.Getwd()
		fmt.Println("ENV " + strings.Join(names, " ") + " CWD=" + dir)
	case slices.Equal(args, []string{"version", "tty"}):
		cols, rows, _ := term.GetSize(int(os.Stdin.Fd()))
		fmt.Printf("terminal=%t size=%dx%d\n", term.IsTerminal(int(os.Stdin.Fd())), cols, rows)
	case slices.Equal(args, []string{"top", "programs"}):
		for _, program := range []string{"sh", "bash", "ls", "cat", "vi", "kubectl-plugin", "editor"} {
			_, err := exec.LookPath(program)
			fmt.Printf("%s=%t ", program, err == nil)
		}
		fmt.Println()
	case slices.Equal(args, []string{"apply", "-f", "-"}):
		pasted, _ := io.ReadAll(os.Stdin)
		fmt.Printf("applied %q\n", pasted)
	case slices.Equal(args, []string{"wait", "fail"}):
		return 7
	default:
		fmt.Println("stand-in kubectl:", args)
		return 2
	}
	return 0
}

// page stands in for the operator's browser.
type page struct {
	mu     sync.Mutex
	out    bytes.Buffer
	edits  []string
	change func(title string, content []byte) ([]byte, bool, error)
}

func (p *page) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.Write(data)
}

func (p *page) Edit(_ context.Context, title string, content []byte) ([]byte, bool, error) {
	p.mu.Lock()
	p.edits = append(p.edits, title+"\n"+string(content))
	change := p.change
	p.mu.Unlock()
	return change(title, content)
}

func (p *page) text() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

// api is a tiny child API with one object.
type api struct {
	mu       sync.Mutex
	object   string
	requests []string
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+r.URL.Path)
	switch {
	case r.URL.Path != "/api/v1/namespaces/infra/configmaps/app":
		http.Error(w, "not found: "+r.URL.Path, http.StatusNotFound)
	case r.Method == "GET":
		fmt.Fprint(w, a.object)
	case r.Method == "PUT":
		body, _ := io.ReadAll(r.Body)
		a.object = string(body)
		fmt.Fprint(w, "configmap/app edited")
	case r.Method == "DELETE":
		a.object = ""
		fmt.Fprint(w, `configmap "app" deleted`)
	}
}

func (a *api) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

type lab struct {
	t       *testing.T
	page    *page
	api     *api
	session *Session
	ended   chan string
	audit   chan string
	offset  int
}

func start(t *testing.T, readOnly bool) *lab {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	kubectl := filepath.Join(t.TempDir(), "kubectl")
	if err := os.Symlink(self, kubectl); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DASHBOARD_ONLY_SECRET", "must-not-reach-kubectl")
	l := &lab{t: t, page: &page{}, api: &api{object: "data:\n  mode: blue\n"}, ended: make(chan string, 1), audit: make(chan string, 16)}
	runner := Runner{Kubectl: kubectl, Editor: self, Audit: func(command string, mutating bool, code int, _ time.Duration) {
		l.audit <- fmt.Sprintf("%s mutating=%t exit=%d", command, mutating, code)
	}}
	l.session, err = runner.Start(l.api, "edge-a", readOnly, 100, 30, l.page)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); l.session.Close() })
	go func() { l.ended <- l.session.Run(ctx) }()
	l.expect("help 查看说明", "$ ")
	return l
}

// expect waits until everything in wants appeared since the last call and
// returns that output.
func (l *lab) expect(wants ...string) string {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		fresh := l.page.text()[l.offset:]
		found := true
		for _, want := range wants {
			found = found && strings.Contains(fresh, want)
		}
		if found {
			l.offset += len(fresh)
			return fresh
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("waiting for %q, got:\n%s", wants, fresh)
		}
	}
}

func (l *lab) enter(line string) { l.session.Input([]byte(line + "\r")) }

func (l *lab) audited() string {
	l.t.Helper()
	select {
	case record := <-l.audit:
		return record
	case <-time.After(5 * time.Second):
		l.t.Fatal("no audit record")
		return ""
	}
}

func TestSessionRunsOnlyKubectlInAnIsolatedEnvironment(t *testing.T) {
	l := start(t, false)
	if banner := l.page.text(); !strings.Contains(banner, "已连接子集群 edge-a（可写") || !strings.Contains(banner, "edge-a rw $ ") {
		t.Fatalf("banner %q", banner)
	}
	l.enter("help")
	l.expect("每行一条 kubectl 命令", "edge-a rw $ ")
	for line, hint := range map[string]string{"ls -la /": "只能运行 kubectl", "kubectl get po | grep x": "不支持管道",
		"kubectl get po --kubeconfig ~/.kube/config": "身份由看台决定", "kubectl apply -f /etc/passwd": "不读写看台所在机器上的文件"} {
		l.enter(line)
		l.expect(hint, "$ ")
	}
	if len(l.api.seen()) != 0 || len(l.audit) != 0 {
		t.Fatalf("a refused line ran: %v", l.api.seen())
	}

	l.enter("kubectl get /api/v1/namespaces/infra/configmaps/app")
	l.expect("mode: blue", "$ ")
	if record := l.audited(); record != "get /api/v1/namespaces/infra/configmaps/app mutating=false exit=0" {
		t.Fatalf("audit %q", record)
	}
	l.enter("kc get /api/v1/missing")
	l.expect("not found: /api/v1/missing", "（退出码 1）", "$ ")
	l.audited()

	// kubectl sees the session's directory and nothing of the dashboard's
	// environment, and finds no program to start but its editor.
	l.enter("version env")
	env := l.expect("CWD=", "$ ")
	for _, want := range []string{"HOME=" + l.session.dir, "TMPDIR=" + l.session.dir + "/tmp", "PATH=" + l.session.dir + "/bin ",
		"KUBECONFIG=" + l.session.dir + "/kubeconfig", "/" + filepath.Base(l.session.dir) + "\r\n", "KUBE_EDITOR=" + l.session.dir + "/bin/editor"} {
		if !strings.Contains(env, want) {
			t.Errorf("environment lacks %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, "DASHBOARD_ONLY_SECRET") || strings.Contains(env, os.Getenv("HOME")+" ") || strings.Count(env, "=") > 12 {
		t.Errorf("dashboard environment reached kubectl:\n%s", env)
	}
	l.enter("top programs")
	if programs := l.expect("editor=", "$ "); !strings.Contains(programs, "sh=false bash=false ls=false cat=false vi=false kubectl-plugin=false editor=true") {
		t.Fatalf("programs kubectl can start: %s", programs)
	}
	config, _ := os.ReadFile(filepath.Join(l.session.dir, "kubeconfig"))
	if !strings.Contains(string(config), `"server":"http://127.0.0.1:`) || strings.Contains(string(config), "token") {
		t.Fatalf("kubeconfig %s", config)
	}
	if info, _ := os.Stat(l.session.dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("session directory mode %v", info.Mode())
	}

	// A real terminal, sized like the page.
	l.enter("version tty")
	l.expect("terminal=true size=100x30", "$ ")
	l.session.Resize(132, 43)
	l.expect("$ ") // the line editor repaints its prompt for the new width
	l.enter("version tty")
	l.expect("terminal=true size=132x43", "$ ")
	l.enter("wait fail")
	l.expect("（退出码 7）", "$ ")

	l.enter("exit")
	if reason := <-l.ended; reason != "exit" {
		t.Fatalf("ended with %q", reason)
	}
}

func TestSessionAsksBeforeChangesAndRefusesThemWhenReadOnly(t *testing.T) {
	l := start(t, false)
	l.enter("kubectl delete /api/v1/namespaces/infra/configmaps/app")
	l.expect("这条命令会修改子集群 edge-a，输入 y 执行，其他取消: ")
	l.enter("n")
	l.expect("已取消", "edge-a rw $ ")
	l.enter("kubectl delete /api/v1/namespaces/infra/configmaps/app")
	l.expect("输入 y 执行")
	l.enter("")
	l.expect("已取消", "$ ")
	if len(l.api.seen()) != 0 || len(l.audit) != 0 {
		t.Fatalf("an unconfirmed change ran: %v", l.api.seen())
	}
	l.enter("kubectl delete /api/v1/namespaces/infra/configmaps/app")
	l.expect("输入 y 执行")
	l.enter("y")
	l.expect(`configmap "app" deleted`, "edge-a rw $ ")
	if requests := l.api.seen(); !slices.Equal(requests, []string{"DELETE /api/v1/namespaces/infra/configmaps/app"}) {
		t.Fatalf("requests %v", requests)
	}
	if record := l.audited(); record != "delete /api/v1/namespaces/infra/configmaps/app mutating=true exit=0" {
		t.Fatalf("audit %q", record)
	}

	ro := start(t, true)
	if banner := ro.page.text(); !strings.Contains(banner, "只读") || !strings.Contains(banner, "edge-a ro $ ") {
		t.Fatalf("banner %q", banner)
	}
	for _, line := range []string{"kubectl delete /api/v1/namespaces/infra/configmaps/app", "kubectl edit /api/v1/namespaces/infra/configmaps/app", "kubectl exec web -- id"} {
		ro.enter(line)
		ro.expect("当前是只读模式", "$ ")
	}
	ro.enter("kubectl get /api/v1/namespaces/infra/configmaps/app")
	ro.expect("mode: blue", "$ ")
	if requests := ro.api.seen(); !slices.Equal(requests, []string{"GET /api/v1/namespaces/infra/configmaps/app"}) {
		t.Fatalf("requests of the read-only session %v", requests)
	}
}

func TestEditHappensInThePageAndOnlyOnTheFileOfTheCommand(t *testing.T) {
	l := start(t, false)
	const target = "/api/v1/namespaces/infra/configmaps/app"
	l.page.change = func(_ string, content []byte) ([]byte, bool, error) {
		return bytes.ReplaceAll(content, []byte("blue"), []byte("green")), true, nil
	}
	l.enter("kubectl edit " + target)
	l.expect("configmap/app edited", "$ ")
	if l.api.object != "data:\n  mode: green\n" || !slices.Equal(l.api.seen(), []string{"GET " + target, "PUT " + target}) {
		t.Fatalf("object %q after %v", l.api.object, l.api.seen())
	}
	if len(l.page.edits) != 1 || l.page.edits[0] != "kubectl edit "+target+"\ndata:\n  mode: blue\n" {
		t.Fatalf("the page was asked to edit %q", l.page.edits)
	}
	if record := l.audited(); record != "edit "+target+" mutating=true exit=0" {
		t.Fatalf("audit %q", record)
	}

	// Cancelling leaves the object alone, and so does a page that went away.
	l.page.change = func(string, []byte) ([]byte, bool, error) { return []byte("data: {}\n"), false, nil }
	l.enter("kubectl edit " + target)
	l.expect("Edit cancelled, no changes made.", "$ ")
	l.page.change = func(string, []byte) ([]byte, bool, error) { return nil, false, errors.New("page closed") }
	l.enter("kubectl edit " + target)
	l.expect("the editor failed", "（退出码 1）", "$ ")
	l.page.change = func(string, []byte) ([]byte, bool, error) {
		return bytes.Repeat([]byte("x"), maxEditBytes+1), true, nil
	}
	l.enter("kubectl edit " + target)
	l.expect("Edit cancelled, no changes made.", "$ ")
	if l.api.object != "data:\n  mode: green\n" || len(l.api.seen()) != 5 {
		t.Fatalf("object %q after %v", l.api.object, l.api.seen())
	}

	// The editor channel hands out nothing but the temporary file of a
	// running edit: not a file elsewhere, not a link out of the directory.
	l.page.change = func(string, []byte) ([]byte, bool, error) {
		t.Error("asked to edit a foreign file")
		return nil, false, nil
	}
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("host secret"), 0o600)
	link := filepath.Join(l.session.dir, "tmp", "link.yaml")
	os.Symlink(outside, link)
	nested := filepath.Join(l.session.dir, "tmp", "sub")
	os.Mkdir(nested, 0o700)
	os.WriteFile(filepath.Join(nested, "x.yaml"), []byte("x"), 0o600)
	for _, file := range []string{outside, "/etc/passwd", link, filepath.Join(l.session.dir, "kubeconfig"),
		filepath.Join(l.session.dir, "tmp", "..", "kubeconfig"), filepath.Join(nested, "x.yaml"), filepath.Join(l.session.dir, "tmp", "missing.yaml")} {
		conn, err := net.Dial("unix", filepath.Join(l.session.dir, "e.sock"))
		if err != nil {
			t.Fatal(err)
		}
		request, _ := json.Marshal(map[string]string{"file": file})
		conn.Write(append(request, '\n'))
		reply, _ := io.ReadAll(conn)
		conn.Close()
		if strings.TrimSpace(string(reply)) != `{"ok":false}` {
			t.Errorf("%s: %s", file, reply)
		}
	}
	if content, _ := os.ReadFile(outside); string(content) != "host secret" {
		t.Fatal("a file outside the session was written")
	}
}

func TestInterruptPasteAndClose(t *testing.T) {
	l := start(t, false)
	// Ctrl-C at the prompt discards the line and keeps the session.
	l.session.Input([]byte("kubectl get /nothing\x03"))
	l.enter("version tty")
	l.expect("terminal=true", "$ ")
	if len(l.api.seen()) != 0 {
		t.Fatalf("the interrupted line ran: %v", l.api.seen())
	}
	// Ctrl-C interrupts a running command.
	l.enter("kubectl logs sleep")
	l.expect("sleeping")
	l.session.Input([]byte{0x03})
	l.expect("$ ")
	if record := l.audited(); !strings.HasPrefix(record, "version tty") {
		t.Fatalf("audit %q", record)
	}
	if record := l.audited(); !strings.HasPrefix(record, "logs sleep mutating=false exit=") || strings.HasSuffix(record, "exit=0") {
		t.Fatalf("audit of the interrupted command %q", record)
	}
	// Pasted YAML reaches the command, and Ctrl-D ends it.
	l.enter("kubectl apply -f -")
	l.expect("输入 y 执行")
	l.enter("y")
	l.session.Input([]byte("kind: ConfigMap\rdata: {}\r\x04"))
	l.expect(`applied "kind: ConfigMap\ndata: {}\n"`, "$ ")

	// Closing the session stops what runs and leaves nothing behind.
	l.enter("kubectl logs sleep")
	var pid int
	fmt.Sscanf(strings.Split(l.expect("sleeping pid=", "."), "pid=")[1], "%d", &pid)
	if pid == 0 || syscall.Kill(pid, 0) != nil {
		t.Fatalf("the command is not running as process %d", pid)
	}
	dir := l.session.dir
	config, _ := os.ReadFile(filepath.Join(dir, "kubeconfig"))
	server := strings.Split(strings.Split(string(config), `"server":"`)[1], `"`)[0]
	if res, err := http.Get(server + "/api/v1/namespaces/infra/configmaps/app"); err != nil || res.StatusCode != 200 {
		t.Fatalf("session address before close: %v %v", res, err)
	}
	l.session.Close()
	select {
	case reason := <-l.ended:
		if reason != "closed" {
			t.Fatalf("ended with %q", reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("session directory still exists: %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d outlived its session", pid)
		}
	}
	if res, err := http.Get(server + "/api/v1/namespaces/infra/configmaps/app"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("session address after close: %v %v", res, err)
	}
}

func TestLoopbackAddressServesOnlyAKnownSessionOnItsOwnHost(t *testing.T) {
	l := start(t, false)
	config, _ := os.ReadFile(filepath.Join(l.session.dir, "kubeconfig"))
	server := strings.Split(strings.Split(string(config), `"server":"`)[1], `"`)[0]
	address := strings.Split(strings.TrimPrefix(server, "http://"), "/")[0]
	get := func(url, host string) int {
		req, _ := http.NewRequest("GET", url, nil)
		if host != "" {
			req.Host = host
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	const path = "/api/v1/namespaces/infra/configmaps/app"
	if get(server+path, "") != 200 {
		t.Fatal("the session's own address does not work")
	}
	before := len(l.api.seen())
	for name, code := range map[string]int{
		"no key":       get("http://"+address+path, ""),
		"wrong key":    get("http://"+address+"/"+strings.Repeat("A", 43)+path, ""),
		"rebound host": get(server+path, "dashboard.attacker.invalid"),
	} {
		if code != http.StatusNotFound {
			t.Errorf("%s answered %d", name, code)
		}
	}
	if len(l.api.seen()) != before {
		t.Fatal("a request without the session key reached the API")
	}
	if !strings.HasPrefix(address, "127.0.0.1:") {
		t.Fatalf("listening on %s", address)
	}
}
