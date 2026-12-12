package server

import (
	"encoding/json"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"net/http"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
)

func TestClusterRelationsReadOnly(t *testing.T) {
	cluster := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "clusters.clusternet.io/v1beta1", "kind": "ManagedCluster", "metadata": map[string]any{"namespace": "one", "name": "edge", "uid": "id", "labels": map[string]any{"region": "east"}},
	}}
	glob := func(name, region string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apps.clusternet.io/v1alpha1", "kind": "Globalization", "metadata": map[string]any{"name": name},
			"spec": map[string]any{"clusterAffinity": map[string]any{"matchLabels": map[string]any{"region": region}}},
		}}
	}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "clusters.clusternet.io", Version: "v1beta1", Resource: "managedclusters"}: "ManagedClusterList",
		{Group: "apps.clusternet.io", Version: "v1alpha1", Resource: "subscriptions"}:      "SubscriptionList",
		{Group: "apps.clusternet.io", Version: "v1alpha1", Resource: "globalizations"}:     "GlobalizationList",
	}, cluster, glob("east-only", "east"), glob("west-only", "west"))
	handler := New(config.Config{BasePath: "/dashboard"}, WithExplorer(kube.NewExplorer(nil, nil, client)))
	const base = "/dashboard/api/clusters/one/edge/"
	r := workspaceGET(handler, base+"globalizations")
	var rules []kube.OverrideSummary
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &rules) != nil || len(rules) != 1 || rules[0].Name != "east-only" {
		t.Fatalf("unexpected response %d %s", r.Code, r.Body.String())
	}
	if r := workspaceGET(handler, base+"applications?uid=id"); r.Code != http.StatusOK || r.Body.String() != "[]\n" {
		t.Fatalf("unexpected applications %d %s", r.Code, r.Body.String())
	}
	if r := workspaceGET(handler, base+"applications?uid=old"); r.Code != http.StatusGone {
		t.Fatalf("old id %d", r.Code)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "list" {
			t.Fatalf("unexpected action %v", a)
		}
	}
}
