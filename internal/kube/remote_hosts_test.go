package kube

import (
	"encoding/json"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
)

const testHostMapping = `{"clusters":{"` + fixtureClusterID + `":{
	"hosts":[
		{"name":"工作节点一","sshHost":"2001:db8::10","sshPort":2222,"sshUser":"ops","webUrl":"https://access.invalid:8443/assets/worker-1","readers":["ops"]},
		{"name":"worker-2","sshHost":"worker-2.cluster.invalid","readers":["oncall","ops"]}
	]
}}}`

func TestHostDirectoryScopesAndPublicFields(t *testing.T) {
	rt, err := NewRemoteTransport(nil, remoteCredentialsFile(t, testHostMapping))
	if err != nil {
		t.Fatal(err)
	}
	if !rt.HasHostConnections() || rt.HasRemoteDiagnostics() || len(rt.Namespaces(fixtureClusterID, "ops")) > 0 {
		t.Fatal("host-only directory incorrectly enabled child API access")
	}
	results, err := rt.HostConnections(fixtureClusterID, "ops")
	if err != nil || len(results) != 2 || results[0].SSHHost != "2001:db8::10" || *results[0].SSHPort != 2222 {
		t.Fatalf("unexpected operator directory: %+v, %v", results, err)
	}
	results, err = rt.HostConnections(fixtureClusterID, "oncall")
	if err != nil || len(results) != 1 || results[0].Name != "worker-2" {
		t.Fatalf("unexpected oncall directory: %+v, %v", results, err)
	}
	wire, err := json.Marshal(results)
	if err != nil || strings.Contains(string(wire), "readers") || strings.Contains(string(wire), "token") {
		t.Fatalf("unexpected public data: %s", wire)
	}
	if _, err := rt.HostConnections("deadbeef-0000-0000-0000-000000000000", "ops"); !apierrors.IsForbidden(err) {
		t.Fatalf("wrong cluster response: %v", err)
	}
	if _, err := rt.HostConnections(fixtureClusterID, "OPS"); !apierrors.IsForbidden(err) {
		t.Fatalf("wrong user response: %v", err)
	}
	if _, err := rt.HostConnections("../other", "ops"); !apierrors.IsBadRequest(err) {
		t.Fatalf("wrong target response: %v", err)
	}
	if _, err := rt.Read(t.Context(), fixtureClusterID, "default", RemoteQuery{Resource: "pods"}); !apierrors.IsForbidden(err) {
		t.Fatalf("host reader gained Kubernetes access: %v", err)
	}
}

func TestHostDirectoryUsesIndependentReaders(t *testing.T) {
	both := strings.Replace(testHostMapping, `"hosts":`, `"token":"demo-only","readers":{"support":["shop"]},"hosts":`, 1)
	rt, err := NewRemoteTransport(&rest.Config{Host: "https://kube.invalid"}, remoteCredentialsFile(t, both))
	if err != nil {
		t.Fatal(err)
	}
	if !rt.HasRemoteDiagnostics() || !rt.HasHostConnections() || len(rt.Namespaces(fixtureClusterID, "ops")) != 0 || len(rt.Namespaces(fixtureClusterID, "support")) != 1 {
		t.Fatal("unexpected reader permissions in mixed mode")
	}
	if _, err := rt.HostConnections(fixtureClusterID, "support"); !apierrors.IsForbidden(err) {
		t.Fatal("Kubernetes reader can see SSH destination")
	}
}

func TestHostDirectoryRejectsUnsafeMapping(t *testing.T) {
	for _, pair := range [][2]string{
		{`"工作节点一"`, `""`},
		{`"worker-2"`, `"工作节点一"`},
		{`"2001:db8::10"`, `"-oProxyCommand=bad"`},
		{`"2001:db8::10"`, `"ssh://host.invalid"`},
		{`"2001:db8::10"`, `"fe80::1%en0"`},
		{`"2001:db8::10"`, `"user@host.invalid"`},
		{`"2001:db8::10"`, `"[::1]"`},
		{`2222`, `-1`}, {`2222`, `0`}, {`2222`, `65536`},
		{`"sshUser":"ops"`, `"sshUser":"bad;name"`},
		{`"sshUser":"ops"`, `"sshUser":"-oTest"`},
		{`"readers":["ops"]`, `"readers":["*"]`},
		{`"readers":["ops"]`, `"readers":[]`},
		{`"readers":["ops"]`, `"readers":[" ops"]`},
		{`"sshHost":"worker-2.cluster.invalid",`, `"sshPort":2222,`},
		{`"sshHost":"worker-2.cluster.invalid",`, `"unexpected":true,`},
	} {
		v := strings.Replace(testHostMapping, pair[0], pair[1], 1)
		if _, err := NewRemoteTransport(nil, remoteCredentialsFile(t, v)); err == nil {
			t.Errorf("invalid mapping accepted: %s", pair[1])
		}
	}
	for _, destination := range []string{"http://gateway.invalid/asset", "https://user:password@access.invalid/path", "https://e.invalid/?token=example", "https://e.invalid/#secret", "https://e.invalid\\@another.invalid/path", "https://e.invalid/path%5Cother", "https://e.invalid/%0A", "https://e.invalid:0", "https://e.invalid:65536", "https://[host.invalid]/", "/relative"} {
		if validRemotePortal(destination) {
			t.Errorf("invalid URL accepted: %s", destination)
		}
	}
	for _, destination := range []string{"https://access.invalid/assets/worker", "https://access.invalid:9443/assets/a", "https://[2001:db8::1]/assets/a", "https://127.0.0.1:9443/assets/test"} {
		if !validRemotePortal(destination) {
			t.Errorf("valid destination rejected: %s", destination)
		}
	}
}
