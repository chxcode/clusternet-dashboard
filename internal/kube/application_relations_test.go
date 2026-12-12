package kube

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestClusterApplicationsReadOnlyAndExact(t *testing.T) {
	cluster := func(ns, id string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "clusters.clusternet.io/v1beta1", "kind": "ManagedCluster",
			"metadata": map[string]any{"namespace": ns, "name": "edge", "uid": "uid-" + id, "labels": map[string]any{"region": "east"}},
			"spec":     map[string]any{"clusterId": id},
		}}
	}
	sub := func(name, region string, bindings []any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apps.clusternet.io/v1alpha1", "kind": "Subscription",
			"metadata": map[string]any{"namespace": "apps", "name": name},
			"spec": map[string]any{"feeds": []any{map[string]any{"name": "video", "kind": "Deployment", "namespace": "edge", "apiVersion": "apps/v1"}},
				"subscribers": []any{map[string]any{"clusterAffinity": map[string]any{"matchLabels": map[string]any{"region": region}}}}},
			"status": map[string]any{"bindingClusters": bindings, "aggregatedStatuses": []any{map[string]any{
				"name": "video", "kind": "Deployment", "namespace": "edge", "apiVersion": "apps/v1",
				"feedStatusDetails": []any{map[string]any{"clusterName": "edge", "clusterId": "b", "available": true}, map[string]any{"clusterName": "edge", "clusterId": "a", "available": false}},
			}}},
		}}
	}
	c := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		managedClusterGVR: "ManagedClusterList", subscriptionGVR: "SubscriptionList",
	}, cluster("one", "a"), cluster("two", "b"), sub("changed", "west", []any{"one/edge", "two/edge"}), sub("future", "east", []any{}), sub("unknown", "east", []any{"edge"}))
	e := &Explorer{dynamic: c}
	rows, err := e.ClusterApplications(context.Background(), "one", "edge", "uid-a")
	if err != nil || len(rows) != 3 {
		t.Fatalf("unexpected rows %v %v", rows, err)
	}
	for _, r := range rows {
		switch r.Name {
		case "changed":
			if r.Bound == nil || !*r.Bound || r.Matched == nil || *r.Matched || len(r.FeedReports) != 1 || *r.FeedReports[0].Available {
				t.Fatalf("wrong target %+v", r)
			}
		case "future":
			if r.Bound == nil || *r.Bound || r.Matched == nil || !*r.Matched {
				t.Fatalf("expected match without binding %+v", r)
			}
		case "unknown":
			if r.Bound != nil {
				t.Fatalf("ambiguous binding %+v", r)
			}
		}
	}
	if len(c.Actions()) != 2 {
		t.Fatalf("expected two lists, got %v", c.Actions())
	}
	for _, a := range c.Actions() {
		if a.GetVerb() != "list" {
			t.Fatalf("unexpected write %v", a)
		}
	}
	if _, err := e.ClusterApplications(context.Background(), "one", "edge", "old"); err == nil {
		t.Fatal("stale cluster identity was accepted")
	}
}

func TestOverrideFieldProjection(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"clusterAffinity": map[string]any{"matchLabels": map[string]any{"region": "east"}},
		"overrides": []any{
			map[string]any{"type": "MergePatch", "value": "spec:\n  replicas: 4\n  template: {data: private-field}"},
			map[string]any{"type": "JSONPatch", "value": `[{"op":"replace","path":"/spec/replicas","value":3},{"op":"add","path":"/data/private-field","value":"secret-value"}]`},
			map[string]any{"type": "Helm", "value": "{{ unknown }}"},
		},
	}}}
	got := NewOverrideSummary(obj, "Globalization")
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "private-field") || strings.Contains(string(data), "secret-value") || len(got.Rules[0].Fields) != 2 || len(got.Rules[1].Fields) != 2 || len(got.Rules[2].Fields) != 0 {
		t.Fatalf("bad field projection %s", data)
	}
	if !matchesOverride(got, ManagedClusterSummary{Labels: map[string]string{"region": "east"}}) || matchesOverride(got, ManagedClusterSummary{Labels: map[string]string{"region": "west"}}) {
		t.Fatal("selector mismatch")
	}
}

func TestApplicationFeedIdentities(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"feeds": []any{
		map[string]any{"name": "web", "namespace": "app", "kind": "Deployment", "apiVersion": "apps/v1", "scheduling": "private-payload"},
	}}}}
	summary := NewSubscriptionSummary(obj)
	raw, _ := json.Marshal(summary)
	if len(summary.Feeds) != 1 || summary.Feeds[0].Namespace != "app" || strings.Contains(string(raw), "private-payload") {
		t.Fatal("feed identities unavailable or raw data leaked")
	}
}

func TestApplicationReportsRequireCurrentFeedAndEvidence(t *testing.T) {
	feed := func(name string) map[string]any {
		return map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "namespace": "work", "name": name}
	}
	for _, tc := range []struct {
		name, reported string
		evidence       map[string]any
		want           int
	}{
		{"old feed", "old", map[string]any{"available": true}, 0},
		{"preallocated entry", "current", map[string]any{"replicaStatus": map[string]any{}}, 0},
		{"preallocated entry without counters", "current", map[string]any{}, 0},
		{"explicit false", "current", map[string]any{"available": false}, 1},
		{"explicit zero", "current", map[string]any{"replicaStatus": map[string]any{"readyReplicas": int64(0)}}, 1},
		{"synchronized", "current", map[string]any{"available": true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.evidence["clusterId"], tc.evidence["clusterName"] = "one", "edge"
			status := feed(tc.reported)
			status["feedStatusDetails"] = []any{tc.evidence}
			obj := &unstructured.Unstructured{Object: map[string]any{
				"spec":   map[string]any{"feeds": []any{feed("current")}},
				"status": map[string]any{"bindingClusters": []any{"test/edge"}, "aggregatedStatuses": []any{status}},
			}}
			detail := NewSubscriptionDetail(obj, []ManagedClusterSummary{{Namespace: "test", Name: "edge", ClusterID: "one"}})
			target := detail.TargetClusters[0]
			if len(target.FeedReports) != tc.want || target.Observed != (tc.want > 0) ||
				detail.Summary.ObservedReleases != int64(tc.want) || NewSubscriptionSummary(obj).ObservedReleases != int64(tc.want) {
				t.Fatalf("unexpected report state: %+v", detail)
			}
		})
	}
}

func TestApplicationReleaseNameFallback(t *testing.T) {
	for _, tc := range []struct {
		spec map[string]any
		want string
	}{
		{map[string]any{}, "legacy"},
		{map[string]any{"releaseName": nil}, "legacy"},
		{map[string]any{"releaseName": ""}, ""},
		{map[string]any{"releaseName": "custom"}, "custom"},
	} {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"name": "legacy"}, "spec": tc.spec,
		}}
		data, err := json.Marshal(NewHelmReleaseSummary(obj))
		var fields map[string]any
		if err != nil || json.Unmarshal(data, &fields) != nil || fields["releaseName"] != tc.want {
			t.Errorf("spec %v: expected name %q, got %s", tc.spec, tc.want, data)
		}
	}
}
