package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const labOrigin = "http://127.0.0.1:18102"

func newLabHandler(t *testing.T) (http.Handler, *terminalLab) {
	t.Helper()
	lab := newTerminalLab()
	t.Cleanup(func() { lab.reap(time.Now().Add(sessionTTL)) })
	return lab.handler("18102", t.TempDir()), lab
}

func postLab(t *testing.T, h http.Handler, action string, data map[string]string, cookie *http.Cookie, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, labOrigin+apiPath+"/demo-terminal/"+action, bytes.NewReader(payload))
	req.Header.Set("Origin", labOrigin)
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != wantStatus {
		t.Fatalf("%s: got HTTP %d, want %d", action, res.Code, wantStatus)
	}
	return res
}

func loginPayload(node, password string) map[string]string {
	return map[string]string{"clusterId": labCluster, "node": node, "username": demoUser, "password": password}
}

func loginNode(t *testing.T, h http.Handler, node, via string, cookie *http.Cookie) (string, *http.Cookie) {
	t.Helper()
	res := postLab(t, h, "login", loginPayload(node, demoPassword), cookie, 200)
	var reply struct{ Session, Node, Via, User string }
	if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Session == "" || reply.Node != node || reply.Via != via || reply.User != demoUser || strings.Contains(res.Body.String(), demoPassword) {
		t.Fatal("login reply did not identify the selected fixture and its session")
	}
	if cookie == nil {
		cookies := res.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
			t.Fatal("expected one private browser cookie")
		}
		cookie = cookies[0]
	}
	return reply.Session, cookie
}

func TestBrowserSessions(t *testing.T) {
	h, lab := newLabHandler(t)
	if res := postLab(t, h, "login", loginPayload("lab-node-a", "wrong"), nil, 401); len(res.Result().Cookies()) != 0 {
		t.Fatal("unexpected owner cookie on failed login")
	}
	a, cookie := loginNode(t, h, "lab-node-a", "relay-sim-a", nil)
	b, _ := loginNode(t, h, "lab-node-b", "relay-sim-b", cookie)
	if a == b {
		t.Fatal("each node must have its own session")
	}
	cmd := func(session, command string, browser *http.Cookie, status int) string {
		return postLab(t, h, "command", map[string]string{"session": session, "command": command}, browser, status).Body.String()
	}
	if !strings.Contains(cmd(a, "hostname", cookie, 200), "lab-node-a") ||
		!strings.Contains(cmd(b, "hostname", cookie, 200), "lab-node-b") ||
		!strings.Contains(cmd(b, "whoami", cookie, 200), demoUser) {
		t.Fatal("command output did not identify the selected node or user")
	}
	cmd(a, "whoami", nil, 403)
	foreignCookie := &http.Cookie{Name: ownerCookie, Value: token()}
	cmd(a, "whoami", foreignCookie, 403)
	postLab(t, h, "logout", map[string]string{"session": a}, foreignCookie, 403)
	cmd(a, "pwd", cookie, 200)
	cmd(a, "help\nuptime", cookie, 400)
	if !strings.Contains(cmd(a, "unsupported", cookie, 200), "help") {
		t.Fatal("unknown command should return a hint from the fixture")
	}
	postLab(t, h, "logout", map[string]string{"session": a}, cookie, 200)
	cmd(a, "whoami", cookie, 410)
	cmd(b, "whoami", cookie, 200)
	lab.reap(time.Now().Add(sessionTTL))
	cmd(b, "whoami", cookie, 410)
}

func TestFixtureSelection(t *testing.T) {
	h, _ := newLabHandler(t)
	postLab(t, h, "login", loginPayload("other-node", demoPassword), nil, 404)
	payload := loginPayload("lab-node-a", demoPassword)
	payload["clusterId"] = "other-cluster"
	postLab(t, h, "login", payload, nil, 404)
	payload = loginPayload("lab-node-a", demoPassword)
	payload["address"] = "unused"
	postLab(t, h, "login", payload, nil, 400)
	ready := fixturePod{name: "one", node: "node", ready: true}
	for _, pods := range [][]fixturePod{
		nil, {{name: "pending", node: "node"}}, {ready, {name: "another", node: "node", ready: true}},
	} {
		if _, ok := selectRelay(labCluster, "node", pods); ok {
			t.Fatal("expected selection to require one ready Pod on that node")
		}
	}
}

func TestHTTPOrigin(t *testing.T) {
	h, _ := newLabHandler(t)
	for _, entry := range []struct{ origin, host string }{
		{"https://outside.invalid", "127.0.0.1:18102"},
		{"http://outside.invalid", "outside.invalid"},
		{"", "127.0.0.1:18102"},
	} {
		r := httptest.NewRequest(http.MethodPost, apiPath+"/demo-terminal/login", nil)
		r.Host = entry.host
		r.Header.Set("Origin", entry.origin)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code != http.StatusForbidden {
			t.Fatalf("unexpected status for origin %q / host %q: %d", entry.origin, entry.host, res.Code)
		}
	}
}
