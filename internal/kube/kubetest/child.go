// Package kubetest is an in-process stand-in for a parent cluster with one
// registered child, for unit tests. It serves the Hub's direct socket proxy
// over TLS: node and Pod lists, and SPDY port forwards that behave like a
// node's container runtime. It is only linked into test binaries.
package kubetest

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

const (
	ClusterID     = "11111111-2222-4333-8444-555555555555"
	Namespace     = "clusternet-edge"
	ParentToken   = "fixture-parent-token"
	DeployerToken = "fixture.deployer-token_0123456789"
)

// Child describes the child cluster. Set fields before Start.
type Child struct {
	Nodes []corev1.Node
	Pods  []corev1.Pod
	// SSH maps a node to the address of its SSH service. A forward to a
	// host-network Pod of that node connects there, and is refused otherwise.
	SSH map[string]string
	// PageSize splits Pod lists into pages, like a large cluster does.
	PageSize int
	// Offline registers the child as not ready. NoDeployer omits its Secret.
	Offline, NoDeployer bool
	// RefuseForward makes the proxy answer the upgrade with an RBAC error
	// that quotes the presented token, as the parent API does.
	RefuseForward bool
	// ConfigMaps is a small writable store, keyed "namespace/name".
	ConfigMaps map[string]map[string]string

	mu       sync.Mutex
	lists    int
	forwards []string
	requests []string
	version  int
}

func Node(name, address string, ready bool) corev1.Node {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{
		Addresses:  []corev1.NodeAddress{{Type: corev1.NodeHostName, Address: name}, {Type: corev1.NodeInternalIP, Address: address}},
		Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}},
	}}
}

func Pod(namespace, name, node string, hostNetwork bool, phase corev1.PodPhase) corev1.Pod {
	return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: corev1.PodSpec{NodeName: node, HostNetwork: hostNetwork}, Status: corev1.PodStatus{Phase: phase}}
}

// Forwards lists "namespace/pod:port" of every port forward that was opened.
func (c *Child) Forwards() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.forwards...)
}

// Requests lists "METHOD path" of everything that reached the child's API.
func (c *Child) Requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.requests...)
}

// ConfigMap returns the stored data of one ConfigMap, or nil.
func (c *Child) ConfigMap(key string) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if data, ok := c.ConfigMaps[key]; ok {
		copied := map[string]string{}
		for k, v := range data {
			copied[k] = v
		}
		return copied
	}
	return nil
}

// Lists counts the node and Pod list requests that reached the child.
func (c *Child) Lists() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists
}

// Start serves the parent API and returns clients that are connected to it.
func (c *Child) Start(t testing.TB) (*rest.Config, *kube.Explorer) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(c.serve))
	t.Cleanup(server.Close)
	config := &rest.Config{Host: server.URL, BearerToken: ParentToken, TLSClientConfig: rest.TLSClientConfig{
		CAData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}),
	}}

	const idLabel = "clusters.clusternet.io/cluster-id"
	cluster := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "clusters.clusternet.io/v1beta1", "kind": "ManagedCluster",
		"metadata": map[string]any{"name": "edge", "namespace": Namespace, "labels": map[string]any{idLabel: ClusterID}},
		"spec":     map[string]any{"clusterId": ClusterID},
		"status":   map[string]any{"useSocket": true, "readyz": !c.Offline, "apiserverURL": "https://child.invalid:6443"},
	}}
	gvr := schema.GroupVersionResource{Group: "clusters.clusternet.io", Version: "v1beta1", Resource: "managedclusters"}
	dynamic := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "ManagedClusterList"}, cluster)
	var objects []runtime.Object
	if !c.NoDeployer {
		objects = append(objects, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: "child-cluster-deployer"},
			Data: map[string][]byte{"token": []byte(DeployerToken), "ca.crt": []byte("unused")}})
	}
	return config, kube.NewExplorer(k8sfake.NewSimpleClientset(objects...), nil, dynamic)
}

func (c *Child) serve(w http.ResponseWriter, r *http.Request) {
	const prefix = "/apis/proxies.clusternet.io/v1alpha1/sockets/" + ClusterID + "/proxy/direct/"
	presented := r.Header.Get("Impersonate-Extra-Clusternet-Token")
	forward := strings.HasSuffix(r.URL.Path, "/portforward")
	if r.Header.Get("Authorization") != "Bearer "+ParentToken || r.Header.Get("Impersonate-User") != "clusternet" ||
		presented != DeployerToken || (forward && c.RefuseForward) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"kind":"Status","status":"Failure","code":403,"message":"userextras.authentication.k8s.io \"%s\" is forbidden"}`, presented)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	c.mu.Lock()
	c.requests = append(c.requests, r.Method+" /"+path)
	c.mu.Unlock()
	switch parts := strings.Split(path, "/"); {
	case r.Method == http.MethodGet && path == "api/v1/nodes":
		c.count()
		writeJSON(w, corev1.NodeList{TypeMeta: metav1.TypeMeta{Kind: "NodeList", APIVersion: "v1"}, Items: c.Nodes})
	case r.Method == http.MethodGet && path == "api/v1/pods":
		c.count()
		c.listPods(w, r)
	case r.Method == http.MethodPost && len(parts) == 7 && parts[2] == "namespaces" && parts[4] == "pods" && parts[6] == "portforward":
		for _, pod := range c.Pods {
			if pod.Namespace == parts[3] && pod.Name == parts[5] && pod.Status.Phase == corev1.PodRunning {
				c.forward(w, r, pod)
				return
			}
		}
		http.NotFound(w, r)
	case len(parts) >= 5 && parts[2] == "namespaces" && parts[4] == "configmaps":
		c.configMaps(w, r, parts[3], strings.Join(parts[5:], "/"))
	case r.Method == http.MethodGet && path == "api":
		writeJSON(w, metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}})
	case r.Method == http.MethodGet && path == "apis":
		writeJSON(w, metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"}, Groups: []metav1.APIGroup{}})
	case r.Method == http.MethodGet && path == "api/v1":
		all := metav1.Verbs{"create", "delete", "get", "list", "patch", "update", "watch"}
		writeJSON(w, metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"}, GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "configmaps", SingularName: "configmap", Namespaced: true, Kind: "ConfigMap", Verbs: all, ShortNames: []string{"cm"}},
			{Name: "pods", SingularName: "pod", Namespaced: true, Kind: "Pod", Verbs: all, ShortNames: []string{"po"}},
			{Name: "nodes", SingularName: "node", Kind: "Node", Verbs: all, ShortNames: []string{"no"}},
		}})
	case r.Method == http.MethodGet && path == "version":
		writeJSON(w, map[string]string{"major": "1", "minor": "26", "gitVersion": "v1.26.10+test"})
	case r.Method == http.MethodGet && path == "openapi/v2":
		// An empty protobuf document: no schema, so clients skip validation.
		w.Header().Set("Content-Type", "application/com.github.proto-openapi.spec.v2.v1.0+protobuf")
	case r.Method == http.MethodGet && path == "echo":
		writeJSON(w, map[string]any{"headers": r.Header, "query": r.URL.RawQuery})
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"the test child does not serve this path"}`)
	}
}

func (c *Child) configMaps(w http.ResponseWriter, r *http.Request, namespace, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	object := func(key string) corev1.ConfigMap {
		ns, n, _ := strings.Cut(key, "/")
		return corev1.ConfigMap{TypeMeta: metav1.TypeMeta{Kind: "ConfigMap", APIVersion: "v1"},
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: n, ResourceVersion: strconv.Itoa(1000 + c.version), UID: "uid-" + types.UID(n)}, Data: c.ConfigMaps[key]}
	}
	key := namespace + "/" + name
	_, found := c.ConfigMaps[key]
	notFound := func() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"configmaps \"%s\" not found","details":{"name":"%s","kind":"configmaps"}}`, name, name)
	}
	switch {
	case name == "" && r.Method == http.MethodGet:
		list := corev1.ConfigMapList{TypeMeta: metav1.TypeMeta{Kind: "ConfigMapList", APIVersion: "v1"}}
		// kubectl waits for a deletion by listing the one name it removed.
		only, selected := strings.CutPrefix(r.URL.Query().Get("fieldSelector"), "metadata.name=")
		for stored := range c.ConfigMaps {
			if strings.HasPrefix(stored, namespace+"/") && (!selected || stored == namespace+"/"+only) {
				list.Items = append(list.Items, object(stored))
			}
		}
		slices.SortFunc(list.Items, func(a, b corev1.ConfigMap) int { return strings.Compare(a.Name, b.Name) })
		writeJSON(w, list)
	case !found:
		notFound()
	case r.Method == http.MethodGet:
		writeJSON(w, object(key))
	case r.Method == http.MethodDelete:
		delete(c.ConfigMaps, key)
		writeJSON(w, metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Success", Details: &metav1.StatusDetails{Name: name, Kind: "configmaps"}})
	case r.Method == http.MethodPut || r.Method == http.MethodPatch:
		var change corev1.ConfigMap
		if json.NewDecoder(r.Body).Decode(&change) != nil {
			http.Error(w, "invalid object", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPut {
			c.ConfigMaps[key] = change.Data
		} else {
			for k, v := range change.Data {
				c.ConfigMaps[key][k] = v
			}
		}
		c.version++
		writeJSON(w, object(key))
	default:
		http.Error(w, "unsupported", http.StatusMethodNotAllowed)
	}
}

func (c *Child) count() {
	c.mu.Lock()
	c.lists++
	c.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (c *Child) listPods(w http.ResponseWriter, r *http.Request) {
	var matched []corev1.Pod
	for _, pod := range c.Pods {
		keep := true
		for _, term := range strings.Split(r.URL.Query().Get("fieldSelector"), ",") {
			switch key, value, _ := strings.Cut(term, "="); key {
			case "":
			case "spec.nodeName":
				keep = keep && pod.Spec.NodeName == value
			case "status.phase":
				keep = keep && string(pod.Status.Phase) == value
			default:
				http.Error(w, "unsupported field selector", http.StatusBadRequest)
				return
			}
		}
		if keep {
			matched = append(matched, pod)
		}
	}
	start, _ := strconv.Atoi(r.URL.Query().Get("continue"))
	list := corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}}
	if end := start + c.PageSize; c.PageSize > 0 && end < len(matched) {
		list.Items, list.Continue = matched[start:end], strconv.Itoa(end)
	} else if start <= len(matched) {
		list.Items = matched[start:]
	}
	writeJSON(w, list)
}

// forward does what the API server and the node's runtime do for a port
// forward: it connects to the requested port inside the Pod's network
// namespace, which is the node's own only for a host-network Pod.
func (c *Child) forward(w http.ResponseWriter, r *http.Request, pod corev1.Pod) {
	if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	streams := make(chan httpstream.Stream, 4)
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, _ <-chan struct{}) error {
		streams <- stream
		return nil
	})
	if conn == nil {
		return
	}
	defer conn.Close()
	var failures, data httpstream.Stream
	for failures == nil || data == nil {
		select {
		case stream := <-streams:
			if stream.Headers().Get(corev1.StreamType) == corev1.StreamTypeError {
				failures = stream
			} else {
				data = stream
			}
		case <-conn.CloseChan():
			return
		case <-time.After(5 * time.Second):
			return
		}
	}
	port := data.Headers().Get(corev1.PortHeader)
	c.mu.Lock()
	c.forwards = append(c.forwards, pod.Namespace+"/"+pod.Name+":"+port)
	address := c.SSH[pod.Spec.NodeName]
	c.mu.Unlock()

	var backend net.Conn
	err := fmt.Errorf("dial tcp4 127.0.0.1:%s: connect: connection refused", port)
	if pod.Spec.HostNetwork && address != "" {
		backend, err = net.Dial("tcp", address)
	}
	if err != nil {
		fmt.Fprintf(failures, "error forwarding port %s to pod %s: failed to connect to localhost:%s inside namespace: %v", port, pod.Name, port, err)
		_ = failures.Close()
		_ = data.Reset()
		<-conn.CloseChan()
		return
	}
	defer backend.Close()
	go func() {
		_, _ = io.Copy(backend, data)
		_ = backend.Close()
	}()
	go func() {
		_, _ = io.Copy(data, backend)
		_ = data.Close()
	}()
	<-conn.CloseChan()
}
