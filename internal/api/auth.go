package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "sp_session"
	lifetime      = 12 * time.Hour
)

type counter struct {
	until time.Time
	count int
}

type auth struct {
	mu       sync.Mutex
	password [32]byte
	sessions map[[32]byte]time.Time
	attempts map[string]counter
	origin   string
	demo     bool
}

func newAuth(password, origin string, demo bool) (*auth, error) {
	if !demo && (len(password) < 12 || len(password) > 128 || strings.TrimSpace(password) != password) {
		return nil, errors.New("请设置 12 至 128 字节的管理员密码，首尾不能含空白")
	}
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Hostname() == "" || strings.ContainsAny(origin, "#*") || strings.HasSuffix(u.Host, ":") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
			(u.Scheme != "http" && u.Scheme != "https") {
			return nil, errors.New("SP_PUBLIC_ORIGIN 仅应包含协议、域名及可选端口")
		}
	}
	return &auth{password: sha256.Sum256([]byte(password)), origin: strings.ToLower(origin), demo: demo,
		sessions: make(map[[32]byte]time.Time), attempts: make(map[string]counter)}, nil
}

// These fields have one value. Never pick the first of conflicting headers.
func singleHeader(h http.Header, name string) string {
	values := h.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

// Do not trust X-Forwarded-* from arbitrary clients. Behind TLS termination set
// SP_PUBLIC_ORIGIN to the actual external origin.
func (a *auth) sameOrigin(r *http.Request) bool {
	o := singleHeader(r.Header, "Origin")
	if o == "" {
		return false
	}
	if a.origin != "" {
		return strings.EqualFold(o, a.origin)
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(o, scheme+"://"+r.Host)
}

func (a *auth) allowsWrite(r *http.Request) bool {
	// A non-browser client may omit Origin. An explicit value must match.
	if len(r.Header.Values("Origin")) != 0 && !a.sameOrigin(r) {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) == 0 {
		return true
	}
	return len(sites) == 1 && !strings.Contains(sites[0], ",") && !strings.EqualFold(sites[0], "cross-site")
}

func (a *auth) authenticated(r *http.Request) bool {
	if a.demo {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 43 {
		return false
	}
	key := sha256.Sum256([]byte(c.Value))
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[key].After(time.Now())
}

func (a *auth) setCookie(w http.ResponseWriter, r *http.Request, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(a.origin, "https://"), SameSite: http.SameSiteStrictMode})
}

// allow bounds failed authentication attempts without storing submitted keys.
// Maps are bounded even for large numbers of unique source addresses.
func (a *auth) allow(r *http.Request, scope string, maxAttempts int, period time.Duration) bool {
	addr, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr = r.RemoteAddr
	}
	key := scope + "|" + addr
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.attempts[key]
	if !ok && len(a.attempts) >= 2048 {
		for k, b := range a.attempts {
			if !b.until.After(now) {
				delete(a.attempts, k)
			}
		}
		if len(a.attempts) >= 2048 {
			return false
		}
	}
	if !v.until.After(now) {
		v = counter{until: now.Add(period)}
	}
	if v.count >= maxAttempts {
		return false
	}
	v.count++
	a.attempts[key] = v
	return true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.auth.demo {
		failure(w, 403, "演示模式无需登录")
		return
	}
	if !s.auth.allow(r, "login", 10, time.Minute) {
		failure(w, 429, "登录尝试过多，请稍后再试")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	hash := sha256.Sum256([]byte(body.Password))
	if subtle.ConstantTimeCompare(hash[:], s.auth.password[:]) != 1 {
		failure(w, 401, "管理员密码不正确")
		return
	}
	token := make([]byte, 32)
	rand.Read(token)
	id := base64.RawURLEncoding.EncodeToString(token)
	now := time.Now()
	s.auth.mu.Lock()
	for k, until := range s.auth.sessions {
		if !until.After(now) {
			delete(s.auth.sessions, k)
		}
	}
	if old, err := r.Cookie(sessionCookie); err == nil {
		delete(s.auth.sessions, sha256.Sum256([]byte(old.Value)))
	}
	if len(s.auth.sessions) >= 128 {
		var oldest [32]byte
		before := now.Add(lifetime)
		for k, at := range s.auth.sessions {
			if !at.After(before) {
				oldest = k
				before = at
			}
		}
		delete(s.auth.sessions, oldest)
	}
	s.auth.sessions[sha256.Sum256([]byte(id))] = now.Add(lifetime)
	s.auth.mu.Unlock()
	s.auth.setCookie(w, r, id, int(lifetime.Seconds()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.auth.mu.Lock()
		delete(s.auth.sessions, sha256.Sum256([]byte(c.Value)))
		s.auth.mu.Unlock()
	}
	s.auth.setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
