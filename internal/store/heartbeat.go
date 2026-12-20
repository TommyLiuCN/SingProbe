package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

func okPercent(p float64) bool { return p >= 0 && p <= 100 }

func validSystem(s model.System) bool {
	return safeString(s.OS, 96) && safeString(s.CPU, 96) && safeString(s.Version, 32) && s.Cores >= 0 && s.Cores <= 65536 &&
		s.MemoryMB >= 0 && s.MemoryMB < 1<<40 && s.DiskGB >= 0 && s.DiskGB < 1<<40 &&
		okPercent(s.MemoryPercent) && okPercent(s.CPUPercent) && okPercent(s.DiskPercent) && s.Load1 >= 0 && s.Load1 < 1e7
}

func inRange(v *float64, max float64) bool { return v == nil || (*v >= 0 && *v <= max) }

// Result validation is protocol-aware. A missing measurement cannot claim a
// latency or packet loss. Reasons are enums, never arbitrary text from agents.
func validResult(t model.Target, r model.Result, now int64) bool {
	if r.At < now-120 || r.At > now+120 || !inRange(r.LatencyMS, 120000) || !inRange(r.JitterMS, 120000) ||
		!inRange(r.LossPct, 100) || !inRange(r.Mbps, 1e8) || r.Bytes < 0 || r.Bytes > t.MaxBytes {
		return false
	}
	if t.Kind != "trace" && len(r.Hops) > 0 || len(r.Hops) > 24 {
		return false
	}
	for i, h := range r.Hops {
		if h.TTL != i+1 || !inRange(h.LatencyMS, 120000) {
			return false
		}
		if h.IP != "" {
			ip, err := netip.ParseAddr(h.IP)
			if err != nil || ip.Is4In6() || ip.Is4() != (t.Family == 4) || !policy.IsPublic(ip) || h.LatencyMS == nil {
				return false
			}
		}
	}
	if t.Kind != "icmp" && r.LossPct != nil {
		return false
	}
	if t.Kind != "throughput" && (r.Mbps != nil || r.Bytes != 0) {
		return false
	}
	switch r.Status {
	case "ok":
		if r.Reason != "" {
			return false
		}
		switch t.Kind {
		case "throughput":
			return r.LatencyMS == nil && r.JitterMS == nil && r.Mbps != nil && *r.Mbps > 0 && r.Bytes == t.MaxBytes
		case "icmp":
			return r.LatencyMS != nil && r.LossPct != nil && *r.LossPct < 100
		case "trace":
			return r.LatencyMS != nil && len(r.Hops) > 0
		default:
			return r.LatencyMS != nil
		}
	case "failed":
		if r.LatencyMS != nil || r.JitterMS != nil || r.Mbps != nil || (r.LossPct != nil && *r.LossPct != 100) {
			return false
		}
		switch r.Reason {
		case "dns", "timeout", "connect", "tls", "http", "redirect", "payload", "unreachable":
			return true
		}
	case "missing":
		if r.LatencyMS != nil || r.JitterMS != nil || r.Mbps != nil || r.Bytes != 0 || r.LossPct != nil || len(r.Hops) > 0 {
			return false
		}
		switch r.Reason {
		case "not_allowed", "unsafe_target", "permission", "rate_limit", "state_error", "busy", "unsupported":
			return true
		}
	}
	return false
}

func checkCredential(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, hash []byte) (id, lastSeen int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT id,last_seen FROM nodes WHERE token_hash=? AND revoked=0`, hash).Scan(&id, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrAuth
	}
	return
}

// Heartbeat double checks the token inside the write transaction so a concurrent
// revocation cannot be raced. A bad key or an abusive retry never acquires the
// SQLite write lock. Invalid samples are dropped per row, allowing a probe with
// a stale plan to safely fetch the latest one.
func Heartbeat(ctx context.Context, db *sql.DB, token string, h model.Heartbeat, now int64) (p model.Plan, err error) {
	if len(token) != 46 || !strings.HasPrefix(token, "sp_") {
		return p, ErrAuth
	}
	hash := tokenHash(token)
	_, seen, err := checkCredential(ctx, db, hash)
	if err != nil {
		return p, err
	}
	if now-seen < 3 {
		return p, ErrRate
	}
	if !validSystem(h.System) || len(h.Results) > 96 {
		return p, invalid("系统信息或上报数量超出范围")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	id, seen, err := checkCredential(ctx, tx, hash)
	if err != nil {
		return p, err
	}
	if now-seen < 3 {
		return p, ErrRate
	}
	p.NodeID = id
	p.ServerTime = now
	p.Targets, err = assigned(ctx, tx, id)
	if err != nil {
		return p, err
	}
	tasks := make(map[int64]model.Target, len(p.Targets))
	for _, t := range p.Targets {
		tasks[t.ID] = t
	}
	raw, err := json.Marshal(h.System)
	if err != nil {
		return p, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE nodes SET system_json=?,last_seen=? WHERE id=?", string(raw), now, id); err != nil {
		return p, err
	}
	slices.SortStableFunc(h.Results, func(a, b model.Result) int {
		if a.At < b.At {
			return -1
		}
		if a.At > b.At {
			return 1
		}
		return 0
	})
	for _, r := range h.Results {
		t, ok := tasks[r.TargetID]
		if !ok || !validResult(t, r, now) {
			continue
		}
		hops, _ := json.Marshal(r.Hops)
		// Allow one small scheduling slip, but reject replay, reordering and
		// uploads faster than the configured rate. Keyed by the credential's node.
		gap := int64(t.IntervalSec) * 4 / 5
		_, err = tx.ExecContext(ctx, `INSERT INTO samples(node_id,target_id,at,status,reason,latency_ms,jitter_ms,loss_pct,mbps,bytes,hops)
 SELECT ?,?,?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (
 SELECT 1 FROM samples WHERE node_id=? AND target_id=? AND at>?)
 AND EXISTS (SELECT 1 FROM schedules WHERE node_id=? AND target_id=? AND ended_at=0 AND started_at<=?)`,
			id, t.ID, r.At, r.Status, r.Reason, r.LatencyMS, r.JitterMS, r.LossPct, r.Mbps, r.Bytes, string(hops),
			id, t.ID, r.At-gap, id, t.ID, r.At)
		if err != nil {
			return p, err
		}
	}
	return p, tx.Commit()
}

type Latest struct {
	NodeID int64 `json:"node_id"`
	model.Result
}

func LatestResults(ctx context.Context, db *sql.DB, nodeID int64) ([]Latest, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.node_id,s.target_id,s.at,s.status,s.reason,s.latency_ms,s.jitter_ms,s.loss_pct,s.mbps,s.bytes,s.hops
 FROM target_nodes a JOIN samples s ON s.id=(SELECT id FROM samples
 WHERE node_id=a.node_id AND target_id=a.target_id ORDER BY at DESC LIMIT 1)
 WHERE (?=0 OR a.node_id=?) ORDER BY a.node_id,a.target_id`, nodeID, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Latest{}
	for rows.Next() {
		var row Latest
		var hops []byte
		if err = rows.Scan(&row.NodeID, &row.TargetID, &row.At, &row.Status, &row.Reason, &row.LatencyMS, &row.JitterMS, &row.LossPct, &row.Mbps, &row.Bytes, &hops); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(hops, &row.Hops); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
