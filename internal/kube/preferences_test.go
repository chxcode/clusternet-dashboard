package kube

import (
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func TestPreferenceScopesIsolateAccountsAndWorkspaces(t *testing.T) {
	ctx := t.Context()
	store := PreferenceStore{Namespace: "ops", Name: "console-preferences"}
	c := clientfake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Namespace: store.Namespace, Name: store.Name, UID: "map", ResourceVersion: "17",
	}})
	e := NewExplorer(c, nil, nil)
	parent := ParentConnection{Name: "alpha"}
	primary := store.Scope(parent, "/desk", "alice")
	version, _, err := e.Preferences(ctx, store, primary, PreferenceRequest{})
	if err != nil {
		t.Fatal(err)
	}
	saved, _, err := e.Preferences(ctx, store, primary, PreferenceRequest{Version: version, Replacement: "first"})
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{store.Scope(parent, "/desk", "bob"), store.Scope(parent, "/other", "alice"), store.Scope(ParentConnection{Name: "beta"}, "/desk", "alice")} {
		v, got, err := e.Preferences(ctx, store, scope, PreferenceRequest{})
		if err != nil || got != "" || v == version || v == saved {
			t.Fatalf("identity not isolated: %q, %v", got, err)
		}
		if _, _, err = e.Preferences(ctx, store, scope, PreferenceRequest{Version: saved, Replacement: "invalid"}); !apierrors.IsConflict(err) {
			t.Fatal("accepted stale foreign version", err)
		}
		if _, _, err = e.Preferences(ctx, store, scope, PreferenceRequest{Version: v, Replacement: "second"}); err != nil {
			t.Fatal(err)
		}
	}
	_, got, err := e.Preferences(ctx, store, primary, PreferenceRequest{})
	if err != nil || got != "first" {
		t.Fatal("new account overwrote previous entry", got, err)
	}
}

func TestPreferenceStorageBoundaries(t *testing.T) {
	store := PreferenceStore{Namespace: "ops", Name: "console-preferences"}
	ctx := t.Context()
	for _, tc := range []struct {
		name   string
		data   map[string]string
		binary map[string][]byte
		want   func(error) bool
	}{
		{"cache full", map[string]string{"old": strings.Repeat("x", 1<<20)}, nil, apierrors.IsRequestEntityTooLargeError},
		{"binary data full", nil, map[string][]byte{"old": make([]byte, 1<<20)}, apierrors.IsRequestEntityTooLargeError},
		{"concurrent change", nil, nil, apierrors.IsConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := clientfake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Namespace: store.Namespace, Name: store.Name, UID: "map", ResourceVersion: "17",
			}, Data: tc.data, BinaryData: tc.binary})
			patches := 0
			c.PrependReactor("patch", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
				patches++
				return true, nil, apierrors.NewConflict(corev1.Resource("configmaps"), store.Name, errors.New("concurrent edit"))
			})
			e := NewExplorer(c, nil, nil)
			v, _, err := e.Preferences(ctx, store, "alice", PreferenceRequest{})
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = e.Preferences(ctx, store, "alice", PreferenceRequest{Version: v, Replacement: "new"})
			if !tc.want(err) || patches > 1 {
				t.Fatal(err, patches)
			}
		})
	}
	c := clientfake.NewSimpleClientset()
	_, _, err := NewExplorer(c, nil, nil).Preferences(ctx, store, "alice", PreferenceRequest{Version: "before", Replacement: "new"})
	if !apierrors.IsNotFound(err) || len(c.Actions()) != 1 || !c.Actions()[0].Matches("get", "configmaps") {
		t.Fatal("missing store must not be created", err, c.Actions())
	}
}
