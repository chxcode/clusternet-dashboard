// Package sshtest is an in-process SSH node for unit tests. It speaks the real
// protocol on a loopback listener and answers a few shell lines. It is only
// linked into test binaries.
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

type Node struct {
	Hostname string
	User     string
	Password string
	// PromptOnly disables the "password" method. The node then asks for the
	// password with a keyboard-interactive prompt, as PAM-only servers do.
	PromptOnly bool
	// NoPassword leaves public key as the only offered method.
	NoPassword bool
	// StallShell accepts the login and then never answers the shell request.
	StallShell bool

	Addr     string
	HostKey  ssh.PublicKey
	Attempts atomic.Int32 // password submissions seen by the node

	listener net.Listener
	mu       sync.Mutex
	conns    map[net.Conn]bool
}

func NewSigner(t testing.TB) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// Start serves until the test ends. Set the exported options before calling.
func (n *Node) Start(t testing.TB) *Node {
	t.Helper()
	signer := NewSigner(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n.listener, n.Addr, n.HostKey, n.conns = listener, listener.Addr().String(), signer.PublicKey(), map[net.Conn]bool{}
	check := func(user string, password []byte) error {
		n.Attempts.Add(1)
		if user != n.User || subtle.ConstantTimeCompare(password, []byte(n.Password)) != 1 {
			return errors.New("permission denied")
		}
		return nil
	}
	config := &ssh.ServerConfig{}
	switch {
	case n.NoPassword:
		config.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, errors.New("unknown key")
		}
	case n.PromptOnly:
		config.KeyboardInteractiveCallback = func(meta ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			// PAM asks again after a wrong password. A client must not answer twice.
			for range 3 {
				answers, err := ask("", "", []string{"Password: "}, []bool{false})
				if err != nil || len(answers) != 1 {
					return nil, errors.New("no answer")
				}
				if check(meta.User(), []byte(answers[0])) == nil {
					return nil, nil
				}
			}
			return nil, errors.New("permission denied")
		}
	default:
		config.PasswordCallback = func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			return nil, check(meta.User(), password)
		}
	}
	config.AddHostKey(signer)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go n.serve(conn, config)
		}
	}()
	t.Cleanup(n.Stop)
	return n
}

// Stop closes the listener and drops every connection, like a node going away.
func (n *Node) Stop() {
	_ = n.listener.Close()
	n.mu.Lock()
	defer n.mu.Unlock()
	for conn := range n.conns {
		_ = conn.Close()
	}
}

// Connections counts authenticated connections that are still open.
func (n *Node) Connections() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.conns)
}

func (n *Node) serve(raw net.Conn, config *ssh.ServerConfig) {
	defer raw.Close()
	conn, channels, requests, err := ssh.NewServerConn(raw, config)
	if err != nil {
		return
	}
	n.mu.Lock()
	n.conns[raw] = true
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.conns, raw)
		n.mu.Unlock()
	}()
	go func() {
		for req := range requests {
			// Answers keepalive@openssh.com the way OpenSSH does.
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}()
	for candidate := range channels {
		if candidate.ChannelType() != "session" {
			_ = candidate.Reject(ssh.UnknownChannelType, "sessions only")
			continue
		}
		channel, requests, err := candidate.Accept()
		if err == nil {
			go n.session(channel, requests, conn.User())
		}
	}
}

func (n *Node) session(channel ssh.Channel, requests <-chan *ssh.Request, user string) {
	defer channel.Close()
	var cols, rows atomic.Uint32
	started := make(chan struct{})
	go func() {
		pty := false
		for req := range requests {
			ok := false
			switch req.Type {
			case "pty-req":
				var msg struct {
					Term                         string
					Columns, Rows, Width, Height uint32
					Modes                        string
				}
				if ssh.Unmarshal(req.Payload, &msg) == nil && msg.Term != "" {
					cols.Store(msg.Columns)
					rows.Store(msg.Rows)
					pty, ok = true, true
				}
			case "window-change":
				var msg struct{ Columns, Rows, Width, Height uint32 }
				if ssh.Unmarshal(req.Payload, &msg) == nil {
					cols.Store(msg.Columns)
					rows.Store(msg.Rows)
					ok = true
				}
			case "shell":
				if n.StallShell {
					continue
				}
				// Like a login shell on a real node, require a terminal first.
				if ok = pty; ok {
					close(started)
					pty = false
				}
			}
			if req.WantReply {
				_ = req.Reply(ok, nil)
			}
		}
	}()
	<-started

	prompt := user + "@" + n.Hostname + ":~$ "
	fmt.Fprint(channel, "Welcome to "+n.Hostname+"\r\n"+prompt)
	var line []byte
	buf := make([]byte, 256)
	for {
		count, err := channel.Read(buf)
		if err != nil {
			return
		}
		for _, key := range buf[:count] {
			if key != '\r' && key != '\n' {
				line = append(line, key)
				_, _ = channel.Write([]byte{key}) // terminal echo
				continue
			}
			command := strings.TrimSpace(string(line))
			line = line[:0]
			fmt.Fprint(channel, "\r\n")
			switch fields := strings.Fields(command); {
			case command == "hostname":
				fmt.Fprint(channel, n.Hostname+"\r\n")
			case command == "whoami":
				fmt.Fprint(channel, user+"\r\n")
			case command == "stty size":
				fmt.Fprintf(channel, "%d %d\r\n", rows.Load(), cols.Load())
			case len(fields) > 0 && (fields[0] == "exit" || fields[0] == "logout"):
				status := 0
				if len(fields) > 1 {
					status, _ = strconv.Atoi(fields[1])
				}
				fmt.Fprint(channel, "logout\r\n")
				_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
				return
			case command != "":
				fmt.Fprint(channel, "sh: command not found: "+command+"\r\n")
			}
			fmt.Fprint(channel, prompt)
		}
	}
}
