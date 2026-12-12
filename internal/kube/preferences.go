package kube

import (
	"context"
	"encoding/json"
	"errors"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// PreferenceStore points to one administrator-provisioned ConfigMap. There is
// no namespace-wide list/create permission, including in local kubeconfig mode.
type PreferenceStore struct {
	Namespace, Name string
}

// Scope separates dashboards and accounts sharing a store. Neither a display
// name nor any client-provided account or workspace ID participates.
func (s PreferenceStore) Scope(parent ParentConnection, basePath, account string) string {
	identity, _ := json.Marshal([]any{parent, basePath, s.Namespace, s.Name, account})
	return digest(string(identity))
}

func preferenceVersion(cm *corev1.ConfigMap, key string) string {
	return digest(key + "\x00" + string(cm.UID) + "\x00" + cm.ResourceVersion + "\x00" + cm.Data[key])
}

// A browser can be reused for a different parent behind the same URL.
// Include the actual store UID in its local key. The persisted data key
// stays stable across an administrator restoring the store from a backup.
func (e *Explorer) PreferenceBrowserScope(ctx context.Context, store PreferenceStore, scope string) (string, error) {
	cm, err := e.preferenceMap(ctx, store)
	if err != nil {
		return "", err
	}
	return digest(scope + "\x00" + string(cm.UID)), nil
}

func (e *Explorer) preferenceMap(ctx context.Context, store PreferenceStore) (*corev1.ConfigMap, error) {
	if e.client == nil || store.Namespace == "" || store.Name == "" {
		return nil, apierrors.NewServiceUnavailable("preference storage unavailable")
	}
	cm, err := e.client.CoreV1().ConfigMaps(store.Namespace).Get(ctx, store.Name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if cm.UID == "" || cm.ResourceVersion == "" || cm.DeletionTimestamp != nil {
		return nil, apierrors.NewServiceUnavailable("preference storage unavailable")
	}
	return cm, nil
}

type PreferenceRequest struct {
	ExpectedScope string
	Version       string
	Replacement   string
}

// Preferences reads the requested scope, or conditionally replaces its one
// entry. The client must have observed the same snapshot and the apiserver
// must still have the same resourceVersion when it applies the patch.
func (e *Explorer) Preferences(ctx context.Context, store PreferenceStore, scope string, request PreferenceRequest) (version, value string, err error) {
	if scope == "" {
		return "", "", apierrors.NewServiceUnavailable("preference storage unavailable")
	}
	cm, err := e.preferenceMap(ctx, store)
	if err != nil {
		return "", "", err
	}
	// An old page can detect a different workspace, never select another one.
	if request.ExpectedScope != "" && request.ExpectedScope != digest(scope+"\x00"+string(cm.UID)) {
		return "", "", apierrors.NewConflict(corev1.Resource("configmaps"), store.Name, errors.New("preference scope changed"))
	}
	before, replacement := request.Version, request.Replacement
	key := "preferences-" + scope
	version = preferenceVersion(cm, key)
	value, found := cm.Data[key]
	if found && value == "" {
		return "", "", apierrors.NewServiceUnavailable("invalid preference data")
	}
	if replacement == "" && before == "" {
		return version, value, nil
	}
	if before != version || replacement == "" {
		return "", "", apierrors.NewConflict(corev1.Resource("configmaps"), store.Name, errors.New("preferences changed"))
	}
	if replacement == value {
		return version, value, nil
	}
	size := len(replacement) - len(value)
	for _, v := range cm.Data {
		size += len(v)
	}
	for _, v := range cm.BinaryData {
		size += len(v)
	}
	if size > 1<<20 {
		return "", "", apierrors.NewRequestEntityTooLargeError("preference storage full")
	}
	patch, _ := json.Marshal(map[string]any{
		"metadata": map[string]string{"resourceVersion": cm.ResourceVersion},
		"data":     map[string]string{key: replacement},
	})
	saved, err := e.client.CoreV1().ConfigMaps(store.Namespace).Patch(ctx, store.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return "", "", err
	}
	if saved.Data[key] != replacement || saved.ResourceVersion == "" {
		return "", "", apierrors.NewServiceUnavailable("preference write not confirmed")
	}
	return preferenceVersion(saved, key), replacement, nil
}
