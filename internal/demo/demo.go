package demo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/singprobe/singprobe/internal/model"
)

// Seed initializes the example fleet once, or resumes its original timeline.
// No history is rewritten, even after settings change or pruning has run.
func Seed(ctx context.Context, db *sql.DB, now int64) error {
	return advance(ctx, db, now, true)
}

// Tick updates system metrics and appends only observations due since the
// previous committed tick. The whole update is atomic, including the cursor.
func Tick(ctx context.Context, db *sql.DB, now int64) error {
	return advance(ctx, db, now, false)
}

func advance(ctx context.Context, db *sql.DB, now int64, allowInit bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mode string
	if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='mode'").Scan(&mode); err != nil {
		return err
	}
	if mode != "demo" {
		return errors.New("拒绝向生产数据库写入模拟数据")
	}
	var count int
	var created, last int64
	if err = tx.QueryRowContext(ctx, "SELECT count(*), coalesce(min(created_at),0), coalesce(max(last_seen),0) FROM nodes").Scan(&count, &created, &last); err != nil {
		return err
	}
	fresh := count == 0
	first := max(last+1, now-history)
	if fresh && allowInit {
		created = now - now%minute - history
		first = created
		if err = register(ctx, tx, created); err != nil {
			return err
		}
	} else if count != len(fleet) {
		return errors.New("模拟节点未初始化或不完整")
	} else if now <= last {
		return nil
	}
	launch := created + history
	for _, p := range fleet {
		system, expiry := p.machine(now, launch)
		payload, err := json.Marshal(system)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE nodes SET last_seen=?,expires=?,system_json=? WHERE id=?", now, expiry, string(payload), p.ID); err != nil {
			return err
		}
	}
	// The one-minute clock is shared by every service.
	if first <= now-now%minute {
		if err = sample(ctx, tx, first, now, launch, fresh, first == last+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func register(ctx context.Context, tx *sql.Tx, created int64) error {
	for _, p := range fleet {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO nodes (id,name,provider,region,config,price,billing_months,line,created_at) VALUES (?,?,?,?,?,?,?,?,?)",
			p.ID, p.Name, p.Provider, p.Region, p.Config, p.Price, p.BillingMonths, p.Line, created); err != nil {
			return err
		}
	}
	for _, t := range services {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO targets (id,name,kind,host,port,path,family,interval_sec,max_bytes,enabled,authorized,created_at) VALUES (?,?,?,?,?,?,?,?,?,1,1,?)",
			t.ID, t.Name, t.Kind, t.Host, t.Port, t.Path, t.Family, t.IntervalSec, t.MaxBytes, created); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO target_nodes (target_id,node_id) SELECT ?,id FROM nodes", t.ID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO schedules (node_id, target_id, started_at, interval_sec)
		SELECT tn.node_id, tn.target_id, t.created_at, t.interval_sec
		FROM target_nodes tn JOIN targets t ON t.id=tn.target_id`)
	return err
}

func sample(ctx context.Context, tx *sql.Tx, first, now, launch int64, initial, contiguous bool) error {
	batch := sampleBatch{tx: tx, args: make([]any, 0, columns*batchSize)}
	for _, p := range fleet {
		events := pastEvents()
		for _, t := range services {
			step := int64(t.IntervalSec)
			// Align both backfill and live samples to the first launch.
			at := first + ((launch-first)%step+step)%step
			if at > now {
				continue
			}
			var prev model.Result
			if contiguous && t.Kind != "icmp" && t.Kind != "throughput" {
				prev = p.observation(t, at-step, launch)
			}
			for ; at <= now; at += step {
				r := p.observation(t, at, launch)
				if t.Kind != "icmp" && r.LatencyMS != nil && prev.LatencyMS != nil {
					r.JitterMS = value(math.Abs(*r.LatencyMS - *prev.LatencyMS))
				}
				if err := batch.add(ctx, p.ID, r); err != nil {
					return err
				}
				if initial && t.Kind == "icmp" {
					if err := events.observe(ctx, tx, p, t, r, at-launch); err != nil {
						return err
					}
				}
				prev = r
			}
		}
	}
	return batch.flush(ctx)
}

// Keep the first launch cheap on small machines. 64 rows fit even under
// SQLite's historical limit of 999 bind variables. The transaction closes
// its own prepared statement on commit or rollback.
const (
	columns   = 11
	batchSize = 64
)

type sampleBatch struct {
	tx   *sql.Tx
	full *sql.Stmt
	args []any
}

func (b *sampleBatch) add(ctx context.Context, node int64, r model.Result) error {
	hops := "[]"
	if len(r.Hops) > 0 {
		raw, err := json.Marshal(r.Hops)
		if err != nil {
			return err
		}
		hops = string(raw)
	}
	b.args = append(b.args, node, r.TargetID, r.At, r.Status, r.Reason, r.LatencyMS, r.JitterMS, r.LossPct, r.Mbps, r.Bytes, hops)
	if len(b.args) == batchSize*columns {
		return b.flush(ctx)
	}
	return nil
}

func (b *sampleBatch) flush(ctx context.Context) error {
	const (
		prefix = "INSERT INTO samples (node_id,target_id,at,status,reason,latency_ms,jitter_ms,loss_pct,mbps,bytes,hops) VALUES "
		tuple  = "(?,?,?,?,?,?,?,?,?,?,?)"
	)
	rows := len(b.args) / columns
	if rows == 0 {
		return nil
	}
	if rows != batchSize || b.full == nil {
		query := prefix + tuple + strings.Repeat(","+tuple, rows-1)
		if rows != batchSize {
			_, err := b.tx.ExecContext(ctx, query, b.args...)
			b.args = b.args[:0]
			return err
		}
		stmt, err := b.tx.PrepareContext(ctx, query)
		if err != nil {
			return err
		}
		b.full = stmt
	}
	_, err := b.full.ExecContext(ctx, b.args...)
	b.args = b.args[:0]
	return err
}

// Backfill only completed incidents on the first launch. The normal alert
// engine evaluates active and future events using the current user's rules.
type incident struct {
	kind, label          string
	minDuration, started int64
}
type archive []incident

func pastEvents() archive {
	return archive{
		{kind: "failure", label: "探测超时"},
		{kind: "loss", label: "出现部分丢包"},
		{kind: "latency", label: "延迟连续 10 分钟达到 200 ms", minDuration: 10 * minute},
		{kind: "cpu", label: "CPU 使用率超过 90%"},
	}
}

func (a archive) observe(ctx context.Context, tx *sql.Tx, p profile, t model.Target, r model.Result, elapsed int64) error {
	for i := range a {
		e := &a[i]
		var active bool
		target := t.ID
		switch e.kind {
		case "failure":
			if r.Status == "missing" {
				continue
			}
			active = r.Status == "failed"
		case "loss":
			if r.Status != "ok" || r.LossPct == nil {
				continue
			}
			active = *r.LossPct > 0
		case "latency":
			if r.LatencyMS == nil {
				// Do not claim a continuous breach across unknown delays.
				e.started = 0
				continue
			}
			active = *r.LatencyMS >= 200
		case "cpu":
			target = 0
			active = p.ID == 2 && cpuSpike.active(elapsed)
		}
		if active {
			if e.started == 0 {
				e.started = r.At
			}
			continue
		}
		if e.started == 0 {
			continue
		}
		if r.At-e.started >= e.minDuration {
			source := p.Name
			if target != 0 {
				source += " → " + t.Name
			}
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO events (node_id,target_id,kind,message,started_at,resolved_at) VALUES (?,?,?,?,?,?)",
				p.ID, target, e.kind, source+" · "+e.label, e.started, r.At); err != nil {
				return err
			}
		}
		e.started = 0
	}
	return nil
}
