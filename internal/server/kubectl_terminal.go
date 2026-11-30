package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kubectlterm"
	"github.com/gorilla/websocket"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

// childAPI opens the Kubernetes API of one child cluster.
type childAPI interface {
	ChildAPI(ctx context.Context, clusterID string, readOnly bool) (http.Handler, kube.RemoteTarget, error)
}

// kubectlTerminals serves kubectl command windows on child clusters.
type kubectlTerminals struct {
	operators
	access   childAPI
	kubectl  string
	editor   string
	readOnly bool
	gate     *terminalGate
}

// WithKubectlTerminal enables kubectl command windows. kubectl is the binary
// to run and editor the program it starts for `kubectl edit`, which is this
// executable. Without write, every change to a child is refused. The caller
// must listen on a loopback address when it passes no gateway key and
// requires no login.
func WithKubectlTerminal(access childAPI, kubectl, editor string, write bool, gatewayKey string, operators []string) Option {
	return func(o *options) {
		if access == nil || kubectl == "" || editor == "" || (gatewayKey != "" && len(gatewayKey) < 32) {
			return
		}
		o.kubectl = &kubectlTerminals{operators: newOperators(gatewayKey, operators), access: access, kubectl: kubectl, editor: editor,
			readOnly: !write, gate: newTerminalGate()}
	}
}

func (k *kubectlTerminals) mode() string {
	if k == nil {
		return ""
	}
	if k.readOnly {
		return "readonly"
	}
	return "readwrite"
}

// kubectlBrowser is the page of one session: terminal output as binary
// frames, and requests to edit a document as control messages.
type kubectlBrowser struct {
	*terminalBrowser
	mu      sync.Mutex
	next    int
	pending map[int]chan editReply
}

type editReply struct {
	content string
	save    bool
}

func (b *kubectlBrowser) Write(data []byte) (int, error) {
	return len(data), b.write(websocket.BinaryMessage, data)
}

func (b *kubectlBrowser) Edit(ctx context.Context, title string, content []byte) ([]byte, bool, error) {
	reply := make(chan editReply, 1)
	b.mu.Lock()
	b.next++
	id := b.next
	b.pending[id] = reply
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()
	b.send(map[string]any{"type": "edit", "id": id, "title": title, "content": strings.ToValidUTF8(string(content), "�")})
	select {
	case answer := <-reply:
		return []byte(answer.content), answer.save, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

func (b *kubectlBrowser) answer(id int, content string, save bool) {
	b.mu.Lock()
	reply := b.pending[id]
	b.mu.Unlock()
	if reply != nil {
		select {
		case reply <- editReply{content, save}:
		default:
		}
	}
}

// kubectlTerminal runs one command window. As for node terminals, the
// connection is the session and closing it ends whatever still runs.
func (o options) kubectlTerminal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if o.kubectl == nil {
		http.Error(w, "kubectl 命令窗口未启用", http.StatusForbidden)
		return
	}
	user := o.kubectl.admit(w, r)
	if user == "" {
		return
	}
	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	o.kubectl.serve(r.Context(), &terminalBrowser{conn: conn}, user)
}

func (k *kubectlTerminals) serve(ctx context.Context, page *terminalBrowser, user string) {
	conn := page.conn
	conn.SetReadLimit(4 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(terminalLoginWait))
	var start struct {
		Type      string `json:"type"`
		ClusterID string `json:"clusterId"`
		Cols      int    `json:"cols"`
		Rows      int    `json:"rows"`
	}
	if kind, frame, err := conn.ReadMessage(); err != nil {
		return
	} else if kind != websocket.TextMessage || json.Unmarshal(frame, &start) != nil || start.Type != "start" ||
		len(validation.IsDNS1123Subdomain(start.ClusterID)) != 0 {
		page.finish("error", "invalid", nil)
		return
	}
	if start.Cols <= 0 || start.Rows <= 0 {
		start.Cols, start.Rows = 80, 24
	}
	audit := []any{"user", user, "cluster", start.ClusterID}
	release, code := k.gate.admit(user, "")
	if code != "" {
		slog.Info("kubectl terminal refused", append(audit, "reason", code)...)
		page.finish("error", code, nil)
		return
	}
	defer release()

	lookup, cancel := context.WithTimeout(ctx, 20*time.Second)
	api, target, err := k.access.ChildAPI(lookup, start.ClusterID, k.readOnly)
	cancel()
	if err != nil {
		var status apierrors.APIStatus
		message := map[string]any{}
		if errors.As(err, &status) && !apierrors.IsBadRequest(err) {
			message["message"] = strings.TrimSuffix(status.Status().Message, "。") + "。"
		}
		slog.Info("kubectl terminal unavailable", audit...)
		page.finish("error", "unavailable", message)
		return
	}
	browser := &kubectlBrowser{terminalBrowser: page, pending: map[int]chan editReply{}}
	runner := kubectlterm.Runner{Kubectl: k.kubectl, Editor: k.editor,
		// The command is recorded without the values that can be secrets,
		// and nothing it printed.
		Audit: func(command string, mutating bool, exit int, took time.Duration) {
			slog.Info("kubectl terminal command", append(audit, "command", command, "mutating", mutating, "exit", exit, "ms", took.Milliseconds())...)
		}}
	session, err := runner.Start(api, target.ClusterName, k.readOnly, start.Cols, start.Rows, browser)
	if err != nil {
		slog.Error("kubectl terminal could not start", append(audit, "error", err.Error())...)
		page.finish("error", "unavailable", nil)
		return
	}
	defer session.Close()

	started := time.Now()
	slog.Info("kubectl terminal opened", append(audit, "mode", k.mode())...)
	page.send(map[string]any{"type": "ready", "cluster": target.ClusterName, "mode": k.mode(), "idleSeconds": int(k.gate.idle.Seconds())})

	conn.SetReadLimit(2 << 20) // a saved document arrives in one frame
	_ = conn.SetReadDeadline(time.Now().Add(terminalPongWait))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(terminalPongWait)) })
	var lastInput atomic.Int64
	lastInput.Store(time.Now().UnixNano())
	ended := make(chan string, 2)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go func() { ended <- session.Run(run) }()
	go func() { // browser to session
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				ended <- "browser"
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(terminalPongWait))
			lastInput.Store(time.Now().UnixNano())
			if kind == websocket.BinaryMessage {
				session.Input(data)
				continue
			}
			var control struct {
				Type    string `json:"type"`
				Cols    int    `json:"cols"`
				Rows    int    `json:"rows"`
				ID      int    `json:"id"`
				Content string `json:"content"`
			}
			switch _ = json.Unmarshal(data, &control); control.Type {
			case "resize":
				session.Resize(control.Cols, control.Rows)
			case "edited":
				browser.answer(control.ID, control.Content, true)
			case "edit-cancel":
				browser.answer(control.ID, "", false)
			default:
				ended <- "protocol"
				return
			}
		}
	}()

	ping := time.NewTicker(terminalPingEvery)
	defer ping.Stop()
	lifetime := time.NewTimer(k.gate.lifetime)
	defer lifetime.Stop()
	idle := time.NewTimer(k.gate.idle)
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
			if left := k.gate.idle - time.Since(time.Unix(0, lastInput.Load())); left > 0 {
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
	session.Close()
	// The login that opened the window ended. The session closes with it and
	// may have reported that first.
	if ctx.Err() != nil {
		reason = "signedout"
	}
	switch reason {
	case "exit", "idle", "expired", "signedout":
		page.finish("closed", reason, nil)
	case "protocol":
		page.finish("error", "invalid", nil)
	}
	slog.Info("kubectl terminal closed", append(audit, "reason", reason, "seconds", int(time.Since(started).Seconds()))...)
}
