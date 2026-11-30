package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// loginHeader marks the 401 of a missing or expired login, which the page
// answers with its login form. A 401 relayed from the parent cluster lacks it.
const loginHeader = "X-Dashboard-Login"

// login puts the dashboard behind one account. Sessions are held in this
// process: a restart signs everyone out, and so does a changed password.
type login struct {
	account       string
	accountSum    [sha256.Size]byte
	passwordSum   [sha256.Size]byte
	usable        bool // false for credentials that CheckLogin rejects
	cookie        string
	path          string
	lifetime      time.Duration
	maxSessions   int
	maxFailures   int
	failureWindow time.Duration

	mu       sync.Mutex
	sessions map[[sha256.Size]byte]*loginSession
	attempts map[string][]time.Time // failed or still unanswered, by client address
}

type loginSession struct {
	expires time.Time
	ended   context.Context // done once the session is signed out or expires
	end     context.CancelFunc
}

// CheckLogin explains why an account cannot guard the dashboard. The text
// never quotes the password.
func CheckLogin(username, password string) error {
	blank := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
	switch {
	case username == "" || password == "":
		return errors.New("the login needs both a username and a password")
	case len(username) > 64 || !utf8.ValidString(username) || strings.ContainsFunc(username, blank):
		return errors.New("the login username must be at most 64 bytes, without spaces or control characters")
	case utf8.RuneCountInString(password) < 8 || len(password) > 256 || !utf8.ValidString(password) || strings.ContainsFunc(password, unicode.IsControl):
		return errors.New("the login password must be 8 to 256 characters, without line breaks or other control characters")
	}
	return nil
}

// WithLogin requires signing in with this account before any API answers.
// Passing either value enables the guard. Credentials that CheckLogin rejects
// leave the dashboard closed to everyone rather than open.
func WithLogin(username, password string) Option {
	return func(o *options) {
		if username == "" && password == "" {
			return
		}
		o.login = &login{
			account: username, accountSum: sha256.Sum256([]byte(username)), passwordSum: sha256.Sum256([]byte(password)),
			usable: CheckLogin(username, password) == nil, cookie: "clusternet_dashboard_session", path: "/",
			lifetime: 12 * time.Hour, maxSessions: 64, maxFailures: 5, failureWindow: 10 * time.Minute,
			sessions: map[[sha256.Size]byte]*loginSession{}, attempts: map[string][]time.Time{},
		}
	}
}

type accountKey struct{}

// account is who signed in for this request, or "" when the dashboard runs
// without its own login.
func account(r *http.Request) string {
	name, _ := r.Context().Value(accountKey{}).(string)
	return name
}

// guard lets a request reach the API only with a live session. The page
// itself, the health probe and the login stay open. Everything else under
// the API prefix is closed, including routes added later.
func (l *login) guard(api string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, api+"/") || path == api+"/health" || path == api+"/login" || path == api+"/logout" {
			next.ServeHTTP(w, r)
			return
		}
		_, session := l.session(r)
		if session == nil {
			w.Header().Set(loginHeader, "required")
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "请先登录", http.StatusUnauthorized)
			return
		}
		// Signing out, or the end of the login, also ends what this request
		// started: a terminal does not outlive the login that opened it.
		ctx, cancel := context.WithCancel(context.WithValue(r.Context(), accountKey{}, l.account))
		defer cancel()
		defer context.AfterFunc(session.ended, cancel)()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// session returns the live session of a request and its key.
func (l *login) session(r *http.Request) (key [sha256.Size]byte, session *loginSession) {
	cookie, err := r.Cookie(l.cookie)
	if err != nil || cookie.Value == "" || len(cookie.Value) > 128 {
		return key, nil
	}
	key = sha256.Sum256([]byte(cookie.Value))
	l.mu.Lock()
	defer l.mu.Unlock()
	session = l.sessions[key]
	if session != nil && !time.Now().Before(session.expires) {
		l.close(key)
		return key, nil
	}
	return key, session
}

// close ends one session. The caller holds the lock.
func (l *login) close(key [sha256.Size]byte) {
	if session := l.sessions[key]; session != nil {
		session.end()
		delete(l.sessions, key)
	}
}

// open starts a session and returns its token, which only the browser keeps.
func (l *login) open() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; the runtime aborts without entropy
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(l.lifetime)
	ended, end := context.WithDeadline(context.Background(), expires)

	l.mu.Lock()
	defer l.mu.Unlock()
	var oldest [sha256.Size]byte
	for key, session := range l.sessions {
		if !time.Now().Before(session.expires) {
			l.close(key)
		} else if first := l.sessions[oldest]; first == nil || session.expires.Before(first.expires) {
			oldest = key
		}
	}
	if len(l.sessions) >= l.maxSessions {
		l.close(oldest)
	}
	l.sessions[sha256.Sum256([]byte(token))] = &loginSession{expires: expires, ended: ended, end: end}
	return token
}

// attempt counts one try against the client's allowance before the password
// is looked at, so that parallel guesses cannot outrun the limit. It returns
// how long a refused client has to wait.
func (l *login) attempt(client string) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for name, tries := range l.attempts {
		recent := tries[:0]
		for _, at := range tries {
			if now.Sub(at) < l.failureWindow {
				recent = append(recent, at)
			}
		}
		if len(recent) == 0 {
			delete(l.attempts, name)
		} else {
			l.attempts[name] = recent
		}
	}
	tries := l.attempts[client]
	if len(tries) >= l.maxFailures {
		return l.failureWindow - now.Sub(tries[0])
	}
	// Guesses spread over many addresses meet the same brake.
	if tries == nil && len(l.attempts) >= 1024 {
		return time.Minute
	}
	l.attempts[client] = append(tries, now)
	return 0
}

func (l *login) succeeded(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, client)
}

func (l *login) setCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: l.cookie, Value: token, Path: l.path, MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
}

// signIn exchanges the account's username and password for a session cookie.
func (l *login) signIn(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("Origin") == "" || !sameOrigin(r) {
		http.Error(w, "仅允许同源请求", http.StatusForbidden)
		return
	}
	if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		http.Error(w, "无效的登录请求", http.StatusBadRequest)
		return
	}
	client, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		client = r.RemoteAddr
	}
	if wait := l.attempt(client); wait > 0 {
		slog.Info("dashboard login throttled", "client", client)
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "登录尝试次数过多，请稍后再试", http.StatusTooManyRequests)
		return
	}
	nameSum, passwordSum := sha256.Sum256([]byte(request.Username)), sha256.Sum256([]byte(request.Password))
	request.Password = ""
	if subtle.ConstantTimeCompare(nameSum[:], l.accountSum[:])&subtle.ConstantTimeCompare(passwordSum[:], l.passwordSum[:]) != 1 || !l.usable {
		// The name that was typed is left out: it may be a password in the
		// wrong field.
		slog.Info("dashboard login failed", "client", client)
		http.Error(w, "账号或密码不正确", http.StatusUnauthorized)
		return
	}
	l.succeeded(client)
	if key, previous := l.session(r); previous != nil {
		l.mu.Lock()
		l.close(key)
		l.mu.Unlock()
	}
	l.setCookie(w, r, l.open(), int(l.lifetime.Seconds()))
	slog.Info("dashboard login", "account", l.account, "client", client)
	w.WriteHeader(http.StatusNoContent)
}

// signOut ends the session of the request, and with it the terminals it opened.
func (l *login) signOut(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Origin") == "" || !sameOrigin(r) {
		http.Error(w, "仅允许同源请求", http.StatusForbidden)
		return
	}
	if key, session := l.session(r); session != nil {
		l.mu.Lock()
		l.close(key)
		l.mu.Unlock()
		slog.Info("dashboard logout", "account", l.account)
	}
	l.setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
