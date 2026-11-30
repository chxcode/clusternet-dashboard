package remotessh_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/remotessh"
	"github.com/chxcode/clusternet-dashboard/internal/remotessh/sshtest"
	"golang.org/x/crypto/ssh"
)

const nodePassword = "node-only-secret"

func tcp(address string) remotessh.Dialer {
	return func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
}

func startNode(t *testing.T, node *sshtest.Node) (*sshtest.Node, remotessh.Dialer) {
	t.Helper()
	if node.Hostname == "" {
		node.Hostname = "edge-a"
	}
	node.User, node.Password = "ubuntu", nodePassword
	node.Start(t)
	return node, tcp(node.Addr)
}

// transcript collects terminal output until the wanted text has arrived.
type transcript struct {
	t      *testing.T
	source io.Reader
	seen   bytes.Buffer
}

func (r *transcript) until(want string) string {
	r.t.Helper()
	buf := make([]byte, 512)
	for !strings.Contains(r.seen.String(), want) {
		n, err := r.source.Read(buf)
		r.seen.Write(buf[:n])
		if err != nil {
			r.t.Fatalf("output ended before %q: %v\n%s", want, err, r.seen.String())
		}
	}
	out := r.seen.String()
	r.seen.Reset()
	return out
}

func open(t *testing.T, dial remotessh.Dialer, user, password string) (*remotessh.Session, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := remotessh.Open(ctx, dial, user, password, 120, 40)
	if err == nil {
		t.Cleanup(func() { session.Close() })
	}
	return session, err
}

func reason(err error) remotessh.Reason {
	var failure *remotessh.Error
	if errors.As(err, &failure) {
		return failure.Reason
	}
	return ""
}

func TestInteractiveShellOnRegisteredNode(t *testing.T) {
	node, dial := startNode(t, &sshtest.Node{})
	session, err := open(t, dial, "ubuntu", nodePassword)
	if err != nil {
		t.Fatal(err)
	}
	if session.HostKeyFingerprint() != ssh.FingerprintSHA256(node.HostKey) {
		t.Fatalf("fingerprint %q", session.HostKeyFingerprint())
	}
	out := &transcript{t: t, source: session}
	out.until("ubuntu@edge-a:~$ ")
	for command, want := range map[string]string{"hostname": "edge-a\r\n", "whoami": "ubuntu\r\n", "stty size": "40 120\r\n"} {
		if _, err := session.Write([]byte(command + "\r")); err != nil {
			t.Fatal(err)
		}
		if got := out.until("$ "); !strings.Contains(got, want) {
			t.Errorf("%s printed %q", command, got)
		}
	}
	if err := session.Resize(90, 30); err != nil {
		t.Fatal(err)
	}
	// The test node applies a window change independently of its input.
	for attempt := 0; ; attempt++ {
		session.Write([]byte("stty size\r"))
		if got := out.until("$ "); strings.Contains(got, "30 90\r\n") {
			break
		} else if attempt == 100 {
			t.Fatalf("resized terminal reported %q", got)
		}
		time.Sleep(10 * time.Millisecond)
	}

	session.Write([]byte("exit 3\r"))
	rest, err := io.ReadAll(session)
	if err != nil || !strings.Contains(string(rest), "logout") {
		t.Fatalf("output after exit: %q, %v", rest, err)
	}
	if code := session.ExitCode(); code != 3 {
		t.Fatalf("exit code %d", code)
	}
	if node.Attempts.Load() != 1 {
		t.Fatalf("password submitted %d times", node.Attempts.Load())
	}
}

func TestWrongPasswordIsSubmittedOnce(t *testing.T) {
	for name, node := range map[string]*sshtest.Node{"password": {}, "prompt": {PromptOnly: true}} {
		t.Run(name, func(t *testing.T) {
			node, dial := startNode(t, node)
			if _, err := open(t, dial, "ubuntu", "guess"); reason(err) != remotessh.Auth {
				t.Fatalf("wrong password: %v", err)
			} else if strings.Contains(err.Error(), "guess") {
				t.Fatal("error text quotes the password")
			}
			if _, err := open(t, dial, "root", nodePassword); reason(err) != remotessh.Auth {
				t.Fatalf("wrong account: %v", err)
			}
			if node.Attempts.Load() != 2 || node.Connections() != 0 {
				t.Fatalf("%d submissions for two logins, %d connections left", node.Attempts.Load(), node.Connections())
			}
			session, err := open(t, dial, "ubuntu", nodePassword)
			if err != nil {
				t.Fatalf("retry with the right password: %v", err)
			}
			(&transcript{t: t, source: session}).until("$ ")
		})
	}
}

func TestClassifiesNodesWithoutPasswordLoginOrService(t *testing.T) {
	node, dial := startNode(t, &sshtest.Node{NoPassword: true})
	if _, err := open(t, dial, "ubuntu", nodePassword); reason(err) != remotessh.Method {
		t.Fatalf("key-only node: %v", err)
	}
	if node.Attempts.Load() != 0 {
		t.Fatal("password submitted to a node that did not ask for one")
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := tcp(listener.Addr().String())
	listener.Close()
	if _, err := open(t, closed, "ubuntu", nodePassword); reason(err) != remotessh.Unreachable {
		t.Fatalf("closed port: %v", err)
	}

	// A peer that accepts the connection but never speaks SSH must not hold
	// the login open. A forwarded stream has no deadlines, so the context ends it.
	silent, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		if conn, err := silent.Accept(); err == nil {
			defer conn.Close()
			io.Copy(io.Discard, conn)
		}
	}()
	withoutDeadlines := func(ctx context.Context) (net.Conn, error) {
		conn, err := tcp(silent.Addr().String())(ctx)
		return noDeadlines{conn}, err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := remotessh.Open(ctx, withoutDeadlines, "ubuntu", nodePassword, 80, 24); reason(err) != remotessh.Unreachable || time.Since(start) > 5*time.Second {
		t.Fatalf("silent peer: %v after %s", err, time.Since(start))
	}
}

type noDeadlines struct{ net.Conn }

func (noDeadlines) SetDeadline(time.Time) error { return nil }

func TestValidUser(t *testing.T) {
	for _, name := range []string{"ubuntu", "root", "ops_1", "svc.deploy-2", "_apt"} {
		if !remotessh.ValidUser(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"", "-oProxyCommand=id", "a b", "user@host", "a;b", "名字", strings.Repeat("a", 65), "a\n"} {
		if remotessh.ValidUser(name) {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestCloseAndNodeLossEndTheSession(t *testing.T) {
	node, dial := startNode(t, &sshtest.Node{})
	session, err := open(t, dial, "ubuntu", nodePassword)
	if err != nil {
		t.Fatal(err)
	}
	(&transcript{t: t, source: session}).until("$ ")
	session.Close()
	session.Close()
	if _, err := session.Write([]byte("hostname\r")); err == nil {
		t.Fatal("closed session accepted input")
	}
	if _, err := session.Read(make([]byte, 8)); err == nil {
		t.Fatal("closed session produced output")
	}
	select {
	case <-session.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("closed session never reported its end")
	}
	for deadline := time.Now().Add(5 * time.Second); node.Connections() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("node still holds the closed connection")
		}
	}

	session, err = open(t, dial, "ubuntu", nodePassword)
	if err != nil {
		t.Fatal(err)
	}
	out := &transcript{t: t, source: session}
	out.until("$ ")
	node.Stop()
	if _, err := io.ReadAll(session); err != nil {
		t.Fatalf("output after node loss: %v", err)
	}
	if code := session.ExitCode(); code != -1 {
		t.Fatalf("lost node reported exit code %d", code)
	}
}

// A node that accepts the password and then never starts the shell must not
// hold the caller past the time it allowed for the login.
func TestStalledShellEndsWithTheLoginDeadline(t *testing.T) {
	node, dial := startNode(t, &sshtest.Node{StallShell: true})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	opened := make(chan error, 1)
	go func() {
		session, err := remotessh.Open(ctx, dial, "ubuntu", nodePassword, 120, 40)
		if err == nil {
			session.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		if reason(err) != remotessh.Shell {
			t.Fatalf("a stalled shell ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Open still waits for a shell that never starts")
	}
	deadline := time.Now().Add(2 * time.Second)
	for node.Connections() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if node.Connections() != 0 {
		t.Fatal("the connection to the stalled node stayed open")
	}
}
