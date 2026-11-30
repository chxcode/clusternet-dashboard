package kube

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
)

const fixtureClusterID = "01234567-89ab-cdef-0123-456789abcdef"
const fixtureCredentials = `{"clusters":{"01234567-89ab-cdef-0123-456789abcdef":{"token":"fixture-child-token","readers":{"support":["workloads","demo","demo"]}}}}`

func remoteCredentialsFile(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remote.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixtureRemoteTransport(t *testing.T, handler http.HandlerFunc) *RemoteTransport {
	t.Helper()
	parent := httptest.NewTLSServer(handler)
	t.Cleanup(parent.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: parent.Certificate().Raw})
	rt, err := NewRemoteTransport(&rest.Config{
		Host:            parent.URL + "/tenant",
		BearerToken:     "fixture-parent-token",
		TLSClientConfig: rest.TLSClientConfig{CAData: ca},
	}, remoteCredentialsFile(t, fixtureCredentials))
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// Both supported Hub versions use this direct-proxy path, the registered cluster
// UUID, and the same impersonation extra for the dedicated child credential.
func TestRemoteTransportDirectProxy(t *testing.T) {
	const path = "/tenant/apis/proxies.clusternet.io/v1alpha1/sockets/" + fixtureClusterID + "/proxy/direct/api/v1/namespaces/demo/"
	step := 0
	rt := fixtureRemoteTransport(t, func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-parent-token" ||
			r.Header.Get("Impersonate-User") != "clusternet" || r.Header.Get("Impersonate-Extra-Clusternet-Token") != "fixture-child-token" {
			t.Error("missing TLS, method or identity separation")
		}
		switch step {
		case 0:
			if r.URL.Path != path+"pods" || r.URL.Query().Get("labelSelector") != "app.kubernetes.io/instance=api" || r.URL.Query().Get("limit") != "100" {
				t.Errorf("pod request path/query mismatch: %v", r.URL)
			}
		case 1:
			if r.URL.Path != path+"events" || r.URL.Query().Get("fieldSelector") != "involvedObject.uid=pod-1" {
				t.Errorf("event request path/query mismatch: %v", r.URL)
			}
		case 2:
			if !strings.Contains(r.Header.Get("Accept"), "application/json") {
				t.Error("log request excludes Kubernetes serializers")
			}
			if r.URL.Path != path+"pods/api-0/log" || r.URL.Query().Get("container") != "app" ||
				r.URL.Query().Get("tailLines") != "50" || r.URL.Query().Get("previous") != "true" ||
				r.URL.Query().Get("limitBytes") != "65536" || r.URL.Query().Has("follow") {
				t.Errorf("log request path/query mismatch: %v", r.URL)
			}
		}
		step++
		_, _ = w.Write([]byte("sample"))
	})
	if got := rt.Namespaces(fixtureClusterID, "support"); !slices.Equal(got, []string{"demo", "workloads"}) {
		t.Fatal("invalid namespace ACL")
	}
	if got := rt.Namespaces(fixtureClusterID, "someone-else"); len(got) != 0 {
		t.Fatal("disclosed unauthorized namespaces")
	}
	queries := []RemoteQuery{
		{Resource: "pods", LabelSelector: "app.kubernetes.io/instance=api"},
		{Resource: "events", FieldSelector: "involvedObject.uid=pod-1"},
		{Resource: "pods", Name: "api-0", Log: true, Container: "app", Previous: true, TailLines: 50},
	}
	for _, q := range queries {
		data, err := rt.Read(context.Background(), fixtureClusterID, "demo", q)
		if err != nil || string(data) != "sample" {
			t.Fatalf("unexpected query result: %v", err)
		}
	}
}

func TestRemoteTransportScopeAndResults(t *testing.T) {
	var contact atomic.Int32
	rt := fixtureRemoteTransport(t, func(w http.ResponseWriter, r *http.Request) {
		contact.Add(1)
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, r.Header.Get("Impersonate-Extra-Clusternet-Token"))
	})
	invalid := []struct {
		id, ns string
		q      RemoteQuery
	}{
		{"other", "demo", RemoteQuery{Resource: "pods"}},
		{fixtureClusterID, "kube-system", RemoteQuery{Resource: "pods"}},
		{fixtureClusterID, "demo/../../", RemoteQuery{Resource: "events"}},
		{fixtureClusterID, "demo", RemoteQuery{Resource: "pods/log"}},
		{fixtureClusterID, "demo", RemoteQuery{Resource: "secrets"}},
		{fixtureClusterID, "demo", RemoteQuery{Resource: "pods", Name: "a/exec"}},
		{fixtureClusterID, "demo", RemoteQuery{Resource: "pods", Log: true}},
		{fixtureClusterID, "demo", RemoteQuery{Resource: "pods", Name: "api", Log: true, TailLines: 501}},
	}
	for _, tc := range invalid {
		if _, err := rt.Read(context.Background(), tc.id, tc.ns, tc.q); !apierrors.IsBadRequest(err) && !apierrors.IsForbidden(err) {
			t.Errorf("invalid scope or resource accepted: %v", tc)
		}
	}
	if contact.Load() != 0 {
		t.Fatal("invalid requests reached upstream")
	}
	_, err := rt.Read(context.Background(), fixtureClusterID, "demo", RemoteQuery{Resource: "events"})
	if !apierrors.IsForbidden(err) || strings.Contains(err.Error(), "fixture-child") {
		t.Fatal("unsanitized or misclassified parental RBAC error")
	}
}

func TestRemoteTransportRefusesRedirectsAndDisconnected(t *testing.T) {
	var redirects atomic.Int32
	second := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
	}))
	defer second.Close()
	rt := fixtureRemoteTransport(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pods") {
			http.Redirect(w, r, second.URL, http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"message":"cannot proxy through cluster fixture, whose agent is disconnected"}`)
	})
	for _, resource := range []string{"pods", "events"} {
		_, err := rt.Read(context.Background(), fixtureClusterID, "demo", RemoteQuery{Resource: resource})
		if !apierrors.IsServiceUnavailable(err) {
			t.Errorf("did not identify unavailable %s channel: %v", resource, err)
		}
	}
	if redirects.Load() != 0 {
		t.Fatal("forwarded child credential to a redirect target")
	}
}

func TestRemoteTransportConfigurationAndResponseLimit(t *testing.T) {
	if rt, err := NewRemoteTransport(nil, ""); rt != nil || err != nil {
		t.Fatal("default configuration must disable remote transport")
	}
	for _, data := range []string{"{}", fixtureCredentials + "{}", strings.Replace(fixtureCredentials, "workloads", "*", 1), strings.Replace(fixtureCredentials, fixtureClusterID, "bad/id", 1)} {
		if _, err := NewRemoteTransport(&rest.Config{Host: "https://parent.invalid"}, remoteCredentialsFile(t, data)); err == nil {
			t.Fatal("invalid configuration was accepted")
		}
	}
	file := remoteCredentialsFile(t, fixtureCredentials)
	for _, cfg := range []*rest.Config{nil, {Host: "http://parent.invalid"}, {Host: "https://parent.invalid", TLSClientConfig: rest.TLSClientConfig{Insecure: true}}} {
		if _, err := NewRemoteTransport(cfg, file); err == nil {
			t.Fatal("insecure parent connection was accepted")
		}
	}
	rt := fixtureRemoteTransport(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, strings.Repeat("x", remoteLogLimit+100))
	})
	data, err := rt.Read(context.Background(), fixtureClusterID, "demo", RemoteQuery{Resource: "pods", Name: "app", Log: true, TailLines: 10})
	if err != nil || len(data) != remoteLogLimit {
		t.Fatalf("log limit not enforced: %v, %d bytes", err, len(data))
	}
}
