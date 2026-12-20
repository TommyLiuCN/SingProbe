// Package alerts evaluates observations, records incidents, and dispatches
// notifications through a persistent outbox. All times use Unix seconds.
package alerts

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync"

	"github.com/singprobe/singprobe/internal/model"
)

// Schema is installed by the control plane's database migrations.
//
//go:embed schema.sql
var Schema string

// CooldownSchema separates notification suppression from incident retention.
//
//go:embed cooldowns.sql
var CooldownSchema string

// ErrInvalid identifies validation errors that are safe to expose through the API.
var ErrInvalid = errors.New("告警配置无效")

type Engine struct {
	db      *sql.DB
	aead    cipher.AEAD
	demo    bool
	client  *http.Client
	sending sync.Mutex
}

// New requires a stable 32-byte key outside the database, except in demo mode.
func New(db *sql.DB, key []byte, demo bool) (*Engine, error) {
	e := &Engine{db: db, demo: demo}
	if demo {
		return e, nil
	}
	if len(key) != 32 {
		return nil, errors.New("alert key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	e.aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	// A wrong key must fail at startup, not silently discard pending alerts.
	rows, err := db.Query("SELECT channel, secret FROM alert_channels")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		var secret []byte
		if err := rows.Scan(&channel, &secret); err != nil {
			return nil, err
		}
		if _, err := e.open(channel, secret); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	e.client = notificationClient()
	return e, nil
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

var ruleKinds = []string{"latency", "loss", "offline", "cpu", "memory", "disk", "expiry"}

func loadRules(ctx context.Context, q querier) (map[string]model.Rule, error) {
	rows, err := q.QueryContext(ctx, "SELECT kind,enabled,threshold,cooldown_sec FROM alert_rules")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]model.Rule, len(ruleKinds))
	for rows.Next() {
		var r model.Rule
		if err := rows.Scan(&r.Kind, &r.Enabled, &r.Threshold, &r.CooldownSec); err != nil {
			return nil, err
		}
		result[r.Kind] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, k := range ruleKinds {
		if _, ok := result[k]; !ok {
			return nil, errors.New("missing alert rule")
		}
	}
	return result, nil
}

func (e *Engine) Rules(ctx context.Context) ([]model.Rule, error) {
	m, err := loadRules(ctx, e.db)
	if err != nil {
		return nil, err
	}
	rules := make([]model.Rule, 0, len(ruleKinds))
	for _, k := range ruleKinds {
		rules = append(rules, m[k])
	}
	return rules, nil
}

func validThreshold(r model.Rule) bool {
	v := r.Threshold
	switch r.Kind {
	case "latency":
		return v > 0 && v <= 60000
	case "loss", "cpu", "memory", "disk":
		return v > 0 && v <= 100
	case "offline":
		return v >= model.OfflineSec && v <= 86400 && math.Trunc(v) == v
	case "expiry":
		return v >= 0 && v <= 365 && math.Trunc(v) == v
	default:
		return false
	}
}

// SetRules atomically replaces all seven monitoring rules.
func (e *Engine) SetRules(ctx context.Context, rules []model.Rule) error {
	if len(rules) != len(ruleKinds) {
		return fmt.Errorf("%w，请提供完整的七条规则", ErrInvalid)
	}
	seen := make(map[string]bool, len(rules))
	for _, r := range rules {
		if seen[r.Kind] || !validThreshold(r) || r.CooldownSec < 0 || r.CooldownSec > 604800 {
			return fmt.Errorf("%w，请检查重复规则、阈值范围和冷却时间", ErrInvalid)
		}
		seen[r.Kind] = true
	}
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range rules {
		if _, err := tx.ExecContext(ctx, "UPDATE alert_rules SET enabled=?,threshold=?,cooldown_sec=? WHERE kind=?", r.Enabled, r.Threshold, r.CooldownSec, r.Kind); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Events returns recent incidents. Zero nodeID means all nodes.
func (e *Engine) Events(ctx context.Context, nodeID int64, activeOnly bool, limit int) ([]model.Event, error) {
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	query := "SELECT id,node_id,target_id,kind,message,started_at,resolved_at FROM events WHERE 1=1"
	var args []any
	if nodeID != 0 {
		query += " AND node_id=?"
		args = append(args, nodeID)
	}
	if activeOnly {
		query += " AND resolved_at=0"
	}
	query += " ORDER BY started_at DESC,id DESC LIMIT ?"
	rows, err := e.db.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []model.Event{}
	for rows.Next() {
		var event model.Event
		if err := rows.Scan(&event.ID, &event.NodeID, &event.TargetID, &event.Kind, &event.Message, &event.StartedAt, &event.ResolvedAt); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
