package kube

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

type RemoteReader interface {
	Read(context.Context, string, string, RemoteQuery) ([]byte, error)
}

type RemoteResult struct {
	Kind      string        `json:"kind"`
	Pods      []RemotePod   `json:"pods,omitempty"`
	Events    []RemoteEvent `json:"events,omitempty"`
	Logs      string        `json:"logs,omitempty"`
	Truncated bool          `json:"truncated"`
}

type RemotePod struct {
	instance   string
	Name       string            `json:"name"`
	UID        string            `json:"uid"`
	Phase      string            `json:"phase"`
	Ready      int               `json:"ready"`
	Total      int               `json:"total"`
	Restarts   int64             `json:"restarts"`
	Containers []RemoteContainer `json:"containers"`
}

type RemoteContainer struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Restarts int32  `json:"restarts"`
	Reason   string `json:"reason,omitempty"`
}

type RemoteEvent struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	Object   string `json:"object"`
	LastSeen string `json:"lastSeen"`
	Count    int32  `json:"count"`
}

const instanceLabel = "app.kubernetes.io/instance"
const remoteLogLimit = 65536
const remoteListLimit = 100

func remoteSyntaxError() error {
	return apierrors.NewBadRequest("仅支持 kubectl get pods [名称]、kubectl get events、kubectl logs POD [-c 容器] [--tail=1..500] [--previous]；-n 只能指定当前命名空间")
}

// The browser's command line has a small grammar. It never becomes a shell
// command, kubectl argument vector, URL, or an arbitrary Kubernetes API path.
func parseRemoteCommand(namespace, command string) (RemoteQuery, error) {
	var q RemoteQuery
	if len(validation.IsDNS1123Label(namespace)) != 0 || len(command) > 512 ||
		strings.IndexFunc(command, func(r rune) bool { return r != '\t' && (r < ' ' || r > '~') }) >= 0 {
		return q, remoteSyntaxError()
	}
	args := strings.Fields(command)
	if len(args) < 3 || args[0] != "kubectl" {
		return q, remoteSyntaxError()
	}

	var positional []string
	sawNamespace, sawTail := false, false
	for i := 1; i < len(args); i++ {
		flag, value, attached := strings.Cut(args[i], "=")
		switch flag {
		case "-n", "--namespace", "-c", "--container", "--tail":
			if !attached {
				i++
				if i == len(args) {
					return q, remoteSyntaxError()
				}
				value = args[i]
			}
			switch flag {
			case "-n", "--namespace":
				if sawNamespace || value != namespace {
					return q, remoteSyntaxError()
				}
				sawNamespace = true
			case "-c", "--container":
				if q.Container != "" || len(validation.IsDNS1123Label(value)) != 0 {
					return q, remoteSyntaxError()
				}
				q.Container = value
			case "--tail":
				tail, err := strconv.ParseInt(value, 10, 64)
				if err != nil || tail < 1 || tail > 500 || sawTail {
					return q, remoteSyntaxError()
				}
				sawTail, q.TailLines = true, tail
			}
		case "--previous", "-p":
			if attached || q.Previous {
				return q, remoteSyntaxError()
			}
			q.Previous = true
		default:
			if strings.HasPrefix(flag, "-") {
				return q, remoteSyntaxError()
			}
			positional = append(positional, args[i])
		}
	}
	if len(positional) < 2 {
		return q, remoteSyntaxError()
	}
	switch positional[0] {
	case "get":
		if q.Previous || q.Container != "" || sawTail || len(positional) > 3 {
			return q, remoteSyntaxError()
		}
		target, name, joined := strings.Cut(positional[1], "/")
		switch target {
		case "pod", "po", "pods":
			q.Resource = "pods"
		case "events", "event", "ev":
			q.Resource = "events"
		default:
			return q, remoteSyntaxError()
		}
		if len(positional) == 3 {
			if joined {
				return q, remoteSyntaxError()
			}
			name, joined = positional[2], true
		}
		if joined {
			if q.Resource != "pods" || len(validation.IsDNS1123Subdomain(name)) != 0 {
				return q, remoteSyntaxError()
			}
			q.Name = name
		}
	case "logs":
		if len(positional) != 2 {
			return q, remoteSyntaxError()
		}
		name := strings.TrimPrefix(positional[1], "pod/")
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return q, remoteSyntaxError()
		}
		q.Resource, q.Name, q.Log = "pods", name, true
		if !sawTail {
			q.TailLines = 200
		}
	default:
		return q, remoteSyntaxError()
	}
	return q, nil
}

func RunRemoteCommand(ctx context.Context, reader RemoteReader, clusterID, namespace, command string) (RemoteResult, error) {
	q, err := parseRemoteCommand(namespace, command)
	if err != nil {
		return RemoteResult{}, err
	}
	return runRemoteQuery(ctx, reader, clusterID, namespace, q)
}

func RemoteReleasePods(ctx context.Context, reader RemoteReader, clusterID, namespace, releaseName string) (RemoteResult, error) {
	if releaseName == "" || len(validation.IsValidLabelValue(releaseName)) != 0 {
		return RemoteResult{}, apierrors.NewBadRequest("无法根据 Helm 发布名匹配 Pod")
	}
	q := RemoteQuery{Resource: "pods", LabelSelector: labels.Set{instanceLabel: releaseName}.AsSelector().String()}
	return runRemoteQuery(ctx, reader, clusterID, namespace, q)
}

func RemotePodEvents(ctx context.Context, reader RemoteReader, clusterID, namespace, podName, podUID, releaseName string) (RemoteResult, error) {
	if !validRemotePodRef(podName, podUID) {
		return RemoteResult{}, apierrors.NewBadRequest("请从当前查询结果中选择 Pod")
	}
	if releaseName != "" {
		if err := verifyRemotePod(ctx, reader, clusterID, namespace, podName, podUID, releaseName); err != nil {
			return RemoteResult{}, err
		}
	}
	selector := fields.Set{"involvedObject.kind": "Pod", "involvedObject.uid": podUID, "involvedObject.name": podName}.AsSelector()
	return runRemoteQuery(ctx, reader, clusterID, namespace, RemoteQuery{Resource: "events", FieldSelector: selector.String()})
}

func validRemotePodRef(name, uid string) bool {
	return len(validation.IsDNS1123Subdomain(name)) == 0 && len(validation.IsDNS1123Subdomain(uid)) == 0
}

// Kubernetes addresses pod logs by name. Check the UID on both sides of the
// log read, and discard the response if the selection was replaced mid-read.
func RemotePodLogs(ctx context.Context, reader RemoteReader, clusterID, namespace, podName, podUID, container string, tail int64, previous bool, releaseName string) (RemoteResult, error) {
	if !validRemotePodRef(podName, podUID) || (container != "" && len(validation.IsDNS1123Label(container)) != 0) || tail < 1 || tail > 500 {
		return RemoteResult{}, apierrors.NewBadRequest("无效的 Pod、容器或日志行数")
	}

	if err := verifyRemotePod(ctx, reader, clusterID, namespace, podName, podUID, releaseName); err != nil {
		return RemoteResult{}, err
	}
	result, err := runRemoteQuery(ctx, reader, clusterID, namespace, RemoteQuery{Resource: "pods", Name: podName, Log: true, Container: container, TailLines: tail, Previous: previous})
	if err != nil {
		return RemoteResult{}, err
	}
	if err := verifyRemotePod(ctx, reader, clusterID, namespace, podName, podUID, releaseName); err != nil {
		return RemoteResult{}, err
	}
	return result, nil
}

func verifyRemotePod(ctx context.Context, reader RemoteReader, clusterID, namespace, podName, podUID, releaseName string) error {
	result, err := runRemoteQuery(ctx, reader, clusterID, namespace, RemoteQuery{Resource: "pods", Name: podName})
	if err != nil {
		return err
	}
	if len(result.Pods) != 1 || result.Pods[0].UID != podUID || (releaseName != "" && result.Pods[0].instance != releaseName) {
		return apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, podName, errors.New("Pod 或发布标签已变化，请刷新后重新选择"))
	}
	return nil
}

func runRemoteQuery(ctx context.Context, reader RemoteReader, clusterID, namespace string, q RemoteQuery) (RemoteResult, error) {
	data, err := reader.Read(ctx, clusterID, namespace, q)
	if err != nil {
		return RemoteResult{}, err
	}
	if q.Log {
		truncated := len(data) >= remoteLogLimit
		if len(data) > remoteLogLimit {
			data = data[:remoteLogLimit]
		}
		return RemoteResult{Kind: "logs", Logs: string(data), Truncated: truncated}, nil
	}
	invalid := apierrors.NewServiceUnavailable("子集群返回了无法识别的资源数据")
	switch q.Resource {
	case "pods":
		var list corev1.PodList
		if q.Name == "" {
			if json.Unmarshal(data, &list) != nil || list.Items == nil {
				return RemoteResult{}, invalid
			}
		} else {
			var pod corev1.Pod
			if json.Unmarshal(data, &pod) != nil || pod.Name != q.Name || pod.Namespace != namespace {
				return RemoteResult{}, invalid
			}
			list.Items = []corev1.Pod{pod}
		}
		selector, err := labels.Parse(q.LabelSelector)
		if err != nil {
			return RemoteResult{}, err
		}
		result := RemoteResult{Kind: "pods", Truncated: list.Continue != ""}
		for i := range list.Items {
			pod := &list.Items[i]
			if pod.Namespace == namespace && pod.Name != "" && pod.UID != "" && selector.Matches(labels.Set(pod.Labels)) {
				result.Pods = append(result.Pods, summarizeRemotePod(pod))
			}
		}
		if len(result.Pods) > remoteListLimit {
			result.Pods = result.Pods[:remoteListLimit]
			result.Truncated = true
		}
		sort.Slice(result.Pods, func(i, j int) bool { return result.Pods[i].Name < result.Pods[j].Name })
		return result, nil
	case "events":
		var list corev1.EventList
		if json.Unmarshal(data, &list) != nil || list.Items == nil {
			return RemoteResult{}, invalid
		}
		selector, err := fields.ParseSelector(q.FieldSelector)
		if err != nil {
			return RemoteResult{}, err
		}
		result := RemoteResult{Kind: "events", Truncated: list.Continue != ""}
		for _, ev := range list.Items {
			ref := ev.InvolvedObject
			if ev.Namespace != namespace || !selector.Matches(fields.Set{"involvedObject.kind": ref.Kind, "involvedObject.name": ref.Name, "involvedObject.uid": string(ref.UID)}) {
				continue
			}
			summary := NewEventSummary(ev)
			count := ev.Count
			if ev.Series != nil && ev.Series.Count > 0 {
				count = ev.Series.Count
			}
			result.Events = append(result.Events, RemoteEvent{Type: summary.Type, Reason: summary.Reason, Message: summary.Message, Object: summary.Involved, LastSeen: summary.LastSeen, Count: max(1, count)})
		}
		if len(result.Events) > remoteListLimit {
			result.Events = result.Events[:remoteListLimit]
			result.Truncated = true
		}
		sort.SliceStable(result.Events, func(i, j int) bool { return result.Events[i].LastSeen > result.Events[j].LastSeen })
		return result, nil
	}
	return RemoteResult{}, remoteSyntaxError()
}

func summarizeRemotePod(pod *corev1.Pod) RemotePod {
	// Project selected status fields only. Raw Pod specs can include env values.
	result := RemotePod{instance: pod.Labels[instanceLabel], Name: pod.Name, UID: string(pod.UID), Phase: string(pod.Status.Phase), Total: len(pod.Spec.Containers), Containers: []RemoteContainer{}}
	appendContainer := func(name string, statuses []corev1.ContainerStatus, regular bool) {
		summary := RemoteContainer{Name: name}
		for _, s := range statuses {
			if s.Name != name {
				continue
			}
			summary.Ready, summary.Restarts = s.Ready, s.RestartCount
			if s.State.Waiting != nil {
				summary.Reason = s.State.Waiting.Reason
			} else if s.State.Terminated != nil {
				summary.Reason = s.State.Terminated.Reason
			}
			if regular && s.Ready {
				result.Ready++
			}
			result.Restarts += int64(s.RestartCount)
			break
		}
		result.Containers = append(result.Containers, summary)
	}
	for _, c := range pod.Spec.Containers {
		appendContainer(c.Name, pod.Status.ContainerStatuses, true)
	}
	for _, c := range pod.Spec.InitContainers {
		appendContainer(c.Name, pod.Status.InitContainerStatuses, false)
	}
	for _, c := range pod.Spec.EphemeralContainers {
		appendContainer(c.Name, pod.Status.EphemeralContainerStatuses, false)
	}
	return result
}
