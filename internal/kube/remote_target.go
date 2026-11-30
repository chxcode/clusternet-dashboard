package kube

import (
	"context"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Exactly one identity is supplied. A release handle always includes its UID so
// an old browser tab cannot silently follow a replacement release.
type RemoteIdentity struct {
	ClusterID        string `json:"clusterId,omitempty"`
	ReleaseNamespace string `json:"releaseNamespace,omitempty"`
	ReleaseName      string `json:"releaseName,omitempty"`
	ReleaseUID       string `json:"releaseUID,omitempty"`
}

type RemoteTarget struct {
	ClusterID   string `json:"clusterId"`
	ClusterName string `json:"clusterName"`
	// The child's dedicated namespace in the parent cluster.
	ParentNamespace string   `json:"-"`
	Namespaces      []string `json:"namespaces"`
	Namespace       string   `json:"namespace,omitempty"`
	ReleaseName     string   `json:"releaseName,omitempty"`
}

// ResolveRemoteTarget checks the current registration on each request. The
// browser supplies neither the child API address nor a Helm label selector.
func (e *Explorer) ResolveRemoteTarget(ctx context.Context, key RemoteIdentity) (RemoteTarget, error) {
	var out RemoteTarget
	if e.dynamic == nil {
		return out, apierrors.NewServiceUnavailable("无法读取父集群登记信息")
	}
	var release *unstructured.Unstructured
	id := key.ClusterID
	if id != "" {
		if !clusterUUID.MatchString(id) || key.ReleaseName != "" || key.ReleaseUID != "" || key.ReleaseNamespace != "" {
			return out, apierrors.NewBadRequest("请选择一个有效的子集群或发布记录")
		}
	} else {
		if len(validation.IsDNS1123Label(key.ReleaseNamespace)) != 0 || len(validation.IsDNS1123Subdomain(key.ReleaseName)) != 0 || len(validation.IsDNS1123Subdomain(key.ReleaseUID)) != 0 {
			return out, apierrors.NewBadRequest("缺少有效的发布记录标识")
		}
		var err error
		release, err = e.dynamic.Resource(helmReleaseGVR).Namespace(key.ReleaseNamespace).Get(ctx, key.ReleaseName, metav1.GetOptions{})
		if err != nil {
			return out, err
		}
		if string(release.GetUID()) != key.ReleaseUID || release.GetDeletionTimestamp() != nil || !strings.EqualFold(getNestedString(release, "status", "phase"), "failed") {
			return out, apierrors.NewGone("该发布已被替换、删除或已不处于失败状态，请刷新发布记录")
		}
		out.Namespace = getNestedString(release, "spec", "targetNamespace")
		out.ReleaseName = release.GetName()
		if raw, _, _ := unstructured.NestedFieldNoCopy(release.Object, "spec", "releaseName"); raw != nil {
			out.ReleaseName = stringValue(raw)
		}
		if len(validation.IsDNS1123Label(out.Namespace)) != 0 || out.ReleaseName == "" || len(validation.IsValidLabelValue(out.ReleaseName)) != 0 {
			return out, apierrors.NewBadRequest("发布记录缺少可定位的目标命名空间或 Helm 实例名")
		}
		id = release.GetLabels()[deploymentIDLabel]
		if id == "" {
			// Older releases may omit the cluster ID. Use the label on their
			// dedicated parent namespace, never a display name or a name prefix.
			ns, err := e.dynamic.Resource(deploymentNamespaces).Get(ctx, key.ReleaseNamespace, metav1.GetOptions{})
			if err != nil {
				return out, err
			}
			if ns.GetDeletionTimestamp() == nil {
				id = ns.GetLabels()[deploymentIDLabel]
			}
		}
		if !clusterUUID.MatchString(id) {
			return out, apierrors.NewBadRequest("无法从发布记录及其专属命名空间确认子集群 ID")
		}
	}
	items, err := e.listDynamicWithOptions(ctx, managedClusterGVR, metav1.NamespaceAll, metav1.ListOptions{LabelSelector: labels.Set{deploymentIDLabel: id}.AsSelector().String()})
	if err != nil {
		return out, err
	}
	if len(items.Items) != 1 {
		return out, apierrors.NewServiceUnavailable("没有找到唯一匹配的子集群登记")
	}
	c := &items.Items[0]
	if c.GetDeletionTimestamp() != nil || getNestedString(c, "spec", "clusterId") != id || c.GetLabels()[deploymentIDLabel] != id {
		return out, apierrors.NewGone("子集群登记已变化，请刷新")
	}
	if release != nil && (c.GetNamespace() != release.GetNamespace() ||
		(release.GetLabels()["clusters.clusternet.io/cluster-name"] != "" && release.GetLabels()["clusters.clusternet.io/cluster-name"] != c.GetName())) {
		return out, apierrors.NewBadRequest("该发布的目标与当前子集群登记不一致")
	}
	if managedClusterStatus(c) == "NotReady" {
		return out, apierrors.NewServiceUnavailable("子集群当前上报为离线")
	}
	if socket := reportedProbe(c, "useSocket"); socket != nil && !*socket {
		return out, apierrors.NewServiceUnavailable("子集群 Agent 未启用 SocketConnection")
	}
	endpoint, err := url.Parse(getNestedString(c, "status", "apiserverURL"))
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return out, apierrors.NewServiceUnavailable("子集群尚未上报有效的 HTTPS API 地址")
	}
	out.ClusterID, out.ClusterName, out.ParentNamespace = id, c.GetName(), c.GetNamespace()
	return out, nil
}
