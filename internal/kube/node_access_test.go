package kube_test

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	"github.com/chxcode/clusternet-dashboard/internal/remotessh"
	"github.com/chxcode/clusternet-dashboard/internal/remotessh/sshtest"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

const nodePassword = "node-only-secret"

// edgeChild is a two-node child. edge-a runs host-network Pods next to an
// ordinary workload. edge-b has no running host-network Pod.
func edgeChild(t *testing.T) (*kubetest.Child, *sshtest.Node) {
	t.Helper()
	node := (&sshtest.Node{Hostname: "edge-a", User: "ubuntu", Password: nodePassword}).Start(t)
	terminating := kubetest.Pod("infra", "nginx-old", "edge-a", true, corev1.PodRunning)
	terminating.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	return &kubetest.Child{
		Nodes: []corev1.Node{kubetest.Node("edge-b", "10.20.0.12", false), kubetest.Node("edge-a", "10.20.0.11", true)},
		Pods: []corev1.Pod{
			kubetest.Pod("apps", "web-7d9f", "edge-a", false, corev1.PodRunning),
			kubetest.Pod("infra", "nginx-x2x", "edge-a", true, corev1.PodRunning),
			kubetest.Pod("agents", "agent-5c8", "edge-a", true, corev1.PodRunning),
			terminating,
			kubetest.Pod("apps", "web-b", "edge-b", false, corev1.PodRunning),
			kubetest.Pod("infra", "nginx-pending", "edge-b", true, corev1.PodPending),
			kubetest.Pod("kube-system", "helm-install", "edge-b", true, corev1.PodSucceeded),
		},
		SSH: map[string]string{"edge-a": node.Addr},
	}, node
}

func access(t *testing.T, child *kubetest.Child) *kube.NodeAccess {
	t.Helper()
	config, explorer := child.Start(t)
	nodes, err := kube.NewNodeAccess(config, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func TestNodesReportWhichNodesHaveAHostNetworkPod(t *testing.T) {
	child, _ := edgeChild(t)
	child.PageSize = 2
	nodes, err := access(t, child).Nodes(t.Context(), kubetest.ClusterID)
	if err != nil {
		t.Fatal(err)
	}
	want := []kube.ChildNode{
		{Name: "edge-a", Address: "10.20.0.11", Ready: true, Terminal: true},
		{Name: "edge-b", Address: "10.20.0.12", Reason: kube.NoJumpPodHint},
	}
	if !slices.Equal(nodes, want) {
		t.Fatalf("nodes %+v", nodes)
	}
	if !strings.Contains(kube.NoJumpPodHint, "hostNetwork: true") || !strings.Contains(kube.NoJumpPodHint, "clusternet-agent") {
		t.Fatal("the hint does not say which kind of Pod is needed")
	}
	// One node list and the Pod list in pages of two. Listing forwards nothing.
	if child.Lists() != 1+3 || len(child.Forwards()) != 0 {
		t.Fatalf("%d list requests, forwards %v", child.Lists(), child.Forwards())
	}
}

func TestDialNodeForwardsToTheSSHPortThroughAHostNetworkPod(t *testing.T) {
	child, node := edgeChild(t)
	nodes := access(t, child)
	used := map[string]bool{}
	for range 24 {
		conn, jump, err := nodes.DialNode(t.Context(), kubetest.ClusterID, "edge-a")
		if err != nil {
			t.Fatal(err)
		}
		used[jump.String()] = true
		conn.Close()
	}
	// Any running host-network Pod of the node, and nothing else.
	if len(used) != 2 || !used["infra/nginx-x2x"] || !used["agents/agent-5c8"] {
		t.Fatalf("jump pods used: %v", used)
	}
	for _, forward := range child.Forwards() {
		if forward != "infra/nginx-x2x:22" && forward != "agents/agent-5c8:22" {
			t.Fatalf("unexpected forward %s", forward)
		}
	}

	// A real SSH login runs end to end over the forwarded stream.
	dial := func(ctx context.Context) (net.Conn, error) {
		conn, _, err := nodes.DialNode(ctx, kubetest.ClusterID, "edge-a")
		return conn, err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := remotessh.Open(ctx, dial, "ubuntu", nodePassword, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Write([]byte("hostname\rexit\r")); err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(session)
	if !strings.Contains(string(out), "\r\nedge-a\r\n") || session.ExitCode() != 0 {
		t.Fatalf("shell over the forward printed %q, exit %d", out, session.ExitCode())
	}
	session.Close()
	for deadline := time.Now().Add(5 * time.Second); node.Connections() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("closing the session left the forwarded connection open")
		}
	}
	if _, err := remotessh.Open(ctx, dial, "ubuntu", "wrong", 80, 24); !isReason(err, remotessh.Auth) {
		t.Fatalf("wrong password over the forward: %v", err)
	}
}

func isReason(err error, reason remotessh.Reason) bool {
	var failure *remotessh.Error
	return errors.As(err, &failure) && failure.Reason == reason
}

func TestDialNodeRefusesNodesItCannotReach(t *testing.T) {
	child, _ := edgeChild(t)
	nodes := access(t, child)
	for _, node := range []string{"edge-b", "edge-z"} {
		conn, _, err := nodes.DialNode(t.Context(), kubetest.ClusterID, node)
		if conn != nil || !apierrors.IsServiceUnavailable(err) || !strings.Contains(err.Error(), "hostNetwork: true") {
			t.Fatalf("%s: %v", node, err)
		}
	}
	for _, node := range []string{"", "edge-a,spec.nodeName=edge-b", "../edge-a", "Edge A"} {
		if _, _, err := nodes.DialNode(t.Context(), kubetest.ClusterID, node); !apierrors.IsBadRequest(err) {
			t.Fatalf("node %q: %v", node, err)
		}
	}
	if _, _, err := nodes.DialNode(t.Context(), "deadbeef-0000-0000-0000-000000000000", "edge-a"); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("unregistered cluster: %v", err)
	}
	if _, _, err := nodes.DialNode(t.Context(), "not-a-cluster", "edge-a"); !apierrors.IsBadRequest(err) {
		t.Fatalf("invalid cluster: %v", err)
	}
	if len(child.Forwards()) != 0 {
		t.Fatalf("forwards without a host-network Pod: %v", child.Forwards())
	}

	// Nothing listens on the SSH port of the node.
	child.SSH = nil
	dial := func(ctx context.Context) (net.Conn, error) {
		conn, _, err := nodes.DialNode(ctx, kubetest.ClusterID, "edge-a")
		return conn, err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := remotessh.Open(ctx, dial, "ubuntu", nodePassword, 80, 24)
	var forward *kube.ForwardError
	if !isReason(err, remotessh.Unreachable) || !errors.As(err, &forward) || !strings.Contains(forward.Detail, "connection refused") {
		t.Fatalf("closed SSH port: %v", err)
	}
}

func TestNodeAccessNeedsAnOnlineChildAndItsDeployerCredential(t *testing.T) {
	for name, edit := range map[string]func(*kubetest.Child){
		"offline child":      func(c *kubetest.Child) { c.Offline = true },
		"no deployer secret": func(c *kubetest.Child) { c.NoDeployer = true },
	} {
		t.Run(name, func(t *testing.T) {
			child, _ := edgeChild(t)
			edit(child)
			nodes := access(t, child)
			if _, err := nodes.Nodes(t.Context(), kubetest.ClusterID); !apierrors.IsServiceUnavailable(err) {
				t.Fatalf("nodes: %v", err)
			}
			if _, _, err := nodes.DialNode(t.Context(), kubetest.ClusterID, "edge-a"); !apierrors.IsServiceUnavailable(err) {
				t.Fatalf("dial: %v", err)
			}
			if child.Lists() != 0 {
				t.Fatal("the child was queried")
			}
		})
	}

	child, _ := edgeChild(t)
	config, explorer := child.Start(t)
	for name, broken := range map[string]*rest.Config{
		"no parent": nil, "plain HTTP": {Host: "http://parent.invalid"},
		"unverified TLS": {Host: config.Host, TLSClientConfig: rest.TLSClientConfig{Insecure: true}},
	} {
		if _, err := kube.NewNodeAccess(broken, explorer, 22); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := kube.NewNodeAccess(config, nil, 22); err == nil {
		t.Error("accepted without a parent client")
	}
	if _, err := kube.NewNodeAccess(config, explorer, 0); err == nil {
		t.Error("accepted port 0")
	}
}

// The parent API quotes an impersonation extra, which is the deployer token,
// in its RBAC errors. That text must not surface in an error or a log line.
func TestUpstreamErrorsDoNotCarryTheDeployerToken(t *testing.T) {
	child, _ := edgeChild(t)
	child.RefuseForward = true
	nodes := access(t, child)
	_, _, err := nodes.DialNode(t.Context(), kubetest.ClusterID, "edge-a")
	var forward *kube.ForwardError
	if !errors.As(err, &forward) || !strings.Contains(forward.Detail, "<token>") || strings.Contains(err.Error(), kubetest.DeployerToken) {
		t.Fatalf("refused forward: %v", err)
	}

	config, explorer := child.Start(t)
	config.BearerToken = "another-parent-identity"
	denied, err := kube.NewNodeAccess(config, explorer, 22)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := denied.Nodes(t.Context(), kubetest.ClusterID); !apierrors.IsForbidden(err) || strings.Contains(err.Error(), kubetest.DeployerToken) {
		t.Fatalf("refused list: %v", err)
	}
}

func TestNodeAccessUsesTheConfiguredSSHPort(t *testing.T) {
	child, _ := edgeChild(t)
	config, explorer := child.Start(t)
	nodes, err := kube.NewNodeAccess(config, explorer, 2222)
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := nodes.DialNode(t.Context(), kubetest.ClusterID, "edge-a")
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if forwards := child.Forwards(); len(forwards) != 1 || !strings.HasSuffix(forwards[0], ":2222") {
		t.Fatalf("forwards %v", forwards)
	}
}
