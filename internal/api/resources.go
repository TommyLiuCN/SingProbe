package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

func (s *Server) nodes(w http.ResponseWriter, r *http.Request) {
	list, err := store.Nodes(r.Context(), s.db, time.Now().Unix())
	if !handleError(w, err) {
		respond(w, 200, list)
	}
}

func (s *Server) saveNode(w http.ResponseWriter, r *http.Request) {
	var body store.NodeInput
	var id int64
	if r.Method == "PUT" {
		var ok bool
		id, ok = idPath(w, r)
		if !ok {
			return
		}
	}
	if !readJSON(w, r, &body) {
		return
	}
	node, key, err := store.SaveNode(r.Context(), s.db, id, body, time.Now().Unix())
	if id == 0 {
		s.changed(w, 201, map[string]any{"node": node, "token": key}, err)
	} else {
		s.changed(w, 200, node, err)
	}
}

func (s *Server) deleteNode(w http.ResponseWriter, r *http.Request) {
	if id, ok := idPath(w, r); ok {
		s.changed(w, 204, nil, store.DeleteNode(r.Context(), s.db, id))
	}
}

func (s *Server) changeKey(w http.ResponseWriter, r *http.Request) {
	id, ok := idPath(w, r)
	if !ok {
		return
	}
	revoke := strings.HasSuffix(r.URL.Path, "/revoke")
	token, err := store.ChangeKey(r.Context(), s.db, id, revoke)
	if revoke {
		s.changed(w, 204, nil, err)
	} else {
		s.changed(w, 200, map[string]string{"token": token}, err)
	}
}

func (s *Server) targets(w http.ResponseWriter, r *http.Request) {
	list, err := store.Targets(r.Context(), s.db)
	if !handleError(w, err) {
		respond(w, 200, list)
	}
}

func (s *Server) saveTarget(w http.ResponseWriter, r *http.Request) {
	var body model.Target
	var id int64
	status := 201
	if r.Method == "PUT" {
		var ok bool
		id, ok = idPath(w, r)
		if !ok {
			return
		}
		status = 200
	}
	if !readJSON(w, r, &body) {
		return
	}
	target, err := store.SaveTarget(r.Context(), s.db, id, body, time.Now().Unix())
	s.changed(w, status, target, err)
}

func (s *Server) deleteTarget(w http.ResponseWriter, r *http.Request) {
	if id, ok := idPath(w, r); ok {
		s.changed(w, 204, nil, store.DeleteTarget(r.Context(), s.db, id))
	}
}

func (s *Server) latest(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt(r.URL.Query().Get("node_id"), 0)
	if handleError(w, err) {
		return
	}
	list, err := store.LatestResults(r.Context(), s.db, id)
	if !handleError(w, err) {
		respond(w, 200, list)
	}
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var body model.Settings
		if !readJSON(w, r, &body) {
			return
		}
		s.changed(w, 200, body, store.SaveSettings(r.Context(), s.db, body))
		return
	}
	settings, err := store.Settings(r.Context(), s.db)
	if !handleError(w, err) {
		respond(w, 200, settings)
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := parseInt(q.Get("node_id"), 0)
	if handleError(w, err) {
		return
	}
	limit, err := parseInt(q.Get("limit"), 100)
	if err != nil || limit < 1 || limit > 500 {
		failure(w, 400, "事件条数应为 1 至 500")
		return
	}
	active := false
	if raw := q.Get("active"); raw != "" {
		active, err = strconv.ParseBool(raw)
		if err != nil {
			failure(w, 400, "无效的活动状态")
			return
		}
	}
	list, err := s.alerts.Events(r.Context(), id, active, int(limit))
	if !handleError(w, err) {
		respond(w, 200, list)
	}
}

func (s *Server) rules(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var rules []model.Rule
		if !readJSON(w, r, &rules) {
			return
		}
		s.changed(w, 200, rules, s.alerts.SetRules(r.Context(), rules))
		return
	}
	rules, err := s.alerts.Rules(r.Context())
	if !handleError(w, err) {
		respond(w, 200, rules)
	}
}

func (s *Server) channels(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var cfg alerts.ChannelInput
		if !readJSON(w, r, &cfg) || handleError(w, s.alerts.SetChannels(r.Context(), cfg)) {
			return
		}
		s.Refresh()
	}
	channels, err := s.alerts.Channels(r.Context())
	if !handleError(w, err) {
		respond(w, 200, channels)
	}
}
