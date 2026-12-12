package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

const preferencesPath = "/api/preferences"
const preferenceFixture = `{"profiles":{"uid:site-1":{"alias":"海港","note":"appointment","favorite":true}},
 "views":[{"name":"我的站点","filter":{"app":"all","status":"attention","labelQuery":"","favorites":false}}],
 "groups":[{"id":"g1","name":"华东","mode":"labels","ids":[],"labels":"region=east，app=camera"}],
 "rules":[{"name":"推理","scope":"ids","ids":["registration-1"],"labels":"","subscriptions":["prod/video"]}]}`

func preferencesDesk(t *testing.T, c *clientfake.Clientset, parent string, enabled bool) *loginDesk {
	t.Helper()
	return newLoginDesk(t, WithParent(kube.ParentConnection{Name: parent}, "example"), WithExplorer(kube.NewExplorer(c, nil, nil)),
		WithPreferenceSync(enabled, kube.PreferenceStore{Namespace: "demo", Name: "prefs"}, "dashboard.example.com"))
}

func preferenceClient() *clientfake.Clientset {
	return clientfake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "prefs", ResourceVersion: "18", UID: "store"},
		Data:       map[string]string{"other": "not-ours"},
	})
}

func TestPreferencesRequireOptInTrustedSessionAndSameOrigin(t *testing.T) {
	c := preferenceClient()
	unauth := New(config.Config{}, WithExplorer(kube.NewExplorer(c, nil, nil)), WithPreferenceSync(true, kube.PreferenceStore{Namespace: "demo", Name: "prefs"}))
	if r := workspaceGET(unauth, preferencesPath+"?account=admin"); r.Code != 403 {
		t.Fatal(r.Code)
	}
	disabled := preferencesDesk(t, c, "alpha", false)
	ds := with(disabled.signIn())
	if r := disabled.do("GET", "/api/context", "", ds); strings.Contains(r.Body.String(), "preferenceSync") {
		t.Fatal(r.Body)
	}
	for _, method := range []string{"GET", "PUT"} {
		if r := disabled.do(method, preferencesPath, "{}", ds); r.Code != 403 {
			t.Fatal(r.Code)
		}
	}
	desk := preferencesDesk(t, c, "alpha", true)
	session := with(desk.signIn())
	for _, method := range []string{"GET", "PUT"} {
		if r := desk.do(method, preferencesPath, "{}"); r.Code != 401 {
			t.Fatal(r.Code)
		}
		for _, alter := range []func(*http.Request){
			func(req *http.Request) { req.Header.Set("Origin", "https://unexpected.invalid") },
			func(req *http.Request) {
				req.Host = "unknown.invalid"
				req.Header.Set("Origin", "http://unknown.invalid")
			},
			func(req *http.Request) { req.Header.Set("Sec-Fetch-Site", "cross-site") },
		} {
			if r := desk.do(method, preferencesPath, "{}", session, alter); r.Code != 403 {
				t.Fatalf("%s %d", method, r.Code)
			}
		}
	}
	if r := desk.do("PUT", preferencesPath, "{}", session, func(r *http.Request) { r.Header.Del("Origin") }); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r := desk.do("PUT", preferencesPath, "{}", session, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); r.Code != 415 {
		t.Fatal(r.Code)
	}
	if len(c.Actions()) != 0 {
		t.Fatalf("rejected request used cluster API: %v", c.Actions())
	}
}

func TestPreferencesRoundTripAndConflict(t *testing.T) {
	c := preferenceClient()
	desk := preferencesDesk(t, c, "alpha", true)
	session := with(desk.signIn())
	read := func(d *loginDesk, s func(*http.Request)) string {
		t.Helper()
		r := d.do("GET", preferencesPath, "", s)
		var current struct{ Version string }
		if r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(r.Body.Bytes(), &current) != nil || current.Version == "" || strings.Contains(r.Body.String(), "not-ours") {
			t.Fatal(r.Code, r.Body)
		}
		return current.Version
	}
	contextOf := func(d *loginDesk, s func(*http.Request)) string {
		var meta struct {
			Account, PreferenceScope string
			PreferenceSync           bool
		}
		r := d.do("GET", "/api/context", "", s)
		if json.Unmarshal(r.Body.Bytes(), &meta) != nil || meta.Account != loginName || !meta.PreferenceSync || meta.PreferenceScope == "" {
			t.Fatal(r.Body)
		}
		return meta.PreferenceScope
	}
	scope := contextOf(desk, session)
	initial := read(desk, session)
	body := `{"version":"` + initial + `","data":` + preferenceFixture + `}`
	// Another parent with the same origin, account and context name.
	otherParent := clientfake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "prefs", ResourceVersion: "18", UID: "other-store"}})
	otherDesk := preferencesDesk(t, otherParent, "alpha", true)
	otherSession := with(otherDesk.signIn())
	if contextOf(otherDesk, otherSession) == scope {
		t.Fatal("browser scope reused across parents")
	}
	for _, method := range []string{"GET", "PUT"} {
		if r := otherDesk.do(method, preferencesPath, body, otherSession, func(r *http.Request) { r.Header.Set("X-Preference-Scope", scope) }); r.Code != 409 {
			t.Fatalf("stale browser %s: %d", method, r.Code)
		}
	}
	r := desk.do("PUT", preferencesPath, body, session, func(r *http.Request) { r.Header.Set("X-Preference-Scope", scope) })
	if r.Code != 200 || !strings.Contains(r.Body.String(), "appointment") {
		t.Fatalf("PUT %d %s", r.Code, r.Body)
	}
	updated := read(desk, session)
	if updated == initial || !strings.Contains(r.Body.String(), updated) {
		t.Fatal("version did not advance")
	}
	// A fresh server and a new browser session use the same account.
	restarted := preferencesDesk(t, c, "alpha", true)
	sessionB := with(restarted.signIn())
	if contextOf(restarted, sessionB) != scope || read(restarted, sessionB) != updated {
		t.Fatal("identity lost across restart")
	}
	if r := restarted.do("GET", preferencesPath, "", sessionB); !strings.Contains(r.Body.String(), "uid:site-1") || !strings.Contains(r.Body.String(), "registration-1") {
		t.Fatal(r.Body)
	}
	if r := desk.do("PUT", preferencesPath, strings.ReplaceAll(body, "appointment", "old-edit"), session); r.Code != 409 || strings.Contains(r.Body.String(), "appointment") {
		t.Fatal(r.Code, r.Body)
	}
	again := strings.Replace(body, initial, updated, 1)
	if r := desk.do("PUT", preferencesPath, again, session); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	other := preferencesDesk(t, c, "beta", true)
	alt := with(other.signIn())
	if contextOf(other, alt) == scope || read(other, alt) == updated {
		t.Fatal("workspace identity reused")
	}
	if r := other.do("GET", preferencesPath+"?scope="+scope, "", alt); strings.Contains(r.Body.String(), "appointment") || !strings.Contains(r.Body.String(), `"views":[]`) {
		t.Fatal(r.Body)
	}
	if r := other.do("PUT", preferencesPath, again, alt); r.Code != 409 {
		t.Fatal("accepted another workspace's version", r.Code)
	}
	writes := 0
	for _, action := range c.Actions() {
		if action.Matches("get", "configmaps") {
			continue
		}
		if !action.Matches("patch", "configmaps") || action.GetNamespace() != "demo" {
			t.Fatal(action)
		}
		p := action.(clienttesting.PatchAction)
		var change map[string]map[string]string
		if p.GetName() != "prefs" || json.Unmarshal(p.GetPatch(), &change) != nil || len(change["data"]) != 1 || change["metadata"]["resourceVersion"] != "18" {
			t.Fatalf("unexpected patch %s", p.GetPatch())
		}
		writes++
	}
	if writes != 1 {
		t.Fatalf("expected one patch, got %d", writes)
	}
}

func TestPreferencesRejectUnsupportedOrMalformedContentBeforeStorage(t *testing.T) {
	c := preferenceClient()
	d := preferencesDesk(t, c, "alpha", true)
	s := with(d.signIn())
	valid := `{"version":"before","data":` + preferenceFixture + `}`
	for _, body := range []string{
		"{}", "null", valid + "{}",
		strings.Replace(valid, `"version":`, `"account":"someone","version":`, 1),
		strings.Replace(valid, `"views":`, `"history":["private"],"views":`, 1),
		strings.Replace(valid, `"note":`, `"password":"private","note":`, 1),
		strings.Replace(valid, `"filter":{`, `"filter":{"token":"private",`, 1),
		strings.Replace(valid, "uid:site-1", "site-1", 1),
		strings.Replace(valid, "appointment", strings.Repeat("x", 501), 1),
		strings.Replace(valid, "attention", "invalid", 1),
		strings.Replace(valid, "region=east，app=camera", "region=east,region=west", 1),
		strings.Replace(valid, "prod/video", "video", 1),
		strings.Replace(valid, `"groups":[`, `"groups":[{"id":"g2","name":"华东","mode":"ids","ids":["other"],"labels":""},`, 1),
		strings.Replace(valid, `"ids":["registration-1"]`, `"ids":[]`, 1),
	} {
		r := d.do("PUT", preferencesPath, body, s)
		if r.Code != 400 || strings.Contains(r.Body.String(), "private") {
			t.Fatalf("%s: %d %s", body, r.Code, r.Body)
		}
	}
	if r := d.do("PUT", preferencesPath, strings.Repeat(" ", (512<<10)+1), s); r.Code != 413 {
		t.Fatal(r.Code)
	}
	if len(c.Actions()) != 0 {
		t.Fatal("invalid requests reached cluster")
	}
}

func TestPreferencesDoNotEchoStorageErrors(t *testing.T) {
	c := preferenceClient()
	d := preferencesDesk(t, c, "alpha", true)
	s := with(d.signIn())
	c.PrependReactor("get", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "prefs", errors.New("private notes"))
	})
	r := d.do("GET", preferencesPath, "", s)
	if r.Code != 403 || strings.Contains(r.Body.String(), "private") {
		t.Fatal(r.Code, r.Body)
	}
}

func TestPreferenceContextMarksUnavailableStore(t *testing.T) {
	desk := preferencesDesk(t, clientfake.NewSimpleClientset(), "alpha", true)
	res := desk.do("GET", "/api/context", "", with(desk.signIn()))
	var payload struct {
		PreferenceUnavailable bool
		PreferenceScope       string
	}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &payload) != nil || !payload.PreferenceUnavailable || payload.PreferenceScope != "" {
		t.Fatalf("missing store should not look like local-only mode: %s", res.Body)
	}
}
