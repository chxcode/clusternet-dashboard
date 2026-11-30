package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	demoUser      = "operator"
	demoPassword  = "demo-only"
	ioTimeout     = 5 * time.Second
	maxCommandLen = 256
)

var (
	errUnknownNode  = errors.New("请选择模拟节点")
	errDemoLogin    = errors.New("演示用户名或密码错误")
	errDemoClosed   = errors.New("模拟 SSH 会话已断开")
	errDemoCommand  = errors.New("该命令不在模拟范围内")
	errInvalidInput = errors.New("请输入一行有效的模拟命令")
)

// Each simulated node keeps the same host key for the lifetime of this process.
var demoHostKeys = sync.OnceValues(func() (map[string]ssh.Signer, error) {
	keys := make(map[string]ssh.Signer, 2)
	for _, node := range []string{"lab-node-a", "lab-node-b"} {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		keys[node], err = ssh.NewSignerFromKey(private)
		if err != nil {
			return nil, err
		}
	}
	return keys, nil
})

// The peers communicate over an unnamed pair after the private listener is
// removed. No caller-supplied network address or external host is involved.
func privateDemoPair() (net.Conn, net.Conn, error) {
	dir, err := os.MkdirTemp("", "ssh-demo-")
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(dir)
	addr := &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		return nil, nil, err
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
		return nil, nil, err
	}
	client, err := net.DialTimeout("unix", addr.Name, ioTimeout)
	if err != nil {
		return nil, nil, err
	}
	server, err := listener.AcceptUnix()
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	return client, server, nil
}

type demoSSH struct {
	client *ssh.Client
	wire   net.Conn
	runMu  sync.Mutex
}

func openDemoSSH(nodeName, username, password string) (*demoSSH, error) {
	keys, err := demoHostKeys()
	if err != nil {
		return nil, err
	}
	signer, ok := keys[nodeName]
	if !ok {
		return nil, errUnknownNode
	}
	if len(username) > 64 || len(password) > 128 {
		return nil, errDemoLogin
	}
	wire, peer, err := privateDemoPair()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(ioTimeout)
	wire.SetDeadline(deadline)
	peer.SetDeadline(deadline)
	go serveDemoNode(peer, nodeName, signer)

	config := &ssh.ClientConfig{
		User: username, Auth: []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()),
	}
	conn, channels, requests, err := ssh.NewClientConn(wire, net.JoinHostPort(nodeName, "22"), config)
	if err != nil {
		wire.Close()
		return nil, errDemoLogin
	}
	wire.SetDeadline(time.Time{})
	return &demoSSH{client: ssh.NewClient(conn, channels, requests), wire: wire}, nil
}

func (d *demoSSH) Close() { _ = d.client.Close() }

func (d *demoSSH) Run(command string) (string, error) {
	if len(command) > maxCommandLen || strings.ContainsAny(command, "\r\n\x00") || strings.TrimSpace(command) == "" {
		return "", errInvalidInput
	}
	d.runMu.Lock()
	defer d.runMu.Unlock()
	if err := d.wire.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
		return "", errDemoClosed
	}
	defer d.wire.SetDeadline(time.Time{})
	session, err := d.client.NewSession()
	if err != nil {
		return "", errDemoClosed
	}
	defer session.Close()
	output, err := session.CombinedOutput(command)
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 127 {
			return string(output), errDemoCommand
		}
		return "", errDemoClosed
	}
	return string(output), nil
}

func serveDemoNode(peer net.Conn, nodeName string, signer ssh.Signer) {
	defer peer.Close()
	config := &ssh.ServerConfig{
		MaxAuthTries: 1,
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() != demoUser || subtle.ConstantTimeCompare(password, []byte(demoPassword)) != 1 {
				return nil, errDemoLogin
			}
			return nil, nil
		},
	}
	config.AddHostKey(signer)
	conn, channels, requests, err := ssh.NewServerConn(peer, config)
	if err != nil {
		return
	}
	defer conn.Close()
	peer.SetDeadline(time.Time{})
	go ssh.DiscardRequests(requests)
	for candidate := range channels {
		if candidate.ChannelType() != "session" {
			candidate.Reject(ssh.UnknownChannelType, "demo sessions only")
			continue
		}
		channel, requests, err := candidate.Accept()
		if err == nil {
			serveDemoCommand(channel, requests, nodeName)
		}
	}
}

func serveDemoCommand(channel ssh.Channel, requests <-chan *ssh.Request, nodeName string) {
	defer channel.Close()
	for req := range requests {
		var args struct{ Command string }
		if req.Type != "exec" || len(req.Payload) > maxCommandLen+4 || ssh.Unmarshal(req.Payload, &args) != nil {
			req.Reply(false, nil)
			continue
		}
		req.Reply(true, nil)
		output, status := demoOutput(nodeName, strings.TrimSpace(args.Command))
		channel.Write([]byte(output))
		channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
		return
	}
}

func demoOutput(nodeName, command string) (string, uint32) {
	switch command {
	case "help":
		return "help  whoami  hostname  pwd  uptime\n", 0
	case "whoami":
		return demoUser + "\n", 0
	case "hostname":
		return nodeName + "\n", 0
	case "pwd":
		return "/home/operator\n", 0
	case "uptime":
		return "up 2 days, 04:18 (simulated)\n", 0
	default:
		return "不支持此模拟命令。输入 help 查看可用命令。\n", 127
	}
}
