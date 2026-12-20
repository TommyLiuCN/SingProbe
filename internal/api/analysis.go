package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/singprobe/singprobe/internal/analysis"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

var exportTypes = map[string]string{"json": "application/json", "csv": "text/csv", "html": "text/html"}

func (s *Server) parseQuery(ctx context.Context, v url.Values, now int64) (analysis.Query, error) {
	q := analysis.Query{Demo: s.auth.demo}
	var err error
	mainID, err := parseInt(v.Get("target_id"), 0)
	if err != nil || mainID == 0 {
		return q, analysis.ErrInvalidQuery
	}
	bandwidth, err := parseInt(v.Get("bandwidth_target_id"), 0)
	if err != nil {
		return q, err
	}
	q.To, err = parseInt(v.Get("to"), now+1)
	if err != nil {
		return q, err
	}
	q.To = min(q.To, now+1)
	q.From, err = parseInt(v.Get("from"), q.To-86400)
	if err != nil {
		return q, err
	}
	q.Step, err = parseInt(v.Get("step"), 0)
	if err != nil {
		return q, err
	}
	targets, err := store.Targets(ctx, s.db)
	if err != nil {
		return q, err
	}
	for i := range targets {
		if targets[i].ID == mainID {
			q.Target = targets[i]
		}
		if targets[i].ID == bandwidth {
			q.BandwidthTarget = &targets[i]
		}
	}
	if q.Target.ID == 0 || (bandwidth != 0 && q.BandwidthTarget == nil) {
		return q, store.ErrNotFound
	}
	ids := q.Target.NodeIDs
	if raw := v.Get("node_ids"); raw != "" {
		ids = nil
		for _, item := range strings.Split(raw, ",") {
			n, err := parseInt(item, 0)
			if err != nil || n <= 0 {
				return q, analysis.ErrInvalidQuery
			}
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 || len(ids) > 16 {
		return q, analysis.ErrInvalidQuery
	}
	nodes, err := store.Nodes(ctx, s.db, now)
	if err != nil {
		return q, err
	}
	byID := make(map[int64]model.Node, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	for _, id := range ids {
		n, ok := byID[id]
		if !ok {
			return q, store.ErrNotFound
		}
		q.Nodes = append(q.Nodes, n)
	}
	q.Settings, err = store.Settings(ctx, s.db)
	return q, err
}

func (s *Server) analyze(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	export := strings.HasSuffix(r.URL.Path, "/export")
	format := v.Get("format")
	if export && exportTypes[format] == "" {
		failure(w, 400, "导出格式可选 csv、json 或 html")
		return
	}
	if !s.auth.allow(r, "report", 120, time.Minute) {
		failure(w, 429, "查询过于频繁")
		return
	}
	// Bound memory and database pressure from simultaneous long-range exports.
	wait := time.NewTimer(2 * time.Second)
	defer wait.Stop()
	select {
	case s.queries <- struct{}{}:
		defer func() { <-s.queries }()
	case <-r.Context().Done():
		return
	case <-wait.C:
		failure(w, 429, "分析任务繁忙，请稍后重试")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	q, err := s.parseQuery(ctx, v, time.Now().Unix())
	var result analysis.Analysis
	if err == nil {
		result, err = analysis.Compute(ctx, s.db, q)
	}
	if errors.Is(err, analysis.ErrInvalidQuery) {
		failure(w, 400, analysis.ErrInvalidQuery.Error())
		return
	}
	if handleError(w, err) {
		return
	}
	if !export {
		respond(w, 200, result)
		return
	}
	label := "singprobe"
	if q.Demo {
		label += "-demo"
	}
	w.Header().Set("Content-Type", exportTypes[format]+"; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%d-%d.%s"`, label, q.From, q.To, format))
	if err = analysis.Export(w, format, result); err != nil {
		// The response may have already been committed. Do not append JSON to a file.
		slog.Warn("导出流已中止", "format", format)
	}
}
