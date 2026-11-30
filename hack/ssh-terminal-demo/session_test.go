package main

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestFixtureSSHAuthenticatesAndReturnsNodeScopedResults(t *testing.T) {
	for _, node := range []string{"lab-node-a", "lab-node-b"} {
		s, err := openDemoSSH(node, demoUser, demoPassword)
		if err != nil {
			t.Fatalf("open %s: %v", node, err)
		}
		for command, want := range map[string]string{
			"hostname": node, "whoami": demoUser, "pwd": "/home/operator",
			"uptime": "up 2 days, 04:18 (simulated)", "help": "help  whoami  hostname  pwd  uptime",
		} {
			got, err := s.Run(command)
			if err != nil || strings.TrimSpace(got) != want {
				t.Fatalf("%s %s: %q %v", node, command, got, err)
			}
		}
		s.Close()
		if _, err := s.Run("hostname"); !errors.Is(err, errDemoClosed) {
			t.Fatal("closed session still available", err)
		}
	}
}

func TestFixtureSSHRejectsCredentialsAndUnknownDestinations(t *testing.T) {
	for _, tc := range []struct {
		node, user, password string
		want                 error
	}{
		{"lab-node-a", demoUser, "wrong", errDemoLogin},
		{"lab-node-b", "nobody", demoPassword, errDemoLogin},
		{"external.example.invalid", demoUser, demoPassword, errUnknownNode},
	} {
		client, err := openDemoSSH(tc.node, tc.user, tc.password)
		if client != nil || !errors.Is(err, tc.want) {
			t.Fatalf("invalid login accepted or wrong error: %v", err)
		}
	}
}

func TestFixtureSSHRejectsUnsupportedInputWithoutEndingSession(t *testing.T) {
	s, err := openDemoSSH("lab-node-a", demoUser, demoPassword)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, command := range []string{"echo anything", "hostname && whoami"} {
		if _, err := s.Run(command); !errors.Is(err, errDemoCommand) {
			t.Fatalf("unsupported command returned %v", err)
		}
	}
	for _, command := range []string{"", "a\nb", strings.Repeat("x", maxCommandLen+1)} {
		if _, err := s.Run(command); !errors.Is(err, errInvalidInput) {
			t.Fatalf("invalid input returned %v", err)
		}
	}
	if _, err := s.Run("hostname"); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureSSHCloseDuringRuns(t *testing.T) {
	s, err := openDemoSSH("lab-node-a", demoUser, demoPassword)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := 0; i < 6; i++ {
		group.Go(func() {
			result, err := s.Run("whoami")
			if err != nil && !errors.Is(err, errDemoClosed) {
				t.Errorf("unexpected run error: %v", err)
			}
			if err == nil && result != "operator\n" {
				t.Errorf("wrong fixture identity: %q", result)
			}
		})
	}
	s.Close()
	group.Wait()
}

func TestFixtureSSHRejectsSwappedHostKey(t *testing.T) {
	keys, err := demoHostKeys()
	if err != nil {
		t.Fatal(err)
	}
	wire, peer, err := privateDemoPair()
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	wire.SetDeadline(time.Now().Add(ioTimeout))
	peer.SetDeadline(time.Now().Add(ioTimeout))
	go serveDemoNode(peer, "lab-node-a", keys["lab-node-a"])
	config := &ssh.ClientConfig{
		User: demoUser, Auth: []ssh.AuthMethod{ssh.Password(demoPassword)},
		HostKeyCallback: ssh.FixedHostKey(keys["lab-node-b"].PublicKey()),
	}
	conn, _, _, err := ssh.NewClientConn(wire, "lab-node-b:22", config)
	if err == nil {
		conn.Close()
		t.Fatal("SSH accepted another node's host key")
	}
}
