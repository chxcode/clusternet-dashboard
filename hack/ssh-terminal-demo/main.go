// The local demo serves the dashboard UI and a synthetic SSH lab in one process.
// Its backend is a separate module from the dashboard binary and Helm chart.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	basePath    = "/clusternet"
	apiPath     = basePath + "/api"
	labCluster  = "11111111-2222-4333-8444-555555555555"
	ownerCookie = "ssh_lab_browser"
	sessionTTL  = 5 * time.Minute
	maxSessions = 24
)

type fixturePod struct {
	name, node string
	ready      bool
}

// This fixture represents node-local relay Pod selection, including a pending replica.
// No Pod name, SSH host or destination address is accepted from the browser.
var fixturePods = []fixturePod{
	{name: "relay-sim-a-pending", node: "lab-node-a"},
	{name: "relay-sim-a", node: "lab-node-a", ready: true},
	{name: "relay-sim-b", node: "lab-node-b", ready: true},
}

func selectRelay(cluster, node string, pods []fixturePod) (fixturePod, bool) {
	var selected fixturePod
	if cluster != labCluster {
		return selected, false
	}
	for _, pod := range pods {
		if pod.node != node || !pod.ready {
			continue
		}
		if selected.name != "" {
			return fixturePod{}, false
		}
		selected = pod
	}
	return selected, selected.name != ""
}

type browserSession struct {
	owner    string
	client   *demoSSH
	lastUsed time.Time
}

type terminalLab struct {
	mu       sync.Mutex
	sessions map[string]browserSession
	logins   chan struct{}
}

func newTerminalLab() *terminalLab {
	return &terminalLab{sessions: make(map[string]browserSession), logins: make(chan struct{}, 4)}
}

func token() string {
	var value [32]byte
	rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}

func jsonReply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, message string) {
	jsonReply(w, status, map[string]string{"error": message})
}

func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "请求需要使用 JSON")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, http.StatusBadRequest, "无效的模拟请求")
		return false
	}
	return true
}

func owner(r *http.Request) string {
	c, err := r.Cookie(ownerCookie)
	if err != nil || len(c.Value) != 43 {
		return ""
	}
	return c.Value
}

func ensureOwner(w http.ResponseWriter, r *http.Request) string {
	if browser := owner(r); browser != "" {
		return browser
	}
	browser := token()
	http.SetCookie(w, &http.Cookie{Name: ownerCookie, Value: browser, Path: basePath + "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return browser
}

func (lab *terminalLab) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClusterID                string `json:"clusterId"`
		Node, Username, Password string
	}
	if !decode(w, r, &req) {
		return
	}
	pod, ok := selectRelay(req.ClusterID, req.Node, fixturePods)
	if !ok {
		fail(w, 404, "没有找到该模拟节点的唯一就绪转发 Pod")
		return
	}
	select {
	case lab.logins <- struct{}{}:
		defer func() { <-lab.logins }()
	default:
		fail(w, 429, "同时登录过多，请稍后重试")
		return
	}
	client, err := openDemoSSH(pod.node, req.Username, req.Password)
	if err != nil {
		if errors.Is(err, errDemoLogin) {
			fail(w, http.StatusUnauthorized, "模拟账号或密码错误，登录失败")
		} else {
			fail(w, http.StatusServiceUnavailable, "模拟节点暂时不可用")
		}
		return
	}
	browser := ensureOwner(w, r)
	id := token()
	lab.mu.Lock()
	if len(lab.sessions) >= maxSessions {
		lab.mu.Unlock()
		client.Close()
		fail(w, 429, "模拟会话已满，请退出旧会话后重试")
		return
	}
	lab.sessions[id] = browserSession{owner: browser, client: client, lastUsed: time.Now()}
	lab.mu.Unlock()
	jsonReply(w, 200, map[string]string{"session": id, "node": pod.node, "via": pod.name, "user": req.Username})
}

// A session is bound to both the browser and one immutable, simulated node.
func (lab *terminalLab) session(w http.ResponseWriter, r *http.Request, id string, logout bool) *demoSSH {
	lab.mu.Lock()
	s, ok := lab.sessions[id]
	if !ok {
		lab.mu.Unlock()
		fail(w, 410, "会话已结束，请重新登录")
		return nil
	}
	if s.owner != owner(r) {
		lab.mu.Unlock()
		fail(w, 403, "会话属于其他浏览器")
		return nil
	}
	expired := time.Since(s.lastUsed) >= sessionTTL
	if logout || expired {
		delete(lab.sessions, id)
	} else {
		s.lastUsed = time.Now()
		lab.sessions[id] = s
	}
	lab.mu.Unlock()
	if expired {
		s.client.Close()
		fail(w, 410, "会话已过期，请重新登录")
		return nil
	}
	return s.client
}

func (lab *terminalLab) command(w http.ResponseWriter, r *http.Request) {
	var req struct{ Session, Command string }
	if !decode(w, r, &req) {
		return
	}
	client := lab.session(w, r, req.Session, false)
	if client == nil {
		return
	}
	output, err := client.Run(req.Command)
	switch {
	case err == nil, errors.Is(err, errDemoCommand):
		jsonReply(w, http.StatusOK, map[string]string{"output": output})
	case errors.Is(err, errInvalidInput):
		fail(w, http.StatusBadRequest, "请输入一行有效的模拟命令")
	case errors.Is(err, errDemoClosed):
		lab.mu.Lock()
		delete(lab.sessions, req.Session)
		lab.mu.Unlock()
		client.Close()
		fail(w, http.StatusGone, "会话已结束，请重新登录")
	default:
		fail(w, http.StatusServiceUnavailable, "模拟节点暂时不可用")
	}
}

func (lab *terminalLab) logout(w http.ResponseWriter, r *http.Request) {
	var req struct{ Session string }
	if !decode(w, r, &req) {
		return
	}
	client := lab.session(w, r, req.Session, true)
	if client == nil {
		return
	}
	client.Close()
	jsonReply(w, 200, struct{}{})
}

func (lab *terminalLab) reap(now time.Time) {
	var idle []*demoSSH
	lab.mu.Lock()
	for id, s := range lab.sessions {
		if now.Sub(s.lastUsed) >= sessionTTL {
			delete(lab.sessions, id)
			idle = append(idle, s.client)
		}
	}
	lab.mu.Unlock()
	for _, client := range idle {
		client.Close()
	}
}

func (lab *terminalLab) handler(port, dist string) http.Handler {
	mux := http.NewServeMux()
	start := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, basePath+"/clusters", http.StatusFound)
	}
	mux.HandleFunc("GET /{$}", start)
	mux.HandleFunc("GET "+basePath+"/{$}", start)
	mux.HandleFunc("GET "+basePath+"/clusters", func(w http.ResponseWriter, r *http.Request) {
		index, err := os.ReadFile(filepath.Join(dist, "index.html"))
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "请先构建看台前端")
			return
		}
		ensureOwner(w, r)
		body := strings.ReplaceAll(string(index), "%BASE_PATH%", basePath)
		body = strings.ReplaceAll(body, `="./assets/`, `="`+basePath+`/assets/`)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, body)
	})
	mux.Handle("GET "+basePath+"/assets/", http.StripPrefix(basePath+"/assets/", http.FileServer(http.Dir(filepath.Join(dist, "assets")))))
	mux.HandleFunc("GET "+apiPath+"/context", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, map[string]any{"name": "ssh-lab", "displayName": "网页 SSH 模拟环境", "configured": true, "hostConnections": true, "version": "local-ssh-demo"})
	})
	mux.HandleFunc("GET "+apiPath+"/clusters", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, map[string]any{"clusters": []map[string]any{{"name": "terminal-lab", "namespace": "managed-lab", "clusterId": labCluster, "uid": labCluster, "online": true, "status": "Online", "labels": map[string]string{"environment": "simulation"}, "evidence": map[string]any{"nodeStatistics": map[string]int{"readyNodes": 2}}}}})
	})
	mux.HandleFunc("POST "+apiPath+"/remote-diagnostics/hosts", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ClusterID string `json:"clusterId"`
		}
		if !decode(w, r, &req) {
			return
		}
		if req.ClusterID != labCluster {
			fail(w, 404, "模拟集群不存在")
			return
		}
		jsonReply(w, 200, map[string]any{"hosts": []map[string]any{{"name": "lab-node-a", "demoTerminal": true}, {"name": "lab-node-b", "demoTerminal": true}}})
	})
	mux.HandleFunc("POST "+apiPath+"/demo-terminal/login", lab.login)
	mux.HandleFunc("POST "+apiPath+"/demo-terminal/command", lab.command)
	mux.HandleFunc("POST "+apiPath+"/demo-terminal/logout", lab.logout)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		validHost := r.Host == net.JoinHostPort("127.0.0.1", port) || r.Host == net.JoinHostPort("localhost", port)
		if !validHost {
			fail(w, 403, "只允许本机模拟地址")
			return
		}
		if r.Method == http.MethodPost && (r.Header.Get("Origin") != "http://"+r.Host || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "same-origin")) {
			fail(w, 403, "模拟终端只接受同源请求")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func main() {
	port := flag.Int("port", 18102, "loopback HTTP port")
	dist := flag.String("web", "../../web/dist", "built dashboard frontend")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		log.Fatal("invalid loopback port")
	}
	_, err := os.Stat(filepath.Join(*dist, "index.html"))
	if err != nil {
		log.Fatal("build the dashboard frontend first: npm --prefix web run build")
	}
	lab := newTerminalLab()
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		log.Fatal(err)
	}
	defer l.Close()
	server := &http.Server{Handler: lab.handler(strconv.Itoa(*port), *dist), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				lab.reap(now)
			case <-ctx.Done():
				_ = server.Close()
				return
			}
		}
	}()
	fmt.Printf("SSH lab: http://%s%s/clusters\n", l.Addr(), basePath)
	if err := server.Serve(l); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	lab.reap(time.Now().Add(sessionTTL))
}
