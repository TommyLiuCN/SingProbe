// Package api is the only HTTP boundary for operators and agents. Browser
// sessions and agent bearer credentials are intentionally disjoint.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

type Config struct {
	DB       *sql.DB
	Alerts   *alerts.Engine
	Password string
	Origin   string
	Demo     bool
	Web      fs.FS
}

type Server struct {
	db      *sql.DB
	alerts  *alerts.Engine
	auth    *auth
	hub     hub
	mux     *http.ServeMux
	queries chan struct{}
}

func New(c Config) (*Server, error) {
	if c.DB == nil || c.Alerts == nil {
		return nil, errors.New("控制端缺少数据库或告警引擎")
	}
	a, err := newAuth(c.Password, c.Origin, c.Demo)
	if err != nil {
		return nil, err
	}
	s := &Server{db: c.DB, alerts: c.Alerts, auth: a, hub: hub{clients: make(map[chan struct{}]struct{})},
		mux: http.NewServeMux(), queries: make(chan struct{}, 3)}
	s.routes(c.Web)
	return s, nil
}

func (s *Server) routes(web fs.FS) {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.PingContext(r.Context()); err != nil {
			failure(w, 503, "存储不可用")
			return
		}
		respond(w, 200, map[string]string{"status": "ok"})
	})
	m.HandleFunc("GET /api/v1/session", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"authenticated": s.auth.authenticated(r), "demo": s.auth.demo, "version": model.Version})
	})
	m.HandleFunc("POST /api/v1/login", s.login)
	m.HandleFunc("POST /api/v1/agent/heartbeat", s.heartbeat)
	// Read access is open only in an isolated simulation. No node credentials,
	// real task changes or outgoing notification channel edits are possible there.
	admin := func(pattern string, liveOnly bool, h http.HandlerFunc) {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.auth.authenticated(r) {
				failure(w, 401, "请先登录")
				return
			}
			if liveOnly && s.auth.demo {
				failure(w, 403, "演示模式下禁止此操作")
				return
			}
			h(w, r)
		})
	}
	admin("POST /api/v1/logout", false, s.logout)
	admin("GET /api/v1/ws", false, s.stream)
	admin("GET /api/v1/nodes", false, s.nodes)
	admin("POST /api/v1/nodes", true, s.saveNode)
	admin("PUT /api/v1/nodes/{id}", true, s.saveNode)
	admin("DELETE /api/v1/nodes/{id}", true, s.deleteNode)
	admin("POST /api/v1/nodes/{id}/rotate", true, s.changeKey)
	admin("POST /api/v1/nodes/{id}/revoke", true, s.changeKey)
	admin("GET /api/v1/targets", false, s.targets)
	admin("POST /api/v1/targets", true, s.saveTarget)
	admin("PUT /api/v1/targets/{id}", true, s.saveTarget)
	admin("DELETE /api/v1/targets/{id}", true, s.deleteTarget)
	admin("GET /api/v1/latest", false, s.latest)
	admin("GET /api/v1/analysis", false, s.analyze)
	admin("GET /api/v1/export", false, s.analyze)
	admin("GET /api/v1/settings", false, s.settings)
	admin("PUT /api/v1/settings", false, s.settings)
	admin("GET /api/v1/events", false, s.events)
	admin("GET /api/v1/rules", false, s.rules)
	admin("PUT /api/v1/rules", false, s.rules)
	admin("GET /api/v1/channels", false, s.channels)
	admin("PUT /api/v1/channels", true, s.channels)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { failure(w, 404, "接口不存在") })
	if web != nil {
		files := http.FileServerFS(web)
		// A method-specific "GET /" conflicts with the all-method /api/ fallback.
		m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
				return
			}
			// Serve only regular build artifacts. Never list directories.
			if r.URL.Path != "/" {
				info, err := fs.Stat(web, strings.TrimPrefix(r.URL.Path, "/"))
				if err != nil || !info.Mode().IsRegular() {
					http.NotFound(w, r)
					return
				}
			}
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
			}
			files.ServeHTTP(w, r)
		})
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
	if len(r.URL.RawQuery) > 4096 {
		failure(w, 414, "查询参数过长")
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && strings.HasPrefix(r.URL.Path, "/api/") {
		// Origin-less JSON is permitted for API clients. Cross-origin browser writes
		// require a preflight, which we do not allow.
		if (r.Header.Get("Origin") != "" && !s.auth.sameOrigin(r)) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			failure(w, 403, "禁止跨站操作")
			return
		}
		if r.Method != "DELETE" || r.ContentLength != 0 {
			typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || typ != "application/json" {
				failure(w, 415, "请求需要 application/json")
				return
			}
		}
		limit := int64(32 << 10)
		if r.URL.Path == "/api/v1/agent/heartbeat" {
			limit = 256 << 10
		}
		if r.ContentLength > limit {
			failure(w, 413, "请求内容过大")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	s.mux.ServeHTTP(w, r)
}

func respond(w http.ResponseWriter, status int, body any) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func failure(w http.ResponseWriter, status int, msg string) {
	respond(w, status, map[string]string{"error": msg})
}

func readJSON[T any](w http.ResponseWriter, r *http.Request, v *T) bool {
	var decoded *T
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil || decoded == nil || dec.Decode(new(any)) != io.EOF {
		failure(w, 400, "请求 JSON 无效，或包含未支持的字段")
		return false
	}
	*v = *decoded
	return true
}

func handleError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		failure(w, 404, "记录不存在")
	case errors.Is(err, store.ErrAuth):
		failure(w, 401, store.ErrAuth.Error())
	case errors.Is(err, store.ErrRate):
		failure(w, 429, store.ErrRate.Error())
	case errors.Is(err, store.ErrInvalid), errors.Is(err, alerts.ErrInvalid):
		failure(w, 400, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		failure(w, 504, "操作超时，请缩短查询范围")
	case errors.Is(err, context.Canceled): // disconnected
	default:
		slog.Error("请求处理失败", "error", err)
		failure(w, 500, "操作失败，请检查服务日志")
	}
	return true
}

func idPath(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		failure(w, 400, "无效的编号")
		return 0, false
	}
	return id, true
}

func parseInt(raw string, fallback int64) (int64, error) {
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, store.ErrInvalid
	}
	return n, nil
}

func (s *Server) changed(w http.ResponseWriter, status int, v any, err error) {
	if handleError(w, err) {
		return
	}
	respond(w, status, v)
	s.Refresh()
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	if s.auth.demo {
		failure(w, 403, "演示模式不接受真实探针")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 46 || !strings.HasPrefix(token, "sp_") {
		failure(w, 401, "无效的探针密钥")
		return
	}
	if !s.auth.allow(r, "agent", 2400, time.Minute) {
		failure(w, 429, "上报过于频繁")
		return
	}
	var h struct {
		System  *model.System  `json:"system"`
		Results []model.Result `json:"results"`
	}
	if !readJSON(w, r, &h) {
		return
	}
	if h.System == nil || h.Results == nil {
		failure(w, 400, "上报必须包含 system 对象和 results 数组")
		return
	}
	plan, err := store.Heartbeat(r.Context(), s.db, token, model.Heartbeat{System: *h.System, Results: h.Results}, time.Now().Unix())
	s.changed(w, 200, plan, err)
}
