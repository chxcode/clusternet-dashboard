package kube

import (
	"context"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

// Project one cluster's evidence per subscription. Helm records are read separately
// so lack of access to them does not hide the scheduler's decisions.
type ClusterApplication struct {
	Namespace         string             `json:"namespace"`
	Name              string             `json:"name"`
	UID               string             `json:"uid,omitempty"`
	Matched           *bool              `json:"matched,omitempty"`
	Bound             *bool              `json:"bound,omitempty"`
	Feeds             []FeedSummary      `json:"feeds"`
	FeedReports       []TargetFeedReport `json:"feedReports,omitempty"`
	UnattributedFeeds []FeedSummary      `json:"unattributedFeeds,omitempty"`
}

func (e *Explorer) applicationCluster(ctx context.Context, namespace, name, uid string) (ManagedClusterSummary, bool, error) {
	clusters, err := e.ManagedClusters(ctx)
	if err != nil {
		return ManagedClusterSummary{}, false, err
	}
	var target ManagedClusterSummary
	names := 0
	for _, c := range clusters {
		if c.Name == name {
			names++
			if c.Namespace == namespace {
				target = c
			}
		}
	}
	if target.Name == "" {
		return target, false, apierrors.NewNotFound(managedClusterGVR.GroupResource(), name)
	}
	if uid != "" && target.UID != uid {
		return target, false, apierrors.NewGone("cluster identity changed")
	}
	return target, names == 1, nil
}

func (e *Explorer) ClusterApplications(ctx context.Context, namespace, name, uid string) ([]ClusterApplication, error) {
	cluster, unique, err := e.applicationCluster(ctx, namespace, name, uid)
	if err != nil {
		return nil, err
	}
	return listCatalog(ctx, e, subscriptionGVR, func(obj *unstructured.Unstructured) ClusterApplication {
		row := ClusterApplication{Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID()), Feeds: subscriptionFeeds(obj)}
		coverage := subscriptionCoverage(subscriptionDistribution(obj), []ManagedClusterSummary{cluster}, nil)
		if coverage.LabelMatchedClusters != nil {
			matched := *coverage.LabelMatchedClusters > 0
			row.Matched = &matched
		}
		bindings := distinctSubscriptionBindings(obj)
		if bindings == nil {
			return row
		}
		exact := slices.Contains(bindings, namespace+"/"+name)
		legacy := slices.Contains(bindings, name)
		if !exact && legacy && !unique {
			return row
		}
		bound := exact || legacy
		row.Bound = &bound
		if bound {
			count := 0
			for _, key := range bindings {
				if _, n := splitNamespacedName(key); n == name {
					count++
				}
			}
			row.FeedReports, row.UnattributedFeeds = targetReports(observedFeedStatusDetails(obj, row.Feeds)[name], cluster.ClusterID, unique && count == 1)
		}
		return row
	})
}

func matchesOverride(o OverrideSummary, cluster ManagedClusterSummary) bool {
	// Include malformed selectors as indeterminate, never as confirmed matches.
	if o.InvalidSelector {
		return true
	}
	query, err := labels.Parse(o.ClusterSelector)
	return err == nil && query.Matches(labels.Set(cluster.Labels))
}

func (e *Explorer) ClusterGlobalizations(ctx context.Context, namespace, name string) ([]OverrideSummary, error) {
	cluster, _, err := e.applicationCluster(ctx, namespace, name, "")
	if err != nil {
		return nil, err
	}
	rules, err := e.Globalizations(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rules, func(r OverrideSummary) bool { return !matchesOverride(r, cluster) }), nil
}

// User-provided keys below data, annotations, env, etc. may themselves be sensitive.
// Return only a small, fixed vocabulary of field prefixes, never raw keys or values.
func overrideFields(kind, value string) []string {
	if value == "" || len(value) > 65536 || strings.Contains(value, "{{") {
		return nil
	}
	fields := map[string]bool{}
	add := func(path string) {
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		switch parts[0] {
		case "spec", "metadata", "data", "stringData", "binaryData", "replicaCount", "image", "resources", "service", "ingress", "nodeSelector", "tolerations", "affinity", "persistence", "version", "chart":
			prefix := "/" + parts[0]
			if len(parts) > 1 {
				switch parts[0] + "/" + parts[1] {
				case "spec/replicas", "spec/template", "spec/selector", "spec/strategy", "spec/ports", "spec/type", "spec/resources", "metadata/labels", "metadata/annotations", "image/tag", "image/repository":
					prefix += "/" + parts[1]
				}
			}
			fields[prefix] = true
		}
	}
	switch kind {
	case "MergePatch", "Helm":
		var patch map[string]any
		if yaml.UnmarshalStrict([]byte(value), &patch) != nil {
			return nil
		}
		for key, v := range patch {
			if nested, ok := v.(map[string]any); ok && len(nested) > 0 {
				for sub := range nested {
					add("/" + key + "/" + sub)
				}
			} else {
				add("/" + key)
			}
		}
	case "JSONPatch":
		var ops []struct{ Op, Path, From string }
		if yaml.Unmarshal([]byte(value), &ops) != nil {
			return nil
		}
		for _, op := range ops {
			if !strings.HasPrefix(op.Path, "/") {
				return nil
			}
			switch op.Op {
			case "move":
				if !strings.HasPrefix(op.From, "/") {
					return nil
				}
				add(op.From)
			case "add", "remove", "replace", "copy":
			case "test":
				continue
			default:
				return nil
			}
			add(op.Path)
		}
	}
	paths := make([]string, 0, len(fields))
	for path := range fields {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths
}
