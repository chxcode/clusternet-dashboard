package kube

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type remoteReadFunc func(RemoteQuery) ([]byte, error)

func (fn remoteReadFunc) Read(_ context.Context, _, _ string, q RemoteQuery) ([]byte, error) {
	return fn(q)
}

func TestRemoteCommandGrammar(t *testing.T) {
	for _, tc := range []struct {
		s string
		q RemoteQuery
	}{
		{"kubectl -n shop get pods", RemoteQuery{Resource: "pods"}},
		{"kubectl get pod/a-1", RemoteQuery{Resource: "pods", Name: "a-1"}},
		{"kubectl get po a-2 --namespace=shop", RemoteQuery{Resource: "pods", Name: "a-2"}},
		{"kubectl get events -n shop", RemoteQuery{Resource: "events"}},
		{"kubectl logs pod/shop.a --previous -c sidecar --tail=42", RemoteQuery{Resource: "pods", Name: "shop.a", Container: "sidecar", TailLines: 42, Log: true, Previous: true}},
		{"kubectl logs checkout", RemoteQuery{Resource: "pods", Name: "checkout", TailLines: 200, Log: true}},
	} {
		q, err := parseRemoteCommand("shop", tc.s)
		if err != nil || q != tc.q {
			t.Errorf("%s = %+v, %v; want %+v", tc.s, q, err, tc.q)
		}
	}
}

func TestRemoteCommandRejectsOutsideScopeBeforeRequest(t *testing.T) {
	for _, s := range []string{
		"kubectl get secrets", "kubectl get pods --all-namespaces", "kubectl get pods -A",
		"kubectl get pods -n finance", "kubectl -n shop get pods --namespace=shop",
		"kubectl get pods -o yaml", "kubectl get pods --raw /api/v1/secrets", "kubectl get pods --server=https://local",
		"kubectl get pods/../secrets", "kubectl get pod/", "kubectl get pod/x another",
		"kubectl logs deploy/cart", "kubectl logs pod/a;id", "kubectl get pods\nget events",
		"kubectl logs a --tail=-1", "kubectl logs a --tail=501", "kubectl logs a --tail", "kubectl logs a --follow",
		"kubectl get events | cat", "kubectl exec app -- sh", "kubectl delete pod app", "kubectl get pods --previous",
		"kubectl logs pod/a -c foo --container bar", "kubectl logs pod/a --previous=true", "kubectl logs //a",
		"kubectl logs a --tail=1 --tail=2", "kubectl get pod --kubeconfig", "kubectl get pod a=b",
	} {
		_, err := RunRemoteCommand(context.Background(), remoteReadFunc(func(q RemoteQuery) ([]byte, error) {
			t.Fatalf("unexpected read for command %q: %+v", s, q)
			return nil, nil
		}), "cluster", "shop", s)
		if !apierrors.IsBadRequest(err) {
			t.Errorf("%q: expected bad request, got %v", s, err)
		}
	}
}

const diagnosticPodJSON = `{"metadata":{"name":"web","uid":"pod-01","namespace":"shop","labels":{"app.kubernetes.io/instance":"checkout"}},"spec":{"containers":[{"name":"web","env":[{"name":"INTERNAL","value":"PRIVATE-VALUE"}]},{"name":"sidecar"}],"initContainers":[{"name":"init"}]},"status":{"phase":"Running","containerStatuses":[{"name":"web","restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}}},{"name":"sidecar","ready":true}]}}`

func TestRemoteReleasePodsProjectAndFilterChildData(t *testing.T) {
	moved := strings.Replace(diagnosticPodJSON, `"shop"`, `"elsewhere"`, 1)
	unlabelled := strings.Replace(diagnosticPodJSON, "checkout", "somewhere", 1)
	child := remoteReadFunc(func(q RemoteQuery) ([]byte, error) {
		if q.Resource != "pods" || q.Name != "" || q.LabelSelector != "app.kubernetes.io/instance=checkout" {
			t.Fatalf("unexpected release query: %+v", q)
		}
		return []byte(`{"metadata":{"continue":"another-page"},"items":[` + diagnosticPodJSON + "," + moved + "," + unlabelled + "]}"), nil
	})
	got, err := RemoteReleasePods(context.Background(), child, "cluster", "shop", "checkout")
	if err != nil || got.Kind != "pods" || !got.Truncated || len(got.Pods) != 1 {
		t.Fatalf("release pods: %+v %v", got, err)
	}
	pod := got.Pods[0]
	if pod.Ready != 1 || pod.Total != 2 || pod.Restarts != 4 || len(pod.Containers) != 3 || pod.Containers[0].Reason != "CrashLoopBackOff" {
		t.Fatalf("pod summary: %+v", pod)
	}
	body, _ := json.Marshal(got)
	if strings.Contains(string(body), "PRIVATE-VALUE") || strings.Contains(string(body), "checkout") {
		t.Fatalf("raw metadata/spec exposed in response: %s", body)
	}
}

const diagnosticEventJSON = `{"metadata":{"namespace":"shop","name":"event-1"},"type":"Warning","reason":"BackOff","message":"container is backing off","involvedObject":{"kind":"Pod","name":"web","uid":"pod-01"},"series":{"count":3,"lastObservedTime":"2025-01-01T10:00:00.000000Z"}}`

func TestRemotePodEventsMatchUIDNameAndInstance(t *testing.T) {
	otherUID := strings.Replace(diagnosticEventJSON, "pod-01", "old-pod", 1)
	otherName := strings.Replace(diagnosticEventJSON, `"web"`, `"another"`, 1)
	calls := 0
	child := remoteReadFunc(func(q RemoteQuery) ([]byte, error) {
		calls++
		if calls == 1 && q == (RemoteQuery{Resource: "pods", Name: "web"}) {
			return []byte(diagnosticPodJSON), nil
		}
		clauses := strings.Split(q.FieldSelector, ",")
		slices.Sort(clauses)
		if calls != 2 || q.Resource != "events" || !slices.Equal(clauses, []string{"involvedObject.kind=Pod", "involvedObject.name=web", "involvedObject.uid=pod-01"}) {
			t.Fatalf("unexpected event query: %+v", q)
		}
		return []byte(`{"items":[` + otherUID + "," + diagnosticEventJSON + "," + otherName + "]}"), nil
	})
	result, err := RemotePodEvents(context.Background(), child, "cluster", "shop", "web", "pod-01", "checkout")
	if err != nil || len(result.Events) != 1 || result.Events[0].Count != 3 || result.Events[0].Object != "Pod/web" || !strings.HasPrefix(result.Events[0].LastSeen, "2025") {
		t.Fatalf("events: %+v %v", result, err)
	}
}

func TestRemoteSelectedPodLogsRespectReleaseAndRecreation(t *testing.T) {
	for _, tc := range []struct {
		name, label, lastPod string
		wantCalls            int
		wantConflict         bool
	}{
		{"same incarnation", "checkout", diagnosticPodJSON, 3, false},
		{"different release", "other", diagnosticPodJSON, 1, true},
		{"recreated during fetch", "checkout", strings.Replace(diagnosticPodJSON, "pod-01", "pod-02", 1), 3, true},
		{"release label changed", "checkout", strings.Replace(diagnosticPodJSON, "checkout", "other", 1), 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			child := remoteReadFunc(func(q RemoteQuery) ([]byte, error) {
				calls++
				if calls == 2 {
					if q != (RemoteQuery{Resource: "pods", Name: "web", Container: "sidecar", TailLines: 20, Log: true, Previous: true}) {
						t.Fatalf("log query: %+v", q)
					}
					return []byte("selected logs"), nil
				}
				if q.Resource != "pods" || q.Name != "web" || q.Log {
					t.Fatalf("identity check: %+v", q)
				}
				if calls == 1 {
					return []byte(diagnosticPodJSON), nil
				}
				return []byte(tc.lastPod), nil
			})
			got, err := RemotePodLogs(context.Background(), child, "cluster", "shop", "web", "pod-01", "sidecar", 20, true, tc.label)
			if calls != tc.wantCalls || apierrors.IsConflict(err) != tc.wantConflict || (tc.wantConflict && got.Logs != "") ||
				(!tc.wantConflict && (err != nil || got.Logs != "selected logs")) {
				t.Fatalf("calls=%d got %+v err=%v", calls, got, err)
			}
		})
	}
}

func TestRemoteCommandErrorsAndLimits(t *testing.T) {
	denied := apierrors.NewUnauthorized("for test")
	_, err := RunRemoteCommand(context.Background(), remoteReadFunc(func(RemoteQuery) ([]byte, error) { return nil, denied }), "cluster", "shop", "kubectl get pods")
	if !apierrors.IsUnauthorized(err) {
		t.Fatalf("unexpected proxy error: %v", err)
	}
	_, err = RunRemoteCommand(context.Background(), remoteReadFunc(func(RemoteQuery) ([]byte, error) { return []byte(`{}`), nil }), "cluster", "shop", "kubectl get pods")
	if !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("expected bad upstream response: %v", err)
	}
	result, err := RunRemoteCommand(context.Background(), remoteReadFunc(func(q RemoteQuery) ([]byte, error) {
		return []byte(strings.Repeat("a", remoteLogLimit+30)), nil
	}), "cluster", "shop", "kubectl logs web")
	if err != nil || len(result.Logs) != remoteLogLimit || !result.Truncated {
		t.Fatalf("oversized logs: %d, truncated=%t err=%v", len(result.Logs), result.Truncated, err)
	}
}

func TestRemoteListCapsResultsWhenChildIgnoresLimit(t *testing.T) {
	pods := strings.Repeat(diagnosticPodJSON+",", remoteListLimit) + diagnosticPodJSON
	res, err := RunRemoteCommand(t.Context(), remoteReadFunc(func(RemoteQuery) ([]byte, error) {
		return []byte(`{"items":[` + pods + `]}`), nil
	}), "child", "shop", "kubectl get pods")
	if err != nil || len(res.Pods) != remoteListLimit || !res.Truncated {
		t.Fatalf("list cap: len=%d truncated=%t err=%v", len(res.Pods), res.Truncated, err)
	}
}
