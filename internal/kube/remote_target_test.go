package kube

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestRemoteTargetMatchesTheHubAndRejectsUnsafeOrUnavailableRoutes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    func(map[string]any)
		duplicate bool
	}{
		{"http child", func(status map[string]any) { status["apiserverURL"] = "http://child.invalid" }, false},
		{"no socket", func(status map[string]any) { status["useSocket"] = false }, false},
		{"offline", func(status map[string]any) { status["readyz"] = false }, false},
		{"ambiguous socket", func(status map[string]any) {}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mc := deployCluster("registered", demoID1)
			status := map[string]any{"apiserverURL": "https://child.invalid", "readyz": true}
			tc.change(status)
			mc.Object["status"] = status
			objects := []runtime.Object{mc}
			if tc.duplicate {
				objects = append(objects, deployCluster("reregistered", demoID1))
			}
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{managedClusterGVR: "ManagedClusterList"}, objects...)
			_, err := NewExplorer(nil, nil, client).ResolveRemoteTarget(t.Context(), RemoteIdentity{ClusterID: demoID1})
			if !apierrors.IsServiceUnavailable(err) {
				t.Fatalf("unavailable target = %v", err)
			}
		})
	}
}
