package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

const apiRoot = "/api/v1"

type testClient struct {
	server   *Server
	password string
	cookie   *http.Cookie
}

func setup(t *testing.T, cfg Config) *testClient {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "api.db"), cfg.Demo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := make([]byte, 32)
	rand.Read(key)
	engine, err := alerts.New(db, key, cfg.Demo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DB, cfg.Alerts, cfg.Password = db, engine, rand.Text()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &testClient{server: s, password: cfg.Password}
}

func (c *testClient) request(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if method != "GET" {
		req.Header.Set("Origin", "http://"+req.Host)
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	return req
}

func decode[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (c *testClient) do(t *testing.T, req *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	c.server.ServeHTTP(rr, req)
	if rr.Code != want {
		t.Fatalf("%s %s: status %d, want %d", req.Method, req.URL.Path, rr.Code, want)
	}
	if want == 204 && rr.Body.Len() != 0 {
		t.Fatal("204 must have no body")
	}
	if strings.HasPrefix(req.URL.Path, "/api/") {
		if rr.Header().Get("Cache-Control") != "no-store" || strings.Contains(rr.Body.String(), c.password) {
			t.Fatal("API response allowed caching or exposed the password")
		}
		if want >= 400 {
			msg := decode[map[string]string](t, rr)
			if len(msg) != 1 || msg["error"] == "" || !strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json") {
				t.Fatal("expected a single JSON error field")
			}
		}
	}
	return rr
}

func (c *testClient) call(t *testing.T, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	return c.do(t, c.request(method, apiRoot+path, body), want)
}

func (c *testClient) login(t *testing.T) {
	t.Helper()
	req := c.request("POST", apiRoot+"/login", `{"password":"`+c.password+`"}`)
	if c.server.auth.origin != "" {
		req.Header.Set("Origin", c.server.auth.origin)
	}
	cookies := c.do(t, req, 204).Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie {
		t.Fatal("expected a single session cookie")
	}
	c.cookie = cookies[0]
}

func TestSessionLifecycle(t *testing.T) {
	c := setup(t, Config{})
	type session struct {
		Authenticated, Demo bool
		Version             string
	}
	check := func(want bool) {
		t.Helper()
		got := decode[session](t, c.call(t, "GET", "/session", "", 200))
		if got.Authenticated != want || got.Demo || got.Version != model.Version {
			t.Fatalf("unexpected session: %+v", got)
		}
	}
	check(false)
	for _, path := range []string{"/nodes", "/targets", "/analysis", "/latest", "/export", "/events", "/settings", "/channels", "/rules", "/ws"} {
		c.call(t, "GET", path, "", 401)
	}
	c.call(t, "POST", "/nodes", "{}", 401)
	c.call(t, "POST", "/login", `{"password":"incorrect"}`, 401)
	c.login(t)
	first := c.cookie
	if !first.HttpOnly || first.Secure || first.SameSite != http.SameSiteStrictMode || first.Path != "/" ||
		first.MaxAge != 12*3600 || len(first.Value) != 43 {
		t.Fatal("unexpected session cookie attributes")
	}
	check(true)
	c.login(t)
	second := c.cookie
	if first.Value == second.Value {
		t.Fatal("login must rotate the session")
	}
	c.cookie = first
	check(false)
	c.cookie = second
	check(true)
	loggedOut := c.call(t, "POST", "/logout", "{}", 204).Result().Cookies()
	if len(loggedOut) != 1 || loggedOut[0].MaxAge >= 0 || loggedOut[0].Value != "" {
		t.Fatal("logout did not expire the cookie")
	}
	check(false)
	c.call(t, "GET", "/nodes", "", 401)
	c.login(t)
	c.server.auth.mu.Lock()
	for k := range c.server.auth.sessions {
		c.server.auth.sessions[k] = time.Now().Add(-time.Second)
	}
	c.server.auth.mu.Unlock()
	check(false)
	c.call(t, "GET", "/nodes", "", 401)
}

func TestPublicOriginConfiguration(t *testing.T) {
	for _, origin := range []string{
		"panel.example", "https://*.example", "https://user@panel.example",
		"https://panel.example/path", "https://panel.example?query", "https://panel.example#fragment",
	} {
		if _, err := newAuth(rand.Text(), origin, false); err == nil {
			t.Errorf("accepted invalid public origin %q", origin)
		}
	}
	if _, err := newAuth("", "", false); err == nil {
		t.Fatal("live mode accepted an empty password")
	}
}

func TestOriginAndJSON(t *testing.T) {
	c := setup(t, Config{Origin: "https://panel.example:8443"})
	c.call(t, "POST", "/login", "{}", 403)
	c.login(t)
	if !c.cookie.Secure {
		t.Fatal("HTTPS public origin requires Secure")
	}
	for _, tc := range []struct {
		name, origin, site, contentType, body string
		status                                int
	}{
		{"different origin", "https://other.example", "", "application/json", "{}", 403},
		{"cross site", "", "cross-site", "application/json", "{}", 403},
		{"form", "", "", "application/x-www-form-urlencoded", "a=1", 415},
		{"missing content type", "", "", "", "{}", 415},
		{"null", "", "", "application/json", "null", 400},
		{"unknown field", "", "", "application/json", `{"unexpected":1}`, 400},
		{"trailing value", "", "", "application/json", "{} {}", 400},
		{"malformed", "", "", "application/json", "{", 400},
		{"oversized", "", "", "application/json", strings.Repeat(" ", 32<<10+1), 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := c.request("PUT", apiRoot+"/settings", tc.body)
			req.Header.Del("Origin")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			req.Header.Set("Sec-Fetch-Site", tc.site)
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("X-Forwarded-Host", "other.example")
			c.do(t, req, tc.status)
		})
	}
	req := c.request("PUT", apiRoot+"/settings", c.call(t, "GET", "/settings", "", 200).Body.String())
	req.Header.Del("Origin") // A non-browser API client may omit Origin.
	c.do(t, req, 200)
	c.call(t, "GET", "/events?x="+strings.Repeat("a", 4096), "", 414)
	c.call(t, "GET", "/unknown", "", 404)
}

func TestWriteHeaders(t *testing.T) {
	const origin = "https://panel.example"
	c := setup(t, Config{Origin: origin})
	c.login(t)
	settings := c.call(t, "GET", "/settings", "", 200).Body.String()
	for _, tc := range []struct {
		header string
		values []string
		status int
	}{
		{"Origin", []string{""}, 403},
		{"Origin", []string{origin, "https://other.example"}, 403},
		{"Sec-Fetch-Site", []string{"same-origin", "cross-site"}, 403},
		{"Sec-Fetch-Site", []string{"same-origin, cross-site"}, 403},
		{"Content-Type", []string{"application/json", "text/plain"}, 415},
		{"Sec-Fetch-Site", []string{"same-origin"}, 200},
	} {
		t.Run(tc.header, func(t *testing.T) {
			req := c.request("PUT", apiRoot+"/settings", settings)
			req.Header.Set("Origin", origin)
			req.Header[tc.header] = tc.values
			c.do(t, req, tc.status)
		})
	}
}

func TestLoginLimit(t *testing.T) {
	c := setup(t, Config{})
	for range 10 {
		c.call(t, "POST", "/login", `{"password":"incorrect"}`, 401)
	}
	req := c.request("POST", apiRoot+"/login", "{}")
	req.Header.Set("X-Forwarded-For", "192.0.2.8")
	c.do(t, req, 429)
	req = c.request("POST", apiRoot+"/login", "{}")
	req.RemoteAddr = "192.0.2.8:1111"
	c.do(t, req, 401)
}

func TestHealthAndWebRoutes(t *testing.T) {
	c := setup(t, Config{Web: fstest.MapFS{
		"index.html":    {Data: []byte("<main>test</main>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}})
	health := c.do(t, c.request("GET", "/healthz", ""), 200)
	if decode[map[string]string](t, health)["status"] != "ok" {
		t.Fatal("unexpected health status")
	}
	root := c.do(t, c.request("GET", "/", ""), 200)
	if root.Header().Get("X-Frame-Options") != "DENY" || root.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing index protection")
	}
	asset := c.do(t, c.request("GET", "/assets/app.js", ""), 200)
	if !strings.Contains(asset.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("built assets should be immutable")
	}
	c.do(t, c.request("GET", "/assets/", ""), 404)
	c.do(t, c.request("HEAD", "/assets/app.js", ""), 200)
	c.do(t, c.request("POST", "/assets/app.js", ""), 405)
	c.call(t, "GET", "/unknown", "", 404)
	c.call(t, "POST", "/unknown", "{}", 404)
	if err := c.server.db.Close(); err != nil {
		t.Fatal(err)
	}
	c.do(t, c.request("GET", "/healthz", ""), 503)
}
