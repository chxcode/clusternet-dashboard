// Package remotessh opens interactive shells on the nodes of child clusters.
// The caller supplies the transport, so the destination is never chosen by the
// browser. The password is used for one handshake and is not retained.
package remotessh

import (
	"context"
	"errors"
	"io"
	"net"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	handshakeTimeout  = 12 * time.Second
	keepaliveInterval = 30 * time.Second
	keepaliveTimeout  = 15 * time.Second

	MaxCols = 500
	MaxRows = 200
)

// Dialer connects to the SSH port of one node. For child clusters this is a
// port forward through the parent cluster, not a direct network connection.
type Dialer func(ctx context.Context) (net.Conn, error)

type Reason string

const (
	Unreachable Reason = "unreachable" // no SSH service answered on the node
	Auth        Reason = "auth"        // the node rejected the submitted password
	Method      Reason = "method"      // the node does not offer password login
	Shell       Reason = "shell"       // authenticated, but no interactive shell was granted
)

// Error classifies a failed login. Cause is for the server log only. It never
// contains the password and must not be sent to the browser.
type Error struct {
	Reason Reason
	Cause  error
}

func (e *Error) Error() string { return "ssh " + string(e.Reason) + ": " + e.Cause.Error() }
func (e *Error) Unwrap() error { return e.Cause }

var errPasswordSpent = errors.New("the password was already submitted once")

var loginName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

// ValidUser accepts login names of ordinary system accounts.
func ValidUser(name string) bool { return loginName.MatchString(name) }

// Session is one authenticated shell on a pseudo terminal.
type Session struct {
	client      *ssh.Client
	shell       *ssh.Session
	stdin       io.WriteCloser
	output      *io.PipeReader
	fingerprint string

	exited   chan struct{}
	exitCode int
	done     chan struct{}
	close    sync.Once
}

func clampSize(cols, rows int) (int, int) {
	return min(max(cols, 1), MaxCols), min(max(rows, 1), MaxRows)
}

// Open runs the SSH handshake on a connection from dial and submits the
// password at most once. The node's host key is not compared with a stored
// value: the caller reaches the node over an authenticated cluster path. Its
// fingerprint is reported so operators and the audit log can see it.
func Open(ctx context.Context, dial Dialer, user, password string, cols, rows int) (*Session, error) {
	// The key exchange runs on a library goroutine.
	var keySeen, passwordSent atomic.Bool
	var fingerprint atomic.Value
	config := &ssh.ClientConfig{
		User:          user,
		ClientVersion: "SSH-2.0-clusternet-dashboard",
		HostKeyCallback: func(_ string, _ net.Addr, presented ssh.PublicKey) error {
			fingerprint.Store(ssh.FingerprintSHA256(presented))
			keySeen.Store(true)
			return nil
		},
		// A wrong password must cost the account a single attempt, whichever
		// of the two password mechanisms the node offers.
		Auth: []ssh.AuthMethod{
			ssh.PasswordCallback(func() (string, error) {
				if passwordSent.Swap(true) {
					return "", errPasswordSpent
				}
				return password, nil
			}),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 0 {
					return nil, nil
				}
				// Only a single hidden prompt is a password prompt. One-time
				// codes and other challenges are left to SSH clients and bastions.
				if len(questions) != 1 || echos[0] || passwordSent.Swap(true) {
					return nil, errPasswordSpent
				}
				return []string{password}, nil
			}),
		},
	}

	conn, err := dial(ctx)
	if err != nil {
		return nil, &Error{Unreachable, err}
	}
	// A forwarded stream has no deadlines. The context bounds it instead,
	// until the shell runs: a node that accepts the login and then stalls
	// must not hold the request, nor one of the operator's sessions.
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	transport, channels, requests, err := ssh.NewClientConn(conn, "node", config)
	if err != nil {
		stop()
		_ = conn.Close()
		var timeout net.Error
		reason := Method
		switch {
		case !keySeen.Load() || ctx.Err() != nil || (errors.As(err, &timeout) && timeout.Timeout()):
			reason = Unreachable
		case passwordSent.Load():
			reason = Auth
		}
		return nil, &Error{reason, err}
	}
	_ = conn.SetDeadline(time.Time{})

	// ssh.NewClient rejects every channel the node tries to open towards us.
	client := ssh.NewClient(transport, channels, requests)
	shell, err := client.NewSession()
	if err != nil {
		stop()
		_ = client.Close()
		return nil, &Error{Shell, err}
	}
	reader, writer := io.Pipe()
	shell.Stdout, shell.Stderr = writer, writer
	stdin, err := shell.StdinPipe()
	cols, rows = clampSize(cols, rows)
	if err == nil {
		err = shell.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400})
	}
	if err == nil {
		err = shell.Shell()
	}
	// From here on the session outlives the context that set it up.
	if !stop() && err == nil {
		err = context.Cause(ctx)
	}
	if err != nil {
		_ = client.Close()
		return nil, &Error{Shell, err}
	}

	s := &Session{client: client, shell: shell, stdin: stdin, output: reader, exited: make(chan struct{}), done: make(chan struct{})}
	s.fingerprint, _ = fingerprint.Load().(string)
	go func() {
		// Wait returns after the remaining terminal output has been delivered.
		err := shell.Wait()
		var status *ssh.ExitError
		switch {
		case err == nil:
		case errors.As(err, &status):
			s.exitCode = status.ExitStatus()
		default:
			s.exitCode = -1
		}
		close(s.exited)
		_ = writer.Close()
	}()
	go s.keepalive()
	return s, nil
}

// The node may stop answering without closing TCP, e.g. behind a dropped NAT
// mapping. Close such a session instead of holding it until TCP gives up.
func (s *Session) keepalive() {
	ticker := time.NewTicker(keepaliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
		reply := make(chan error, 1)
		go func() {
			_, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil)
			reply <- err
		}()
		select {
		case err := <-reply:
			if err == nil {
				continue
			}
		case <-time.After(keepaliveTimeout):
		case <-s.done:
			return
		}
		_ = s.Close()
		return
	}
}

// Read returns terminal output. It reports io.EOF once the shell has ended.
func (s *Session) Read(p []byte) (int, error) { return s.output.Read(p) }

// Write sends keyboard input to the shell.
func (s *Session) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *Session) Resize(cols, rows int) error {
	cols, rows = clampSize(cols, rows)
	return s.shell.WindowChange(rows, cols)
}

// Exited is closed when the remote shell has ended or the connection is lost.
func (s *Session) Exited() <-chan struct{} { return s.exited }

// ExitCode is valid after Exited. It is -1 when the node sent no exit status.
func (s *Session) ExitCode() int {
	<-s.exited
	return s.exitCode
}

// HostKeyFingerprint identifies the registered key the node proved.
func (s *Session) HostKeyFingerprint() string { return s.fingerprint }

// Close ends the shell and its connection. Pending reads and writes return.
func (s *Session) Close() error {
	s.close.Do(func() {
		close(s.done)
		_ = s.output.Close()
		_ = s.shell.Close()
		_ = s.client.Close()
	})
	return nil
}
