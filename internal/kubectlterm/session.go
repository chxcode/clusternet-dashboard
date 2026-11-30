package kubectlterm

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// editorEnv tells this program that kubectl started it as the editor of a
// `kubectl edit`, and where to hand the file to the session.
const editorEnv = "CLUSTERNET_DASHBOARD_EDITOR"

const maxEditBytes = 1 << 20

// Browser is the operator's side of a session.
type Browser interface {
	io.Writer // terminal output
	// Edit shows content in the page's editor and returns what the operator
	// saved. save is false when the operator cancelled.
	Edit(ctx context.Context, title string, content []byte) (edited []byte, save bool, err error)
}

// Runner starts kubectl sessions.
type Runner struct {
	Kubectl string // absolute path of the kubectl binary
	Editor  string // absolute path of the program kubectl starts as editor: this executable
	// Audit receives one record per command that ran.
	Audit func(command string, mutating bool, exitCode int, took time.Duration)
}

// Session is one command window on one child cluster.
type Session struct {
	runner   Runner
	browser  Browser
	cluster  string
	readOnly bool
	dir      string
	env      []string
	editor   net.Listener
	release  func()

	input  chan []byte
	unread []byte
	closed chan struct{}
	close  sync.Once

	mu      sync.Mutex
	cols    int
	rows    int
	line    *term.Terminal
	tty     *os.File
	running *exec.Cmd
	title   string
}

// Start prepares a private directory and a loopback address through which
// kubectl reaches api. kubectl gets no credential: api adds the identity.
func (r Runner) Start(api http.Handler, cluster string, readOnly bool, cols, rows int, browser Browser) (*Session, error) {
	dir, err := os.MkdirTemp("", "kc-")
	if err != nil {
		return nil, err
	}
	s := &Session{runner: r, browser: browser, cluster: cluster, readOnly: readOnly, dir: dir, cols: cols, rows: rows,
		input: make(chan []byte, 256), closed: make(chan struct{})}
	fail := func(err error) (*Session, error) {
		s.Close()
		return nil, err
	}
	bin, tmp := filepath.Join(dir, "bin"), filepath.Join(dir, "tmp")
	for _, sub := range []string{bin, tmp} {
		if err := os.Mkdir(sub, 0o700); err != nil {
			return fail(err)
		}
	}
	// kubectl finds its editor here and nothing else: with this PATH it cannot
	// start plugins or any other program of the host.
	if err := os.Symlink(r.Editor, filepath.Join(bin, "editor")); err != nil {
		return fail(err)
	}
	// kubectl diff compares two directories of its own with this program.
	if diff, err := exec.LookPath("diff"); err == nil {
		_ = os.Symlink(diff, filepath.Join(bin, "diff"))
	}
	server, release, err := loopback.register(api)
	if err != nil {
		return fail(err)
	}
	s.release = release
	kubeconfig, _ := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "Config", "current-context": "child",
		"clusters": []any{map[string]any{"name": "child", "cluster": map[string]string{"server": server}}},
		"users":    []any{map[string]any{"name": "dashboard", "user": map[string]string{}}},
		"contexts": []any{map[string]any{"name": "child", "context": map[string]string{"cluster": "child", "user": "dashboard"}}},
	})
	if err := os.WriteFile(filepath.Join(dir, "kubeconfig"), kubeconfig, 0o600); err != nil {
		return fail(err)
	}
	socket := filepath.Join(dir, "e.sock")
	if s.editor, err = net.Listen("unix", socket); err != nil {
		return fail(err)
	}
	go s.serveEditor(tmp)
	s.env = []string{
		"PATH=" + bin, "HOME=" + dir, "TMPDIR=" + tmp, "KUBECONFIG=" + filepath.Join(dir, "kubeconfig"),
		"KUBE_EDITOR=" + filepath.Join(bin, "editor"), editorEnv + "=" + socket,
		"TERM=xterm-256color", "LANG=en_US.UTF-8",
	}
	return s, nil
}

// Input delivers keyboard input. It never blocks the caller: a command that
// does not read its terminal must not stall the browser connection.
func (s *Session) Input(data []byte) {
	select {
	case s.input <- append([]byte(nil), data...):
	default:
	}
}

func (s *Session) Resize(cols, rows int) {
	if cols < 1 || rows < 1 || cols > 500 || rows > 200 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cols, s.rows = cols, rows
	if s.line != nil {
		_ = s.line.SetSize(cols, rows)
	}
	if s.tty != nil {
		_ = pty.Setsize(s.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	}
}

// Close ends the session, stops a running command and removes its directory.
func (s *Session) Close() {
	s.close.Do(func() {
		close(s.closed)
		s.mu.Lock()
		if s.running != nil && s.running.Process != nil {
			_ = syscall.Kill(-s.running.Process.Pid, syscall.SIGKILL)
		}
		s.mu.Unlock()
		if s.editor != nil {
			_ = s.editor.Close()
		}
		if s.release != nil {
			s.release()
		}
		_ = os.RemoveAll(s.dir)
	})
}

// Read feeds the line editor while no command runs.
func (s *Session) Read(p []byte) (int, error) {
	if len(s.unread) == 0 {
		select {
		case s.unread = <-s.input:
		case <-s.closed:
			return 0, io.EOF
		}
		// Ctrl-C at the prompt discards the line, as in a shell. The line
		// editor would end the session instead.
		for i, b := range s.unread {
			if b == 0x03 {
				s.unread[i] = 0x15
			}
		}
	}
	n := copy(p, s.unread)
	s.unread = s.unread[n:]
	return n, nil
}

func (s *Session) Write(p []byte) (int, error) { return s.browser.Write(p) }

const help = `每行一条 kubectl 命令，在当前子集群上执行。kubectl 可以省略，也可以写成 kc。
  get / describe / logs / top / events / explain / rollout status ...   查询
  exec -it <pod> -- sh                                                  进入容器
  delete / scale / rollout restart / patch / label ...                  修改，执行前需要确认
  edit <资源> <名称>                                                    在页面的编辑器里修改并保存
  apply -f -                                                            粘贴 YAML，Ctrl-D 结束
不支持管道、重定向和读写本机文件的参数。Ctrl-C 中断正在运行的命令，exit 或 Ctrl-D 退出。
`

func crlf(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }

// Run reads and executes commands until the operator exits or ctx ends. It
// returns "exit" when the operator ended the session.
func (s *Session) Run(ctx context.Context) string {
	stop := context.AfterFunc(ctx, s.Close)
	defer stop()
	mode := "rw"
	if s.readOnly {
		mode = "ro"
	}
	prompt := s.cluster + " " + mode + " $ "
	line := term.NewTerminal(s, prompt)
	s.mu.Lock()
	s.line = line
	_ = line.SetSize(s.cols, s.rows)
	s.mu.Unlock()
	access := "可写：修改类命令会在执行前让你确认"
	if s.readOnly {
		access = "只读：修改子集群的命令会被拒绝"
	}
	fmt.Fprintf(line, "已连接子集群 %s（%s）。输入 kubectl 命令，help 查看说明，exit 退出。\n", s.cluster, access)
	for {
		text, err := line.ReadLine()
		if err != nil {
			select {
			case <-s.closed:
				return "closed"
			default:
				return "exit"
			}
		}
		switch text = strings.TrimSpace(text); text {
		case "":
			continue
		case "exit", "quit", "logout":
			return "exit"
		case "help", "?":
			fmt.Fprint(line, help)
			continue
		case "clear":
			_, _ = s.browser.Write([]byte("\x1b[2J\x1b[H"))
			continue
		}
		cmd, err := Parse(text)
		if err != nil {
			fmt.Fprintln(line, err.Error())
			continue
		}
		if s.readOnly && cmd.ChangesChild() {
			fmt.Fprintln(line, "当前是只读模式，这条命令会修改子集群，没有执行。")
			continue
		}
		if cmd.Confirm {
			line.SetPrompt("这条命令会修改子集群 " + s.cluster + "，输入 y 执行，其他取消: ")
			answer, err := line.ReadLine()
			line.SetPrompt(prompt)
			if err != nil || (strings.TrimSpace(answer) != "y" && strings.TrimSpace(answer) != "yes") {
				fmt.Fprintln(line, "已取消。")
				continue
			}
		}
		started := time.Now()
		code := s.exec(text, cmd)
		if s.runner.Audit != nil {
			s.runner.Audit(cmd.Summary(), cmd.ChangesChild(), code, time.Since(started))
		}
		select {
		case <-s.closed:
			return "closed"
		default:
		}
		if code != 0 {
			fmt.Fprintf(line, "（退出码 %d）\n", code)
		}
	}
}

// exec runs kubectl on a pseudo terminal that is connected to the browser, so
// exec -it, logs -f and Ctrl-C behave as in a local terminal.
func (s *Session) exec(text string, command Command) int {
	cmd := exec.Command(s.runner.Kubectl, command.Args...)
	cmd.Env, cmd.Dir = s.env, s.dir
	s.mu.Lock()
	size := &pty.Winsize{Cols: uint16(s.cols), Rows: uint16(s.rows)}
	s.mu.Unlock()
	tty, err := pty.StartWithSize(cmd, size)
	if err != nil {
		_, _ = s.browser.Write([]byte(crlf("无法启动 kubectl：" + err.Error() + "\n")))
		return -1
	}
	s.mu.Lock()
	s.tty, s.running, s.title = tty, cmd, text
	s.mu.Unlock()
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(s.browser, tty)
		close(copied)
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	for running := true; running; {
		select {
		case data := <-s.input:
			_, _ = tty.Write(data)
		case err = <-waited:
			running = false
		case <-s.closed:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			err = <-waited
			running = false
		}
	}
	// The remaining output arrives until the last holder of the terminal exits.
	select {
	case <-copied:
	case <-time.After(500 * time.Millisecond):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // something the command left behind
	}
	_ = tty.Close()
	<-copied
	s.mu.Lock()
	s.tty, s.running, s.title = nil, nil, ""
	s.mu.Unlock()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitCode()
	}
	return -1
}

// serveEditor answers the editor program that a `kubectl edit` started. The
// file never leaves the session directory: its content goes to the page's
// editor and what the operator saves is written back.
func (s *Session) serveEditor(tmp string) {
	for {
		conn, err := s.editor.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			ok := s.edit(conn, tmp)
			_, _ = fmt.Fprintf(conn, "{\"ok\":%t}\n", ok)
		}()
	}
}

func (s *Session) edit(conn net.Conn, tmp string) bool {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var request struct {
		File string `json:"file"`
	}
	raw, err := bufio.NewReader(io.LimitReader(conn, 4096)).ReadBytes('\n')
	if err != nil || json.Unmarshal(raw, &request) != nil {
		return false
	}
	// kubectl creates the file in TMPDIR, which is this session's own.
	file := filepath.Clean(request.File)
	info, err := os.Lstat(file)
	if err != nil || filepath.Dir(file) != tmp || !info.Mode().IsRegular() || info.Size() > maxEditBytes {
		return false
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	s.mu.Lock()
	title := s.title
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-s.closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	edited, save, err := s.browser.Edit(ctx, title, content)
	if err != nil {
		return false
	}
	// An unchanged file makes kubectl report that the edit was cancelled.
	if save && len(edited) <= maxEditBytes {
		return os.WriteFile(file, edited, 0o600) == nil
	}
	return true
}

// EditorRequested reports whether this process was started by kubectl as the
// editor of a session. The dashboard's main function checks it first.
func EditorRequested() bool { return os.Getenv(editorEnv) != "" }

// RunEditor hands the file kubectl wants edited to the session and waits
// until the operator is done. It returns the process exit code.
func RunEditor(args []string) int {
	if len(args) == 0 {
		return 2
	}
	file, err := filepath.Abs(args[len(args)-1])
	if err != nil {
		return 2
	}
	conn, err := net.Dial("unix", os.Getenv(editorEnv))
	if err != nil {
		return 1
	}
	defer conn.Close()
	request, _ := json.Marshal(map[string]string{"file": file})
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return 1
	}
	var reply struct {
		OK bool `json:"ok"`
	}
	if json.NewDecoder(conn).Decode(&reply) != nil || !reply.OK {
		return 1
	}
	return 0
}

// loopback is the address kubectl processes of all sessions connect to. Each
// session has its own unguessable path, which is the only thing its kubectl
// knows. It selects the session's API handler.
var loopback gateway

type gateway struct {
	mu       sync.Mutex
	address  string
	sessions map[string]http.Handler
}

func (g *gateway) register(api http.Handler) (server string, release func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.address == "" {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return "", nil, err
		}
		g.address, g.sessions = listener.Addr().String(), map[string]http.Handler{}
		go func() { _ = (&http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second}).Serve(listener) }()
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", nil, err
	}
	key := base64.RawURLEncoding.EncodeToString(secret)
	g.sessions[key] = api
	return "http://" + g.address + "/" + key, func() {
		g.mu.Lock()
		delete(g.sessions, key)
		g.mu.Unlock()
	}, nil
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	g.mu.Lock()
	api := g.sessions[key]
	address := g.address
	g.mu.Unlock()
	// Only a kubectl of a live session knows a key. A browser never does,
	// and could not reach this listener under another host name either.
	if api == nil || r.Host != address {
		http.NotFound(w, r)
		return
	}
	forwarded := r.Clone(r.Context())
	forwarded.URL.Path, forwarded.URL.RawPath = "/"+rest, ""
	api.ServeHTTP(w, forwarded)
}
