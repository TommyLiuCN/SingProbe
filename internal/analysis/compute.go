package analysis

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/singprobe/singprobe/internal/model"
)

// Compute loads each requested service independently. A secondary download
// target supplies only rates, never extra attempts or percentile votes.
func Compute(ctx context.Context, db *sql.DB, q Query) (Analysis, error) {
	w, err := q.normalize()
	if err != nil {
		return Analysis{}, err
	}
	a := Analysis{From: q.From, To: q.To, Step: q.Step, Target: q.Target, BandwidthTarget: q.BandwidthTarget,
		Demo: q.Demo, Settings: q.Settings, Nodes: make([]NodeAnalysis, 0, len(q.Nodes))}
	// Keep a high-water mark of completed retention sweeps. Lengthening
	// retention later cannot restore data that was previously deleted.
	if err := db.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM metadata WHERE key='analysis_retained_from'),0)").Scan(&a.RetainedFrom); err != nil {
		return Analysis{}, err
	}
	for _, n := range q.Nodes {
		result, archived, err := computeNode(ctx, db, &q, w, n, a.RetainedFrom)
		if err != nil {
			return Analysis{}, fmt.Errorf("分析节点 %d: %w", n.ID, err)
		}
		a.Nodes = append(a.Nodes, result)
		a.Archived = a.Archived || archived
	}
	return a, nil
}

type timeline struct {
	q              *Query
	w              window
	all, peak, off bucket
	active         bucket
	series         []Point
	expected       []int64
	downloads      []totals
	archived       bool
	retainedFrom   int64
}

func computeNode(ctx context.Context, db *sql.DB, q *Query, w window, node model.Node, retainedFrom int64) (NodeAnalysis, bool, error) {
	n := q.index(q.To-1) + 1
	t := timeline{q: q, w: w, retainedFrom: retainedFrom, series: make([]Point, 0, n), expected: make([]int64, n)}
	if err := t.schedules(ctx, db, node.ID); err != nil {
		return NodeAnalysis{}, false, err
	}
	if q.BandwidthTarget != nil {
		t.downloads = make([]totals, n)
		if err := t.scan(ctx, db, node.ID, *q.BandwidthTarget, true); err != nil {
			return NodeAnalysis{}, false, err
		}
	}
	if err := t.scan(ctx, db, node.ID, q.Target, false); err != nil {
		return NodeAnalysis{}, false, err
	}
	for int64(len(t.series)) < n {
		t.finishPoint()
	}
	result := NodeAnalysis{Node: node, Series: t.series, Summary: t.all.metrics(), Peak: t.peak.metrics(), OffPeak: t.off.metrics()}
	result.score(q.Settings.Weights)
	return result, t.archived, ctx.Err()
}

// Each service is read in a single SQLite statement, so a simultaneous
// maintenance commit cannot cause missing or double-counted measurements.
// The index order permits merging the streams without a temporary sort.
const seriesSQL = `
	SELECT at, status, latency_ms, jitter_ms, loss_pct, mbps, NULL
	FROM samples WHERE node_id=? AND target_id=? AND at>=? AND at<?
	UNION ALL
	SELECT at, 'archived', NULL, NULL, NULL, NULL, data
	FROM hourly WHERE node_id=? AND target_id=? AND at>=? AND at<?
	ORDER BY at`

func (t *timeline) scan(ctx context.Context, db *sql.DB, node int64, target model.Target, secondary bool) error {
	q := t.q
	from := max(q.From, t.retainedFrom)
	if from >= q.To {
		return nil
	}
	rows, err := db.QueryContext(ctx, seriesSQL, node, target.ID, from, q.To,
		node, target.ID, from/hour*hour, q.To)
	if err != nil {
		return err
	}
	defer rows.Close()
	var s sample
	var at int64
	var blob []byte
	var vote [1]float64
	for rows.Next() {
		if err := rows.Scan(&at, &s.status, &s.latency, &s.jitter, &s.loss, &s.mbps, &blob); err != nil {
			return err
		}
		if s.status == "archived" {
			err = readHour(blob, func(offset int64, m *totals, votes []float64) {
				when := at + offset
				if when >= from && when < q.To {
					t.archived = true
					t.add(when, m, votes, true, secondary, target.Kind)
				}
			})
			if err != nil {
				return err
			}
			continue
		}
		var m totals
		if m.add(s) {
			vote[0] = s.latency.Float64
		}
		t.add(at, &m, vote[:m.latency.n], false, secondary, target.Kind)
	}
	return rows.Err()
}

func (t *timeline) add(at int64, m *totals, votes []float64, archived, secondary bool, kind string) {
	i := t.q.index(at)
	if kind != "throughput" {
		m.mbps = measure{}
		m.peakMbps = 0
	} else {
		m.latency, m.jitter, m.loss = measure{}, measure{}, measure{}
		votes = nil
	}
	part := &t.off
	if t.w.contains(at) {
		part = &t.peak
	}
	t.all.merge(m, secondary)
	part.merge(m, secondary)
	if secondary {
		t.downloads[i].merge(m, true)
		return
	}
	for int64(len(t.series)) < i {
		t.finishPoint()
	}
	t.active.merge(m, false)
	t.all.delays.add(votes, archived)
	part.delays.add(votes, archived)
	t.active.delays.add(votes, archived)
}

// Timestamps are ordered. Retire each point immediately instead of keeping
// an entire year of per-point latency distributions in memory.
func (t *timeline) finishPoint() {
	i := int64(len(t.series))
	at, _ := t.q.bounds(i)
	t.active.expected = t.expected[i]
	if t.downloads != nil {
		t.active.merge(&t.downloads[i], true)
	}
	t.series = append(t.series, Point{At: at, Metrics: t.active.metrics()})
	t.active = bucket{}
}

func (t *timeline) schedules(ctx context.Context, db *sql.DB, node int64) error {
	q := t.q
	rows, err := db.QueryContext(ctx, `SELECT started_at,ended_at,interval_sec FROM schedules
		WHERE node_id=? AND target_id=? AND started_at<? AND (ended_at=0 OR ended_at>?)`,
		node, q.Target.ID, q.To, q.From)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var start, end, interval int64
		if err := rows.Scan(&start, &end, &interval); err != nil {
			return err
		}
		if interval <= 0 {
			return ErrInvalidQuery
		}
		if end == 0 {
			end = q.To
		}
		t.expect(start, end, interval)
		found = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found && q.Demo {
		// Simulated targets have a single fixed cadence and no live agent.
		var start int64
		err := db.QueryRowContext(ctx, `SELECT max(n.created_at,t.created_at)
			FROM nodes n,targets t WHERE n.id=? AND t.id=?`, node, q.Target.ID).Scan(&start)
		if err != nil {
			return err
		}
		t.expect(start, q.To, int64(q.Target.IntervalSec))
	}
	return nil
}

// Count only full intervals of active schedules. The phase of a probe's
// local scheduler is unknown; each displayed window has its own estimate.
func (t *timeline) expect(start, end, interval int64) {
	q := t.q
	start, end = max(start, q.From, t.retainedFrom), min(end, q.To)
	if start >= end {
		return
	}
	peak := t.w.duration(start, end)
	t.all.expected += (end - start) / interval
	t.peak.expected += peak / interval
	t.off.expected += (end - start - peak) / interval
	for i, last := q.index(start), q.index(end-1); i <= last; i++ {
		from, to := q.bounds(i)
		t.expected[i] += (min(to, end) - max(from, start)) / interval
	}
}
