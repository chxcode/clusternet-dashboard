package kube

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
)

type ClusterPropertyChange struct {
	Before *string `json:"before"`
	After  string  `json:"after"`
}

type ClusterTaintChange struct {
	Key    string  `json:"key"`
	Effect string  `json:"effect"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	Remove bool    `json:"remove"`
}

type ClusterPropertyRequest struct {
	UID         string                 `json:"uid"`
	SyncMode    *ClusterPropertyChange `json:"syncMode"`
	ClusterType *ClusterPropertyChange `json:"clusterType"`
	Taints      []ClusterTaintChange   `json:"taints"`
}

type propertyTaint struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Effect   string `json:"effect"`
	ReadOnly bool   `json:"readOnly"`
}

type ClusterProperties struct {
	SyncMode    string          `json:"syncMode"`
	ClusterType string          `json:"clusterType"`
	AppPusher   *bool           `json:"appPusher"`
	Taints      []propertyTaint `json:"taints"`
}

func customTaint(key, effect string) bool {
	if len(validation.IsQualifiedName(key)) != 0 {
		return false
	}
	if prefix, _, qualified := strings.Cut(key, "/"); qualified {
		for _, system := range []string{"clusternet.io", "kubernetes.io", "k8s.io"} {
			if prefix == system || strings.HasSuffix(prefix, "."+system) {
				return false
			}
		}
	}
	return effect == "NoSchedule" || effect == "PreferNoSchedule" || effect == "NoExecute"
}

func propertySnapshot(obj *unstructured.Unstructured) *ClusterProperties {
	result := &ClusterProperties{
		SyncMode:    getNestedString(obj, "spec", "syncMode"),
		ClusterType: getNestedString(obj, "spec", "clusterType"),
		AppPusher:   reportedProbe(obj, "appPusher"),
		Taints:      []propertyTaint{},
	}
	taints, _, _ := unstructured.NestedSlice(obj.Object, "spec", "taints")
	for _, raw := range taints {
		entry, _ := raw.(map[string]any)
		key, effect := stringValue(entry["key"]), stringValue(entry["effect"])
		result.Taints = append(result.Taints, propertyTaint{Key: key, Effect: effect, Value: stringValue(entry["value"]), ReadOnly: !customTaint(key, effect)})
	}
	return result
}

type taintKey struct{ key, effect string }

func (p ClusterPropertyRequest) validate() error {
	if p.UID == "" || (p.SyncMode == nil && p.ClusterType == nil && len(p.Taints) == 0) {
		return apierrors.NewBadRequest("a cluster UID and property changes are required")
	}
	if c := p.SyncMode; c != nil && (c.Before == nil || (c.After != "Pull" && c.After != "Push" && c.After != "Dual")) {
		return apierrors.NewBadRequest("invalid sync mode change")
	}
	if c := p.ClusterType; c != nil && (c.Before == nil || (c.After != "EdgeCluster" && c.After != "StandardCluster")) {
		return apierrors.NewBadRequest("invalid cluster type change")
	}
	seen := map[taintKey]bool{}
	for _, c := range p.Taints {
		id := taintKey{c.Key, c.Effect}
		if seen[id] || !customTaint(c.Key, c.Effect) || c.Remove != (c.After == nil) ||
			(c.Remove && c.Before == nil) || (c.After != nil && len(validation.IsValidLabelValue(*c.After)) != 0) {
			return apierrors.NewBadRequest("invalid, duplicate or protected taint change")
		}
		seen[id] = true
	}
	return nil
}

var errPropertyChanged = errors.New("cluster identity or edited property changed")

// Arrays are replaced by merge patch. Rebuild only the touched entries against
// each fresh GET, retaining ordering, timeAdded and any unknown fields.
func mergeTaintChanges(obj *unstructured.Unstructured, changes []ClusterTaintChange) ([]any, error) {
	current, _, err := unstructured.NestedSlice(obj.Object, "spec", "taints")
	if err != nil {
		return nil, errPropertyChanged
	}
	byKey := map[taintKey]ClusterTaintChange{}
	for _, change := range changes {
		byKey[taintKey{change.Key, change.Effect}] = change
	}
	matched := map[taintKey]bool{}
	result := make([]any, 0, len(current))
	for _, raw := range current {
		item, _ := raw.(map[string]any)
		id := taintKey{stringValue(item["key"]), stringValue(item["effect"])}
		change, ok := byKey[id]
		if ok {
			if matched[id] || change.Before == nil || stringValue(item["value"]) != *change.Before {
				return nil, errPropertyChanged
			}
			matched[id] = true
			if change.Remove {
				continue
			}
			item["value"] = *change.After
		}
		result = append(result, raw)
	}
	for _, change := range changes {
		if matched[taintKey{change.Key, change.Effect}] {
			continue
		}
		if change.Before != nil {
			return nil, errPropertyChanged
		}
		result = append(result, map[string]any{"key": change.Key, "effect": change.Effect, "value": *change.After})
	}
	return result, nil
}

func (e *Explorer) ReadClusterProperties(ctx context.Context, namespace, name, uid string) (*ClusterProperties, error) {
	if uid == "" {
		return nil, apierrors.NewBadRequest("a cluster UID is required")
	}
	if e.dynamic == nil {
		return nil, apierrors.NewServiceUnavailable("Kubernetes client unavailable")
	}
	obj, err := e.dynamic.Resource(managedClusterGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if string(obj.GetUID()) != uid {
		return nil, apierrors.NewConflict(managedClusterGVR.GroupResource(), name, errPropertyChanged)
	}
	return propertySnapshot(obj), nil
}

func (e *Explorer) ChangeClusterProperties(ctx context.Context, namespace, name string, request ClusterPropertyRequest) (*ClusterProperties, error) {
	if err := request.validate(); err != nil {
		return nil, err
	}
	if e.dynamic == nil {
		return nil, apierrors.NewServiceUnavailable("Kubernetes client unavailable")
	}
	resource := e.dynamic.Resource(managedClusterGVR).Namespace(namespace)
	var result *ClusterProperties
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if string(obj.GetUID()) != request.UID || obj.GetResourceVersion() == "" || obj.GetDeletionTimestamp() != nil {
			return errPropertyChanged
		}
		fields := map[string]any{}
		for field, c := range map[string]*ClusterPropertyChange{"syncMode": request.SyncMode, "clusterType": request.ClusterType} {
			if c == nil {
				continue
			}
			value, _, err := unstructured.NestedString(obj.Object, "spec", field)
			if err != nil || value != *c.Before {
				return errPropertyChanged
			}
			fields[field] = c.After
		}
		if len(request.Taints) > 0 {
			updated, err := mergeTaintChanges(obj, request.Taints)
			if err != nil {
				return err
			}
			fields["taints"] = updated
		}
		raw, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": obj.GetResourceVersion()}, "spec": fields})
		if err != nil {
			return err
		}
		patched, err := resource.Patch(ctx, name, types.MergePatchType, raw, metav1.PatchOptions{})
		if err == nil {
			result = propertySnapshot(patched)
		}
		return err
	})
	if errors.Is(err, errPropertyChanged) {
		return nil, apierrors.NewConflict(managedClusterGVR.GroupResource(), name, err)
	}
	return result, err
}
