package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/remotessh"
	"github.com/gorilla/websocket"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	terminalLoginWait  = 15 * time.Second // for the browser's login frame
	terminalDialWait   = 25 * time.Second // registration, Pod lookup, port forward and SSH handshake
	terminalWriteWait  = 10 * time.Second
	terminalPingEvery  = 20 * time.Second
	terminalPongWait   = 50 * time.Second
	terminalInputLimit = 64 << 10
)

// nodeAccess reaches child nodes through the parent cluster.
type nodeAccess interface {
	Nodes(ctx context.Context, clusterID string) ([]kube.ChildNode, error)
	DialNode(ctx context.Context, clusterID, node string) (net.Conn, kube.JumpPod, error)
}

// operators decides who may use a terminal feature. With a gateway key only
// listed gateway identities may. Without one, the account that signed in to
// the dashboard is the operator. Without either the dashboard is a local tool
// and only loopback requests are served.
type operators struct {
	gatewayKey string
	allowed    map[string]bool
}

func newOperators(gatewayKey string, names []string) operators {
	allowed := make(map[string]bool, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			allowed[name] = true
		}
	}
	return operators{gatewayKey: gatewayKey, allowed: allowed}
}

// nodeTerminals serves SSH terminals on the nodes of child clusters.
type nodeTerminals struct {
	operators
	access nodeAccess
	gate   *terminalGate
}

// WithNodeTerminal enables node terminals. The caller must listen on a
// loopback address when it passes no gateway key and requires no login.
func WithNodeTerminal(access nodeAccess, gatewayKey string, operators []string) Option {
	return func(o *options) {
		if access == nil || (gatewayKey != "" && len(gatewayKey) < 32) {
			return
		}
		o.nodes = &nodeTerminals{operators: newOperators(gatewayKey, operators), access: access, gate: newTerminalGate()}
	}
}

// operator identifies who is asking, or explains the refusal.
func (n operators) operator(r *http.Request) (user string, status int, reason string) {
	// Browsers state the page origin on a POST and on a WebSocket handshake,
	// and the same-origin policy does not cover the latter.
	if r.Header.Get("Origin") == "" || !sameOrigin(r) {
		return "", http.StatusForbidden, "仅允许同源请求"
	}
	if n.gatewayKey != "" {
		if user = gatewayUser(r, n.gatewayKey); user == "" {
			return "", http.StatusUnauthorized, "请通过已认证的网关访问"
		}
		if !n.allowed[user] {
			return "", http.StatusForbidden, "当前账号不在这项功能的允许名单中"
		}
		return user, 0, ""
	}
	if user = account(r); user != "" {
		return user, 0, ""
	}
	// The Host check keeps another site from reaching a local dashboard, and
	// the operator's kubeconfig behind it, through DNS rebinding.
	if host := strings.ToLower((&url.URL{Host: r.Host}).Hostname()); host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return "", http.StatusForbidden, "未配置认证网关时，只接受本机回环地址的访问"
	}
	return "local", 0, ""
}

// admit answers a refused request itself and returns "" for it.
func (n operators) admit(w http.ResponseWriter, r *http.Request) string {
	user, status, reason := n.operator(r)
	if status != 0 {
		http.Error(w, reason, status)
	}
	return user
}

func (o options) nodeOperator(w http.ResponseWriter, r *http.Request) string {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if o.nodes == nil {
		http.Error(w, "节点终端未启用", http.StatusForbidden)
		return ""
	}
	return o.nodes.admit(w, r)
}

// clusterNodes lists the nodes of one child and whether a terminal can reach them.
func (o options) clusterNodes(w http.ResponseWriter, r *http.Request) {
	user := o.nodeOperator(w, r)
	if user == "" {
		return
	}
	if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var req struct {
		ClusterID string `json:"clusterId"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		http.Error(w, "无效的节点请求", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	nodes, err := o.nodes.access.Nodes(ctx, req.ClusterID)
	if !apierrors.IsBadRequest(err) {
		slog.Info("node terminal directory", "user", user, "cluster", req.ClusterID, "success", err == nil)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(map[string]any{"nodes": nodes})(w, r)
}

// terminalGate bounds what the dashboard relays to nodes: the number of open
// shells and the passwords one operator may try against one node.
type terminalGate struct {
	idle          time.Duration // without keyboard input
	lifetime      time.Duration
	maxTotal      int
	maxPerUser    int
	maxFailures   int
	failureWindow time.Duration

	mu       sync.Mutex
	total    int
	open     map[string]int
	failures map[string][]time.Time
}

func newTerminalGate() *terminalGate {
	return &terminalGate{
		idle: 15 * time.Minute, lifetime: 8 * time.Hour, maxTotal: 32, maxPerUser: 4, maxFailures: 5, failureWindow: 10 * time.Minute,
		open: map[string]int{}, failures: map[string][]time.Time{},
	}
}

// admit reserves a session slot. The caller must run release exactly once.
func (g *terminalGate) admit(user, target string) (release func(), code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recent := g.failures[target][:0]
	for _, at := range g.failures[target] {
		if time.Since(at) < g.failureWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) == 0 {
		delete(g.failures, target)
	} else {
		g.failures[target] = recent
	}
	if len(recent) >= g.maxFailures {
		return nil, "throttled"
	}
	if g.total >= g.maxTotal || g.open[user] >= g.maxPerUser {
		return nil, "busy"
	}
	g.total++
	g.open[user]++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.total--
		if g.open[user]--; g.open[user] == 0 {
			delete(g.open, user)
		}
	}, ""
}

func (g *terminalGate) rejected(target string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failures[target] = append(g.failures[target], time.Now())
}

var terminalMessages = map[string]string{
	"invalid":     "登录请求无效，请检查节点、用户名和密码后重试。",
	"busy":        "网页终端会话数已达上限，请先退出不再使用的会话。",
	"throttled":   "该节点连续认证失败次数过多，请稍后再试。",
	"auth":        "认证失败：用户名或密码不正确，或该账号需要其他登录方式。",
	"method":      "该节点没有对此账号开放密码登录，无法在网页内登录。",
	"unreachable": "已找到可转发的 Pod，但没能连上该节点的 SSH 端口。请确认节点的 SSH 服务在运行，且子集群代理通道正常。",
	"unavailable": "暂时无法访问该子集群。",
	"shell":       "已通过认证，但节点没有提供交互式终端。",
	"idle":        "会话长时间没有操作，已过期。",
	"signedout":   "看台登录已退出或过期，会话已结束。",
	"expired":     "会话已达到最长时长，请重新登录。",
	"lost":        "与节点的连接已断开。",
}

// terminalBrowser serializes writes to one browser connection.
type terminalBrowser struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (b *terminalBrowser) write(kind int, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.conn.SetWriteDeadline(time.Now().Add(terminalWriteWait))
	return b.conn.WriteMessage(kind, data)
}

func (b *terminalBrowser) send(message map[string]any) {
	if data, err := json.Marshal(message); err == nil {
		_ = b.write(websocket.TextMessage, data)
	}
}

// finish reports the outcome and completes the closing handshake.
func (b *terminalBrowser) finish(kind, code string, extra map[string]any) {
	message := map[string]any{"type": kind, "message": terminalMessages[code]}
	if kind == "error" {
		message["code"] = code
	} else {
		message["reason"] = code
	}
	for key, value := range extra {
		message[key] = value
	}
	b.send(message)
	_ = b.write(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
}

// The origin is also checked by nodeTerminals.operator before the upgrade.
var terminalUpgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second, ReadBufferSize: 4 << 10, WriteBufferSize: 16 << 10,
	CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") != "" && sameOrigin(r) },
}

// nodeTerminal relays one interactive shell between a browser and a node. The
// connection is the session: its operator, cluster and node are fixed by the
// handshake and the first frame, and closing it from either side ends the shell.
func (o options) nodeTerminal(w http.ResponseWriter, r *http.Request) {
	user := o.nodeOperator(w, r)
	if user == "" {
		return
	}
	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has answered the request.
	}
	defer conn.Close()
	o.nodes.serve(r.Context(), &terminalBrowser{conn: conn}, user)
}

func (n *nodeTerminals) serve(ctx context.Context, browser *terminalBrowser, user string) {
	conn := browser.conn
	conn.SetReadLimit(4 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(terminalLoginWait))
	kind, frame, err := conn.ReadMessage()
	if err != nil {
		return
	}
	var login struct {
		Type      string `json:"type"`
		ClusterID string `json:"clusterId"`
		Node      string `json:"node"`
		Username  string `json:"username"`
		Password  string `json:"password"`
		Cols      int    `json:"cols"`
		Rows      int    `json:"rows"`
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	decoder.DisallowUnknownFields()
	valid := kind == websocket.TextMessage && decoder.Decode(&login) == nil && errors.Is(decoder.Decode(&struct{}{}), io.EOF)
	clear(frame)
	// The password lives in this frame of the stack until the SSH handshake
	// returns. It is never logged, stored on the session or echoed back.
	password := login.Password
	login.Password = ""
	if !valid || login.Type != "login" || !remotessh.ValidUser(login.Username) || password == "" || len(password) > 256 ||
		len(validation.IsDNS1123Subdomain(login.Node)) != 0 || len(validation.IsDNS1123Subdomain(login.ClusterID)) != 0 {
		browser.finish("error", "invalid", nil)
		return
	}
	if login.Cols <= 0 || login.Rows <= 0 {
		login.Cols, login.Rows = 80, 24
	}
	audit := []any{"user", user, "cluster", login.ClusterID, "node", login.Node}

	target := user + "\x00" + login.ClusterID + "\x00" + login.Node
	release, code := n.gate.admit(user, target)
	if code != "" {
		slog.Info("node terminal refused", append(audit, "reason", code)...)
		browser.finish("error", code, nil)
		return
	}
	defer release()

	var jump kube.JumpPod
	dialCtx, cancel := context.WithTimeout(ctx, terminalDialWait)
	session, err := remotessh.Open(dialCtx, func(ctx context.Context) (net.Conn, error) {
		forwarded, pod, err := n.access.DialNode(ctx, login.ClusterID, login.Node)
		jump = pod
		return forwarded, err
	}, login.Username, password, login.Cols, login.Rows)
	cancel()
	password = ""
	if err != nil {
		code, message, cause := loginFailure(err)
		if code == string(remotessh.Auth) {
			n.gate.rejected(target)
		}
		// The login name is omitted for failed logins: a password typed into
		// the wrong field must not reach the log.
		attrs := append(audit, "reason", code)
		if jump.Name != "" {
			attrs = append(attrs, "via", jump.String())
		}
		if cause != "" {
			attrs = append(attrs, "cause", cause)
		}
		slog.Info("node terminal login failed", attrs...)
		browser.finish("error", code, message)
		return
	}
	defer session.Close()

	started := time.Now()
	audit = append(audit, "login", login.Username, "via", jump.String())
	slog.Info("node terminal opened", append(audit, "hostKey", session.HostKeyFingerprint())...)
	browser.send(map[string]any{
		"type": "ready", "node": login.Node, "user": login.Username, "hostKey": session.HostKeyFingerprint(),
		"via": jump.String(), "idleSeconds": int(n.gate.idle.Seconds()),
	})
	reason := n.relay(ctx, browser, session)
	// Commands and terminal content are not recorded here.
	slog.Info("node terminal closed", append(audit, "reason", reason, "seconds", int(time.Since(started).Seconds()))...)
}

// loginFailure maps a failed login to what the browser is told and what the
// server log may add. Upstream error text stays out of the browser.
func loginFailure(err error) (code string, message map[string]any, cause string) {
	var failure *remotessh.Error
	if !errors.As(err, &failure) {
		return string(remotessh.Unreachable), nil, ""
	}
	var forward *kube.ForwardError
	var status apierrors.APIStatus
	switch {
	case failure.Reason != remotessh.Unreachable:
		return string(failure.Reason), nil, ""
	case errors.As(failure.Cause, &forward):
		return string(remotessh.Unreachable), nil, forward.Detail
	case apierrors.IsBadRequest(failure.Cause):
		return "invalid", nil, ""
	case errors.As(failure.Cause, &status):
		// An offline child, a missing deployer credential, or the kind of
		// Pod the node lacks. These come from the dashboard's own requests to
		// the parent, which carry no child token that could be quoted back.
		return "unavailable", map[string]any{"message": strings.TrimSuffix(status.Status().Message, "。") + "。"}, ""
	}
	return string(remotessh.Unreachable), nil, truncate(failure.Cause.Error(), 240)
}

func truncate(text string, limit int) string {
	if len(text) > limit {
		return strings.ToValidUTF8(text[:limit], "") + "…"
	}
	return text
}

// relay copies terminal data until either side ends and returns the reason.
func (n *nodeTerminals) relay(ctx context.Context, browser *terminalBrowser, session *remotessh.Session) string {
	conn := browser.conn
	conn.SetReadLimit(terminalInputLimit)
	_ = conn.SetReadDeadline(time.Now().Add(terminalPongWait))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(terminalPongWait)) })

	var lastInput atomic.Int64
	lastInput.Store(time.Now().UnixNano())
	ended := make(chan string, 2)
	go func() { // node to browser
		buf := make([]byte, 16<<10)
		for {
			count, err := session.Read(buf)
			if count > 0 && browser.write(websocket.BinaryMessage, buf[:count]) != nil {
				ended <- "browser"
				return
			}
			if err != nil {
				ended <- "exit"
				return
			}
		}
	}()
	go func() { // browser to node
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				ended <- "browser"
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(terminalPongWait))
			if kind == websocket.BinaryMessage {
				lastInput.Store(time.Now().UnixNano())
				// A failed write means the shell is going away. The other
				// direction reports the exit once the remaining output is out.
				_, _ = session.Write(data)
				continue
			}
			var control struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &control) != nil || control.Type != "resize" {
				ended <- "protocol"
				return
			}
			_ = session.Resize(control.Cols, control.Rows)
		}
	}()

	ping := time.NewTicker(terminalPingEvery)
	defer ping.Stop()
	lifetime := time.NewTimer(n.gate.lifetime)
	defer lifetime.Stop()
	idle := time.NewTimer(n.gate.idle)
	defer idle.Stop()
	reason := ""
	for reason == "" {
		select {
		case reason = <-ended:
		case <-ctx.Done():
			reason = "signedout"
		case <-lifetime.C:
			reason = "expired"
		case <-idle.C:
			if left := n.gate.idle - time.Since(time.Unix(0, lastInput.Load())); left > 0 {
				idle.Reset(left)
			} else {
				reason = "idle"
			}
		case <-ping.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(terminalWriteWait)) != nil {
				reason = "browser"
			}
		}
	}

	switch reason {
	case "exit":
		code := -1
		select {
		case <-session.Exited():
			code = session.ExitCode()
		case <-time.After(2 * time.Second):
		}
		if code < 0 {
			reason = "lost"
			browser.finish("closed", reason, nil)
		} else {
			browser.finish("closed", reason, map[string]any{"exitCode": code})
		}
	case "idle", "expired", "signedout":
		browser.finish("closed", reason, nil)
	case "protocol":
		browser.finish("error", "invalid", nil)
	}
	return reason
}
