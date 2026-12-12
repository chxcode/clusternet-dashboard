package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
)

type LabelChange struct {
	Key    string
	Before *string
	After  *string
}

func (e *Explorer) ChangeClusterLabels(ctx context.Context, namespace, name, uid string, changes []LabelChange) (map[string]string, error) {
	if e.dynamic == nil {
		return nil, apierrors.NewServiceUnavailable("Kubernetes client unavailable")
	}
	if err := validateLabelChanges(uid, changes); err != nil {
		return nil, err
	}
	resource := e.dynamic.Resource(managedClusterGVR).Namespace(namespace)
	var updated map[string]string
	// Compare only edited keys. A heartbeat or unrelated label may change the
	// resourceVersion between GET and PATCH; retry that race against fresh data.
	labelConflict := errors.New("cluster identity or edited labels changed")
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cluster, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if string(cluster.GetUID()) != uid {
			return labelConflict
		}
		labels := cluster.GetLabels()
		patchLabels := map[string]*string{}
		for _, change := range changes {
			current, exists := labels[change.Key]
			if matchesLabel(current, exists, change.After) {
				continue // also makes retrying an already applied request safe.
			}
			if !matchesLabel(current, exists, change.Before) {
				return labelConflict
			}
			patchLabels[change.Key] = change.After
		}
		if len(patchLabels) == 0 {
			updated = labels
			return nil
		}
		if cluster.GetResourceVersion() == "" {
			return fmt.Errorf("cluster lacks a resourceVersion for conditional patch")
		}
		body, err := json.Marshal(map[string]any{"metadata": map[string]any{
			"resourceVersion": cluster.GetResourceVersion(), "labels": patchLabels,
		}})
		if err != nil {
			return err
		}
		saved, err := resource.Patch(ctx, name, types.MergePatchType, body, metav1.PatchOptions{})
		if err == nil {
			updated = saved.GetLabels()
		}
		return err
	})
	if errors.Is(err, labelConflict) {
		return nil, apierrors.NewConflict(managedClusterGVR.GroupResource(), name, labelConflict)
	}
	return updated, err
}

func matchesLabel(current string, exists bool, expected *string) bool {
	return (!exists && expected == nil) || (exists && expected != nil && current == *expected)
}

func validateLabelChanges(uid string, changes []LabelChange) error {
	if uid == "" || len(changes) == 0 {
		return apierrors.NewBadRequest("a cluster UID and label changes are required")
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if seen[change.Key] || len(validation.IsQualifiedName(change.Key)) != 0 {
			return apierrors.NewBadRequest("invalid or duplicate Kubernetes label key")
		}
		seen[change.Key] = true
		for _, value := range []*string{change.Before, change.After} {
			if value != nil && len(validation.IsValidLabelValue(*value)) != 0 {
				return apierrors.NewBadRequest("invalid Kubernetes label value")
			}
		}
	}
	return nil
}

type LabelImpactItem struct {
	ClusterReference
	Feeds []FeedSummary `json:"feeds"`
}

type LabelImpact struct {
	Added   []LabelImpactItem `json:"added"`
	Removed []LabelImpactItem `json:"removed"`
	Unknown []LabelImpactItem `json:"unknown"`
}

// Preview the union of all subscribers, not individual selector transitions.
// A candidate changes at most once, even with overlapping subscribers.
func (e *Explorer) PreviewLabelImpact(ctx context.Context, namespace, name, uid string, changes []LabelChange) (*LabelImpact, error) {
	if e.dynamic == nil {
		return nil, apierrors.NewServiceUnavailable("Kubernetes client unavailable")
	}
	if err := validateLabelChanges(uid, changes); err != nil {
		return nil, err
	}
	obj, err := e.dynamic.Resource(managedClusterGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	conflict := apierrors.NewConflict(managedClusterGVR.GroupResource(), name, errors.New("cluster identity or edited labels changed"))
	if string(obj.GetUID()) != uid {
		return nil, conflict
	}
	labels := obj.GetLabels()
	draft := map[string]string{}
	maps.Copy(draft, labels)
	for _, change := range changes {
		current, exists := labels[change.Key]
		if !matchesLabel(current, exists, change.Before) {
			return nil, conflict
		}
		if change.After == nil {
			delete(draft, change.Key)
		} else {
			draft[change.Key] = *change.After
		}
	}
	subs, err := e.listDynamic(ctx, subscriptionGVR, metav1.NamespaceAll)
	if err != nil {
		return nil, err
	}
	result := &LabelImpact{Added: []LabelImpactItem{}, Removed: []LabelImpactItem{}, Unknown: []LabelImpactItem{}}
	for i := range subs.Items {
		sub := &subs.Items[i]
		d := subscriptionDistribution(sub)
		before := subscriptionCoverage(d, []ManagedClusterSummary{{Labels: labels}}, nil).LabelMatchedClusters
		after := subscriptionCoverage(d, []ManagedClusterSummary{{Labels: draft}}, nil).LabelMatchedClusters
		if before != nil && after != nil && *before == *after {
			continue
		}
		item := LabelImpactItem{ClusterReference: ClusterReference{Namespace: sub.GetNamespace(), Name: sub.GetName()}, Feeds: subscriptionFeeds(sub)}
		switch {
		case before == nil || after == nil:
			result.Unknown = append(result.Unknown, item)
		case *after == 1:
			result.Added = append(result.Added, item)
		default:
			result.Removed = append(result.Removed, item)
		}
	}
	return result, nil
}
