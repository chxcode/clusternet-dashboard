package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube/kubetest"
	"github.com/gorilla/websocket"
	clienttesting "k8s.io/client-go/testing"
)

const (
	loginName     = "admin"
	loginPassword = "correct horse battery"
	loginOrigin   = "http://dashboard.example.com"
)

// loginDesk is a dashboard behind the login, with the built page next to it.
type loginDesk struct {
	t       *testing.T
	handler http.Handler
	login   *login
}

func newLoginDesk(t *testing.T, extra ...Option) *loginDesk {
	t.Helper()
	static := t.TempDir()
	page := `<script>window.base = "%BASE_PATH%"; window.login = "%LOGIN_STATE%";</script>`
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	desk := &loginDesk{t: t}
	desk.handler = New(config.Config{BasePath: "/console", Port: "8080", StaticDir: static},
		append([]Option{WithLogin(loginName, loginPassword)}, append(extra, func(o *options) { desk.login = o.login })...)...)
	return desk
}

// do sends what a browser on the dashboard's own page would send.
func (d *loginDesk) do(method, path, body string, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	d.t.Helper()
	req := httptest.NewRequest(method, loginOrigin+"/console"+path, strings.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("Origin", loginOrigin)
		req.Header.Set("Content-Type", "application/json")
	}
	for _, change := range edit {
		change(req)
	}
	res := httptest.NewRecorder()
	d.handler.ServeHTTP(res, req)
	return res
}

func credentials(name, password string) string {
	body, _ := json.Marshal(map[string]string{"username": name, "password": password})
	return string(body)
}

func with(cookie *http.Cookie) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value}) }
}

func from(address string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = address + ":40000" }
}

// signIn returns the session cookie of a successful login.
func (d *loginDesk) signIn(edit ...func(*http.Request)) *http.Cookie {
	d.t.Helper()
	res := d.do(http.MethodPost, "/api/login", credentials(loginName, loginPassword), edit...)
	cookies := res.Result().Cookies()
	if res.Code != http.StatusNoContent || len(cookies) != 1 || cookies[0].Value == "" {
		d.t.Fatalf("login answered %d %s with cookies %v", res.Code, res.Body.String(), cookies)
	}
	return cookies[0]
}

func TestLoginClosesEveryAPIAndLeavesThePageOpen(t *testing.T) {
	desk := newLoginDesk(t)
	for _, target := range []struct{ method, path string }{
		{"GET", "/api/context"}, {"GET", "/api/clusters"}, {"GET", "/api/helmreleases"}, {"GET", "/api/diagnostics"},
		{"GET", "/api/remote-diagnostics/ssh"}, {"GET", "/api/remote-diagnostics/kubectl"},
		{"POST", "/api/remote-diagnostics/nodes"}, {"POST", "/api/remote-diagnostics/command"},
		{"PATCH", "/api/clusters/ns/name/labels"}, {"DELETE", "/api/helmreleases/ns/name"}, {"DELETE", "/api/registrations/name"},
		{"POST", "/api/helmcharts/ns/name/deployments"}, {"POST", "/api/native-workloads/ns/name/apply"},
		// Not routes today. A route added later is closed from its first day.
		{"GET", "/api/not-a-route"}, {"GET", "/api/context/"}, {"GET", "/api/health/detail"}, {"GET", "/api/login/extra"},
	} {
		res := desk.do(target.method, target.path, `{}`)
		if res.Code != http.StatusUnauthorized || res.Header().Get(loginHeader) != "required" || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s without a login answered %d %v", target.method, target.path, res.Code, res.Header())
		}
	}
	if res := desk.do("GET", "/api/health", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "ok") {
		t.Fatalf("the health probe answered %d", res.Code)
	}
	// The page loads for anyone, and learns that it has to ask for a login.
	for _, path := range []string{"/", "/clusters", "/index.html"} {
		res := desk.do("GET", path, "")
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `window.login = "required"`) ||
			!strings.Contains(res.Body.String(), `window.base = "/console"`) || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("page %s answered %d %q %v", path, res.Code, res.Body.String(), res.Header())
		}
	}
	session := desk.signIn()
	if res := desk.do("GET", "/", "", with(session)); !strings.Contains(res.Body.String(), `window.login = ""`) {
		t.Fatalf("page of a signed-in visitor: %q", res.Body.String())
	}
	var workspace map[string]any
	if res := desk.do("GET", "/api/context", "", with(session)); res.Code != http.StatusOK ||
		json.Unmarshal(res.Body.Bytes(), &workspace) != nil || workspace["account"] != loginName {
		t.Fatalf("context of a signed-in visitor: %d %s", res.Code, res.Body.String())
	}
	if res := desk.do("GET", "/api/clusters", "", with(session)); res.Code != http.StatusOK {
		t.Fatalf("clusters of a signed-in visitor answered %d", res.Code)
	}
}

func TestDashboardWithoutLoginIsUnchanged(t *testing.T) {
	static := t.TempDir()
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte(`window.login = "%LOGIN_STATE%";`), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := New(config.Config{BasePath: "/console", StaticDir: static})
	if res := workspaceGET(handler, "/console/"); !strings.Contains(res.Body.String(), `window.login = ""`) || res.Header().Get("Cache-Control") != "" {
		t.Fatalf("page: %q %v", res.Body.String(), res.Header())
	}
	if res := workspaceGET(handler, "/console/api/context"); res.Code != http.StatusOK || strings.Contains(res.Body.String(), "account") {
		t.Fatalf("context: %d %s", res.Code, res.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, loginOrigin+"/console/api/login", strings.NewReader(credentials(loginName, loginPassword)))
	req.Header.Set("Origin", loginOrigin)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound || len(res.Result().Cookies()) != 0 {
		t.Fatalf("login without an account answered %d", res.Code)
	}
}

func TestLoginSessionLifecycle(t *testing.T) {
	desk := newLoginDesk(t)
	client := 0
	for name, body := range map[string]string{
		"wrong password":    credentials(loginName, "correct horse battery!"),
		"wrong name":        credentials("root", loginPassword),
		"swapped":           credentials(loginPassword, loginName),
		"empty password":    credentials(loginName, ""),
		"empty":             credentials("", ""),
		"password as array": `{"username":"admin","password":["correct horse battery"]}`,
	} {
		client++
		res := desk.do(http.MethodPost, "/api/login", body, from("198.51.100."+strconv.Itoa(client)))
		if (res.Code != http.StatusUnauthorized && res.Code != http.StatusBadRequest) || len(res.Result().Cookies()) != 0 {
			t.Errorf("%s: answered %d with cookies %v", name, res.Code, res.Result().Cookies())
		}
		if strings.Contains(res.Body.String(), "correct horse") {
			t.Errorf("%s: the answer quotes the request: %s", name, res.Body.String())
		}
	}

	session := desk.signIn()
	if session.Name != "clusternet_dashboard_session_8080" || session.Path != "/console" || !session.HttpOnly || session.Secure ||
		session.SameSite != http.SameSiteLaxMode || session.MaxAge != 12*60*60 || len(session.Value) < 40 {
		t.Fatalf("session cookie %+v", session)
	}
	behindTLS := desk.signIn(func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	if !behindTLS.Secure || behindTLS.Value == session.Value {
		t.Fatalf("cookie behind a TLS proxy %+v", behindTLS)
	}

	// Only the value the server issued is a session.
	for name, value := range map[string]string{
		"empty": "", "made up": strings.Repeat("A", 43), "truncated": session.Value[:len(session.Value)-1], "extended": session.Value + "A",
	} {
		forged := &http.Cookie{Name: session.Name, Value: value}
		if res := desk.do("GET", "/api/context", "", with(forged)); res.Code != http.StatusUnauthorized {
			t.Errorf("%s cookie answered %d", name, res.Code)
		}
	}
	if res := desk.do("GET", "/api/context", "", with(&http.Cookie{Name: "clusternet_dashboard_session", Value: session.Value})); res.Code != http.StatusUnauthorized {
		t.Errorf("the cookie of another port answered %d", res.Code)
	}

	// Signing out ends that session and no other.
	res := desk.do(http.MethodPost, "/api/logout", "", with(session))
	cleared := res.Result().Cookies()
	if res.Code != http.StatusNoContent || len(cleared) != 1 || cleared[0].Name != session.Name || cleared[0].Value != "" || cleared[0].MaxAge >= 0 || cleared[0].Path != "/console" {
		t.Fatalf("logout answered %d %v", res.Code, cleared)
	}
	if res := desk.do("GET", "/api/context", "", with(session)); res.Code != http.StatusUnauthorized {
		t.Fatalf("a signed-out session answered %d", res.Code)
	}
	if res := desk.do("GET", "/api/context", "", with(behindTLS)); res.Code != http.StatusOK {
		t.Fatalf("the other session answered %d", res.Code)
	}
	// Signing in again replaces the session that asked.
	renewed := desk.signIn(with(behindTLS))
	if res := desk.do("GET", "/api/context", "", with(behindTLS)); res.Code != http.StatusUnauthorized {
		t.Fatalf("the replaced session answered %d", res.Code)
	}
	if res := desk.do(http.MethodPost, "/api/logout", ""); res.Code != http.StatusNoContent {
		t.Fatalf("logout without a session answered %d", res.Code)
	}
	if res := desk.do("GET", "/api/context", "", with(renewed)); res.Code != http.StatusOK {
		t.Fatalf("a logout without a cookie ended a session: %d", res.Code)
	}

	// A session ends on its own, and the store does not grow without bound.
	desk.login.lifetime = 60 * time.Millisecond
	short := desk.signIn()
	if res := desk.do("GET", "/api/context", "", with(short)); res.Code != http.StatusOK {
		t.Fatalf("a fresh session answered %d", res.Code)
	}
	time.Sleep(120 * time.Millisecond)
	if res := desk.do("GET", "/api/context", "", with(short)); res.Code != http.StatusUnauthorized || res.Header().Get(loginHeader) != "required" {
		t.Fatalf("an expired session answered %d", res.Code)
	}
	desk.login.lifetime, desk.login.maxSessions = time.Hour, 3
	first := desk.signIn()
	for range 3 {
		time.Sleep(2 * time.Millisecond)
		desk.signIn()
	}
	desk.login.mu.Lock()
	open := len(desk.login.sessions)
	desk.login.mu.Unlock()
	if res := desk.do("GET", "/api/context", "", with(first)); open != 3 || res.Code != http.StatusUnauthorized {
		t.Fatalf("%d sessions are open and the oldest answered %d", open, res.Code)
	}
}

func TestLoginRefusesOtherSitesAndThrottlesGuesses(t *testing.T) {
	desk := newLoginDesk(t)
	valid := credentials(loginName, loginPassword)
	for name, tc := range map[string]struct {
		edit   func(*http.Request)
		body   string
		status int
	}{
		"other site":       {func(r *http.Request) { r.Header.Set("Origin", "https://attacker.invalid") }, valid, 403},
		"no origin":        {func(r *http.Request) { r.Header.Del("Origin") }, valid, 403},
		"cross-site fetch": {func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, valid, 403},
		"form post":        {func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, valid, 415},
		"unknown field":    {func(*http.Request) {}, `{"username":"admin","password":"correct horse battery","remember":true}`, 400},
		"two documents":    {func(*http.Request) {}, valid + valid, 400},
		"oversized":        {func(*http.Request) {}, credentials(loginName, strings.Repeat("x", 5000)), 400},
		"logout, other site": {func(r *http.Request) {
			r.URL.Path = "/console/api/logout"
			r.Header.Set("Origin", "https://attacker.invalid")
		}, "", 403},
	} {
		res := desk.do(http.MethodPost, "/api/login", tc.body, tc.edit)
		if res.Code != tc.status || len(res.Result().Cookies()) != 0 {
			t.Errorf("%s: answered %d with cookies %v", name, res.Code, res.Result().Cookies())
		}
	}
	// A GET is not a login: it gets the page, like any other address.
	if res := desk.do(http.MethodGet, "/api/login", ""); len(res.Result().Cookies()) != 0 || !strings.Contains(res.Body.String(), `window.login = "required"`) {
		t.Errorf("GET login answered %d %q", res.Code, res.Body.String())
	}
	// None of the refusals above counted against the client.
	desk.signIn()

	// Five wrong passwords close the door to that client, also for the right
	// one, and to nobody else.
	wrong := credentials(loginName, "not the password")
	for try := range 5 {
		if res := desk.do(http.MethodPost, "/api/login", wrong, from("203.0.113.9")); res.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password %d answered %d", try+1, res.Code)
		}
	}
	res := desk.do(http.MethodPost, "/api/login", valid, from("203.0.113.9"))
	if res.Code != http.StatusTooManyRequests || res.Header().Get("Retry-After") == "" || len(res.Result().Cookies()) != 0 {
		t.Fatalf("the sixth try answered %d %v", res.Code, res.Header())
	}
	desk.signIn(from("203.0.113.10"))
	// The door opens again once the failures are old enough.
	desk.login.failureWindow = 80 * time.Millisecond
	time.Sleep(120 * time.Millisecond)
	desk.signIn(from("203.0.113.9"))
	desk.login.failureWindow = 10 * time.Minute

	// A successful login forgives earlier mistakes.
	for range 4 {
		desk.do(http.MethodPost, "/api/login", wrong, from("203.0.113.20"))
	}
	desk.signIn(from("203.0.113.20"))
	for try := range 5 {
		if res := desk.do(http.MethodPost, "/api/login", wrong, from("203.0.113.20")); res.Code != http.StatusUnauthorized {
			t.Fatalf("after a success, wrong password %d answered %d", try+1, res.Code)
		}
	}

	// Guesses sent at the same moment share the same allowance.
	var group sync.WaitGroup
	var mu sync.Mutex
	answers := map[int]int{}
	for range 40 {
		group.Add(1)
		go func() {
			defer group.Done()
			res := desk.do(http.MethodPost, "/api/login", wrong, from("203.0.113.30"))
			mu.Lock()
			answers[res.Code]++
			mu.Unlock()
		}()
	}
	group.Wait()
	if answers[http.StatusUnauthorized] != 5 || answers[http.StatusTooManyRequests] != 35 {
		t.Fatalf("parallel guesses answered %v", answers)
	}
}

func TestCheckLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		username, password string
		ok                 bool
	}{
		"usable":               {"admin", "s3cret-pw", true},
		"unicode":              {"运维", "八个字的密码也可以", true},
		"password with spaces": {"ops", "four words are fine", true},
		"no password":          {"admin", "", false},
		"no username":          {"", "s3cret-pw", false},
		"short password":       {"admin", "1234567", false},
		"line break":           {"admin", "s3cret-pw\n", false},
		"name with space":      {"ad min", "s3cret-pw", false},
		"long name":            {strings.Repeat("a", 65), "s3cret-pw", false},
		"long password":        {"admin", strings.Repeat("p", 257), false},
	} {
		err := CheckLogin(tc.username, tc.password)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && tc.password != "" && strings.Contains(err.Error(), tc.password) {
			t.Errorf("%s: the error quotes the password", name)
		}
	}
	// An account that fails the check closes the dashboard instead of opening it.
	for _, account := range [][2]string{{"admin", "short"}, {"admin", ""}, {"", "s3cret-pw"}} {
		handler := New(config.Config{BasePath: "/console"}, WithLogin(account[0], account[1]))
		if res := workspaceGET(handler, "/console/api/context"); res.Code != http.StatusUnauthorized {
			t.Errorf("%q: context answered %d", account, res.Code)
		}
		req := httptest.NewRequest(http.MethodPost, loginOrigin+"/console/api/login", strings.NewReader(credentials(account[0], account[1])))
		req.Header.Set("Origin", loginOrigin)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized || len(res.Result().Cookies()) != 0 {
			t.Errorf("%q: login answered %d", account, res.Code)
		}
	}
}

// Behind the login, the account that signed in is the operator of the
// terminal features: on any host name, and for as long as it stays signed in.
func TestLoginIdentifiesTheTerminalOperator(t *testing.T) {
	var gate *login
	lab := newTerminalLab(t, "", WithLogin(loginName, loginPassword), func(o *options) { gate = o.login })
	log := captureLog(t)
	valid := `{"clusterId":"` + kubetest.ClusterID + `"}`
	public := http.Header{"Host": {"dashboard.example.com"}, "Origin": {loginOrigin}}
	if res := lab.post("nodes", public, valid); res.Code != http.StatusUnauthorized || res.Header().Get(loginHeader) != "required" {
		t.Fatalf("directory without a login answered %d", res.Code)
	}
	if conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, lab.headers("")); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("handshake without a login answered %v, %v", res, err)
	}
	if lab.child.Lists() != 0 {
		t.Fatal("a request without a login reached the child cluster")
	}

	signIn := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/login", strings.NewReader(credentials(loginName, loginPassword)))
	signIn.Header.Set("Origin", lab.server.URL)
	signIn.Header.Set("Content-Type", "application/json")
	answer := httptest.NewRecorder()
	lab.handler.ServeHTTP(answer, signIn)
	if answer.Code != http.StatusNoContent {
		t.Fatalf("login answered %d", answer.Code)
	}
	session := answer.Result().Cookies()[0]
	cookie := session.Name + "=" + session.Value

	public.Set("Cookie", cookie)
	if res := lab.post("nodes", public, valid); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"name":"edge-a"`) {
		t.Fatalf("directory of the signed-in account answered %d %s", res.Code, res.Body.String())
	}
	// The login does not replace the origin check of the terminal.
	foreign := public.Clone()
	foreign.Set("Origin", "https://attacker.invalid")
	if res := lab.post("nodes", foreign, valid); res.Code != http.StatusForbidden {
		t.Fatalf("directory for another site answered %d", res.Code)
	}

	headers := lab.headers("")
	headers.Set("Cookie", cookie)
	conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers)
	if err != nil {
		t.Fatalf("handshake: %v (%v)", err, res)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	client := &terminalClient{t: t, conn: conn}
	if err := conn.WriteJSON(loginFrame("edge-a", "ubuntu", terminalPassword)); err != nil {
		t.Fatal(err)
	}
	if ready := client.control(); ready["type"] != "ready" {
		t.Fatalf("node login answered %v", ready)
	}
	client.until("$ ")
	if out := client.run("hostname"); !strings.Contains(out, "\r\nedge-a\r\n") {
		t.Fatalf("hostname printed %q", out)
	}
	if !strings.Contains(log.String(), `msg="node terminal opened" user=`+loginName+` cluster=`) {
		t.Fatalf("audit log:\n%s", log.String())
	}

	// Signing out closes the terminal that the login opened.
	signOut := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/logout", nil)
	signOut.Header.Set("Origin", lab.server.URL)
	signOut.Header.Set("Cookie", cookie)
	answer = httptest.NewRecorder()
	lab.handler.ServeHTTP(answer, signOut)
	if answer.Code != http.StatusNoContent {
		t.Fatalf("logout answered %d", answer.Code)
	}
	if closed := client.control(); closed["type"] != "closed" || closed["reason"] != "signedout" || closed["message"] == "" {
		t.Fatalf("the terminal of a signed-out account answered %v", closed)
	}
	client.ended()
	eventually(t, "the node session was released", lab.idle)

	// So does the end of the login itself.
	gate.lifetime = 700 * time.Millisecond
	signIn = httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/login", strings.NewReader(credentials(loginName, loginPassword)))
	signIn.Header.Set("Origin", lab.server.URL)
	signIn.Header.Set("Content-Type", "application/json")
	answer = httptest.NewRecorder()
	lab.handler.ServeHTTP(answer, signIn)
	session = answer.Result().Cookies()[0]
	headers.Set("Cookie", session.Name+"="+session.Value)
	conn, res, err = websocket.DefaultDialer.Dial(lab.endpoint, headers)
	if err != nil {
		t.Fatalf("handshake: %v (%v)", err, res)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	client = &terminalClient{t: t, conn: conn}
	if err := conn.WriteJSON(loginFrame("edge-b", "ubuntu", terminalPassword)); err != nil {
		t.Fatal(err)
	}
	if ready := client.control(); ready["type"] != "ready" {
		t.Fatalf("node login answered %v", ready)
	}
	if closed := client.control(); closed["type"] != "closed" || closed["reason"] != "signedout" {
		t.Fatalf("the terminal of an expired login answered %v", closed)
	}
	eventually(t, "the node session was released", lab.idle)
}

func TestLoginIdentifiesTheKubectlOperatorAndEndsItsWindow(t *testing.T) {
	lab := newKubectlLab(t, true, "", WithLogin(loginName, loginPassword))
	log := captureLog(t)
	if conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, lab.headers("")); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("handshake without a login answered %v, %v", res, err)
	}
	signIn := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/login", strings.NewReader(credentials(loginName, loginPassword)))
	signIn.Header.Set("Origin", lab.server.URL)
	signIn.Header.Set("Content-Type", "application/json")
	answer := httptest.NewRecorder()
	lab.handler.ServeHTTP(answer, signIn)
	session := answer.Result().Cookies()[0]
	headers := lab.headers("")
	headers.Set("Cookie", session.Name+"="+session.Value)
	conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers)
	if err != nil {
		t.Fatalf("handshake: %v (%v)", err, res)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	client := &terminalClient{t: t, conn: conn}
	if err := conn.WriteJSON(map[string]any{"type": "start", "clusterId": kubetest.ClusterID, "cols": 120, "rows": 30}); err != nil {
		t.Fatal(err)
	}
	if ready := client.control(); ready["type"] != "ready" || ready["mode"] != "readwrite" {
		t.Fatalf("window answered %v", ready)
	}
	client.until("$ ")
	// A command that is still running ends with the login too.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("kubectl logs "+appConfig+"\r")); err != nil {
		t.Fatal(err)
	}
	client.until("following")
	if !strings.Contains(log.String(), `msg="kubectl terminal opened" user=`+loginName+` cluster=`) {
		t.Fatalf("audit log:\n%s", log.String())
	}

	signOut := httptest.NewRequest(http.MethodPost, lab.server.URL+"/console/api/logout", nil)
	signOut.Header.Set("Origin", lab.server.URL)
	signOut.Header.Set("Cookie", session.Name+"="+session.Value)
	lab.handler.ServeHTTP(httptest.NewRecorder(), signOut)
	if closed := client.control(); closed["type"] != "closed" || closed["reason"] != "signedout" {
		t.Fatalf("the window of a signed-out account answered %v", closed)
	}
	eventually(t, "the window was released", lab.released)
	if conn, res, err := websocket.DefaultDialer.Dial(lab.endpoint, headers); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("handshake with a signed-out session answered %v, %v", res, err)
	}
}

// A dashboard on a NodePort is opened by the address of a node, which no host
// list can name ahead. Its signed-in visitors may write there; a name still
// has to be listed, and without the login an address is refused as before.
func TestSignedInWritesAcceptANodeAddress(t *testing.T) {
	patched := func(client interface{ Actions() []clienttesting.Action }) bool {
		for _, action := range client.Actions() {
			if action.GetVerb() == "patch" {
				return true
			}
		}
		return false
	}
	at := func(host, origin string) func(*http.Request) {
		return func(r *http.Request) { r.Host = host; r.Header.Set("Origin", origin) }
	}
	for _, tc := range []struct {
		name, host, origin string
		signedIn           bool
		want               int
	}{
		{"IPv4 node address", "10.20.30.40:30080", "http://10.20.30.40:30080", true, 200},
		{"IPv6 node address", "[fd00::10]:30080", "http://[fd00::10]:30080", true, 200},
		{"listed name", "listed.example.test", "https://listed.example.test", true, 200},
		{"unlisted name", "dashboard.example.com:30080", "http://dashboard.example.com:30080", true, 403},
		{"name that looks like an address", "10.20.30.40.example.com", "http://10.20.30.40.example.com", true, 403},
		{"another site", "10.20.30.40:30080", "http://elsewhere.example", true, 403},
		{"another port of the node", "10.20.30.40:30080", "http://10.20.30.40:8080", true, 403},
		{"not signed in", "10.20.30.40:30080", "http://10.20.30.40:30080", false, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, explorer := labelsFixture()
			desk := newLoginDesk(t, WithExplorer(explorer), WithLabelEditing(true, "listed.example.test"))
			edit := []func(*http.Request){at(tc.host, tc.origin)}
			if tc.signedIn {
				edit = append(edit, with(desk.signIn()))
			}
			res := desk.do("PATCH", "/api/clusters/test/edge/labels", labelChanges, edit...)
			if res.Code != tc.want || patched(client) != (tc.want == 200) {
				t.Fatalf("answered %d %s, labels patched: %v", res.Code, res.Body.String(), patched(client))
			}
		})
	}

	// Without the login nobody says who is asking: an address is no entry.
	client, explorer := labelsFixture()
	open := New(config.Config{BasePath: "/dash"}, WithExplorer(explorer), WithLabelEditing(true))
	if res := requestLabels(open, labelChanges, "10.20.30.40:30080", "http://10.20.30.40:30080"); res.Code != 403 || patched(client) {
		t.Fatalf("a dashboard without login answered an address with %d", res.Code)
	}
}
