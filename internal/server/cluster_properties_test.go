package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

var editedGVR = schema.GroupVersionResource{Group: "clusters.clusternet.io", Version: "v1beta1", Resource: "managedclusters"}

func clusterRequest(h http.Handler, method, action, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost/dash/api/clusters/test/edge/"+action, strings.NewReader(body))
	req.Header.Set("Origin", "http://localhost")
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	return response
}

func TestLabelImpactUsesOnlyReadsAndDeduplicates(t *testing.T) {
	client, _ := labelsFixture()
	obj, _ := client.Tracker().Get(editedGVR, "test", "edge")
	sub := func(name string, selector any) runtime.Object {
		rule := map[string]any{"clusterAffinity": selector}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apps.clusternet.io/v1alpha1", "kind": "Subscription", "metadata": map[string]any{"name": name, "namespace": "prod"},
			"spec": map[string]any{"feeds": []any{map[string]any{"name": "agent", "kind": "Deployment", "namespace": "work"}}, "subscribers": []any{rule, rule}},
		}}
	}
	matches := func(key, value string) any { return map[string]any{"matchLabels": map[string]any{key: value}} }
	client = fake.NewSimpleDynamicClient(runtime.NewScheme(), obj, sub("enter", matches("fresh", "")), sub("exit", matches("delete", "")), sub("other", matches("example.com/rack", "new")), sub("invalid", "oops"), sub("all", map[string]any{}))
	h := New(config.Config{BasePath: "/dash"}, WithExplorer(kube.NewExplorer(nil, nil, client)), WithLabelEditing(true))
	result := clusterRequest(h, "POST", "label-impact", labelChanges)
	body := result.Body.String()
	if result.Code != 200 || strings.Count(body, `"name":"enter"`) != 1 || !strings.Contains(body, `"name":"other"`) || !strings.Contains(body, `"removed":[{"namespace":"prod","name":"exit"`) || !strings.Contains(body, `"unknown":[{"namespace":"prod","name":"invalid"`) || strings.Contains(body, `"name":"all"`) || !strings.Contains(body, `"name":"agent"`) {
		t.Fatalf("impact %d %s", result.Code, body)
	}
	if got := clusterRequest(h, "POST", "label-impact", strings.Replace(labelChanges, "old", "outdated", 1)); got.Code != 409 {
		t.Fatalf("stale label %d", got.Code)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "list" && a.GetVerb() != "get" {
			t.Fatalf("preview wrote to cluster: %s", a.GetVerb())
		}
	}
}

func TestPropertyBoundaries(t *testing.T) {
	const change = `"syncMode":{"before":"","after":"Dual"}`
	for _, tc := range []struct {
		fields string
		status int
	}{
		{change, 200},
		{`"clusterType":{"before":"","after":"StandardCluster"}`, 200},
		{`"status":{}`, 400}, {`"clusterInitBaseName":"test"`, 400}, {`"clusterId":"test"`, 400}, {`"metadata":{}`, 400},
		{`"syncMode":{"before":"Pull","after":"Dual"}`, 409},
		{`"syncMode":{"after":"Push"}`, 400},
		{`"syncMode":{"before":"","after":"Auto"}`, 400},
		{`"clusterType":{"before":"","after":"custom"}`, 400},
		{`"taints":[{"key":"clusters.clusternet.io/initialization","effect":"NoSchedule","after":"x"}]`, 400},
		{`"taints":[{"key":"clusters.clusternet.io/unschedulable","effect":"NoSchedule","before":"","remove":true}]`, 400},
		{`"taints":[{"key":"bad key","effect":"NoSchedule","after":"x"}]`, 400},
		{`"taints":[{"key":"x","effect":"bad","after":"x"}]`, 400},
		{`"taints":[{"key":"x","effect":"NoSchedule","before":"stale","after":"x"}]`, 409},
		{`"taints":[{"key":"x","effect":"NoSchedule","before":"stale"}]`, 400},
	} {
		client, exp := labelsFixture()
		h := New(config.Config{BasePath: "/dash"}, WithExplorer(exp), WithClusterPropertyEditing(true))
		body := `{"uid":"object-uid",` + tc.fields + `}`
		r := clusterRequest(h, "PATCH", "properties", body)
		if r.Code != tc.status {
			t.Errorf("%s status %d: %s", tc.fields, r.Code, r.Body.String())
		}
		if tc.status != 200 {
			for _, a := range client.Actions() {
				if a.GetVerb() == "patch" {
					t.Fatal("invalid patch")
				}
			}
		}
	}
	_, exp := labelsFixture()
	disabled := New(config.Config{BasePath: "/dash"}, WithExplorer(exp), WithLabelEditing(true))
	if r := clusterRequest(disabled, "PATCH", "properties", `{"uid":"object-uid",`+change+`}`); r.Code != 403 {
		t.Fatalf("label permission leaked %d", r.Code)
	}
	enabled := New(config.Config{BasePath: "/dash"}, WithExplorer(exp), WithClusterPropertyEditing(true))
	if r := clusterRequest(enabled, "PATCH", "properties", `{"uid":"stale",`+change+`}`); r.Code != 409 {
		t.Fatalf("replaced %d", r.Code)
	}
}

func TestPropertyChangeMergesConcurrentTaints(t *testing.T) {
	client, exp := labelsFixture()
	obj, _ := client.Tracker().Get(editedGVR, "test", "edge")
	cluster := obj.(*unstructured.Unstructured)
	spec := cluster.Object["spec"].(map[string]any)
	spec["clusterType"] = "custom"
	spec["syncMode"] = "Pull"
	spec["taints"] = []any{
		map[string]any{"key": "tier", "effect": "NoSchedule", "value": "blue", "timeAdded": "2026-01-01T00:00:00Z"},
		map[string]any{"key": "tier", "effect": "NoExecute", "value": "other"},
		map[string]any{"key": "obsolete", "effect": "NoSchedule"}}
	if err := client.Tracker().Update(editedGVR, cluster, "test"); err != nil {
		t.Fatal(err)
	}
	h := New(config.Config{BasePath: "/dash"}, WithExplorer(exp), WithClusterPropertyEditing(true))
	preview := clusterRequest(h, "POST", "property-snapshot", `{"uid":"object-uid"}`)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), `"value":"blue"`) || strings.Contains(preview.Body.String(), "timeAdded") {
		t.Fatal(preview.Body.String())
	}
	patches := 0
	client.PrependReactor("patch", "managedclusters", func(action clienttesting.Action) (bool, runtime.Object, error) {
		patches++
		var patch map[string]map[string]json.RawMessage
		raw := action.(clienttesting.PatchAction).GetPatch()
		if json.Unmarshal(raw, &patch) != nil || len(patch) != 2 || len(patch["metadata"]) != 1 || len(patch["spec"]) != 2 || patch["spec"]["syncMode"] == nil || patch["spec"]["taints"] == nil {
			t.Fatalf("oversized patch %s", raw)
		}
		if patches == 1 {
			cluster.SetResourceVersion("11")
			spec["taints"] = append(spec["taints"].([]any), map[string]any{"key": "clusters.clusternet.io/unschedulable", "effect": "NoSchedule", "timeAdded": "2026-02-01T00:00:00Z"}, map[string]any{"key": "another", "effect": "NoExecute", "value": "concurrent"})
			if err := client.Tracker().Update(editedGVR, cluster, "test"); err != nil {
				t.Fatal(err)
			}
			return true, nil, apierrors.NewConflict(editedGVR.GroupResource(), "edge", errors.New("heartbeat"))
		}
		if string(patch["metadata"]["resourceVersion"]) != `"11"` {
			t.Fatal("stale version")
		}
		return false, nil, nil
	})
	body := `{"uid":"object-uid","syncMode":{"before":"Pull","after":"Dual"},"taints":[{"key":"tier","effect":"NoSchedule","before":"blue","after":"red"},{"key":"obsolete","effect":"NoSchedule","before":"","remove":true},{"key":"new","effect":"PreferNoSchedule","after":""}]}`
	if r := clusterRequest(h, "PATCH", "properties", body); r.Code != 200 || patches != 2 {
		t.Fatalf("patches=%d %d %s", patches, r.Code, r.Body.String())
	}
	check, _ := client.Tracker().Get(editedGVR, "test", "edge")
	raw, _ := json.Marshal(check)
	for _, want := range []string{"custom", "registration-id", "unschedulable", "2026-01-01", "2026-02-01", "red", "other", "concurrent", "new", "Dual"} {
		if !strings.Contains(string(raw), want) || strings.Contains(string(raw), "obsolete") {
			t.Fatalf("missing %s: %s", want, raw)
		}
	}
	if r := clusterRequest(h, "PATCH", "properties", strings.Replace(body, "Pull", "Dual", 1)); r.Code != 409 {
		t.Fatalf("expected stale taint conflict %d", r.Code)
	}
}
