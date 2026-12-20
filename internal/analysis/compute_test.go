package analysis

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

func fixture(t testing.TB) (*sql.DB, Query) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "history.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	q := Query{
		Target: model.Target{ID: 1, Name: "入口延迟", Kind: "icmp", Host: "example.net", Family: 4, IntervalSec: 60},
		Nodes:  []model.Node{{ID: 1, Name: "东京节点", Price: 900, BillingMonths: 12}, {ID: 2, Name: "香港节点", Price: 250, BillingMonths: 1}},
		From:   time.Date(2026, 1, 15, 23, 0, 0, 0, beijing).Unix(),
		Step:   60, Settings: model.DefaultSettings(),
	}
	q.To = q.From + 5*60
	q.Settings.PeakStart, q.Settings.PeakEnd = "23:01", "00:10"
	execSQL(t, db, `INSERT INTO nodes(id,name,provider,region,config,price,billing_months,line,created_at)
		VALUES(1,'东京节点','甲','东京','',900,12,'优化',?),(2,'香港节点','乙','香港','',250,1,'国际',?)`, q.From, q.From)
	execSQL(t, db, `INSERT INTO targets (id,name,kind,host,port,path,family,interval_sec,enabled,authorized,created_at)
		VALUES(1,'入口延迟','icmp','example.net',0,'',4,60,1,1,?),
		(2,'下载','throughput','example.net',443,'/data',4,3600,1,1,?),
		(3,'其他入口','tcp','example.net',443,'',6,60,1,1,?)`, q.From, q.From, q.From)
	return db, q
}

func execSQL(t testing.TB, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.Exec(stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func schedule(t testing.TB, db *sql.DB, node, start, end, interval int64) {
	t.Helper()
	execSQL(t, db, `INSERT INTO schedules(node_id,target_id,started_at,ended_at,interval_sec) VALUES(?,1,?,?,?)`, node, start, end, interval)
}

func observe(t testing.TB, db *sql.DB, node, target, at int64, status string, lat, jitter, loss, mbps any) {
	t.Helper()
	execSQL(t, db, `INSERT INTO samples(node_id,target_id,at,status,latency_ms,jitter_ms,loss_pct,mbps)
		VALUES(?,?,?,?,?,?,?,?)`, node, target, at, status, lat, jitter, loss, mbps)
}

func compute(t testing.TB, db *sql.DB, q Query) Analysis {
	t.Helper()
	got, err := Compute(t.Context(), db, q)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func near(t testing.TB, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("got nil, want %v", want)
	}
	if math.IsNaN(*got) || math.Abs(*got-want) > 1e-8 {
		t.Fatalf("got %.12g, want %.12g", *got, want)
	}
}

func TestComputeSeparatesAttemptsGapsAndServices(t *testing.T) {
	db, q := fixture(t)
	base := q.From
	schedule(t, db, 1, base, 0, 60)
	schedule(t, db, 2, base, 0, 60)
	observe(t, db, 1, 1, base-1, "ok", 800, 15, 0, nil)
	observe(t, db, 1, 1, base, "ok", 30.12, 0.0, 0, nil)
	observe(t, db, 1, 1, base+60, "ok", 10, 4, 25, nil)
	observe(t, db, 1, 1, base+120, "failed", nil, nil, 100, nil)
	observe(t, db, 1, 1, base+180, "missing", nil, nil, nil, nil)
	observe(t, db, 1, 1, q.To, "ok", 800, 15, 0, nil)
	observe(t, db, 1, 3, base, "ok", 900, 15, nil, nil)
	observe(t, db, 1, 2, base, "ok", nil, nil, nil, 42)
	observe(t, db, 2, 2, base, "ok", nil, nil, nil, 150)

	full := compute(t, db, q)
	n := full.Nodes[0]
	m := n.Summary
	if full.Archived || len(n.Series) != 5 || m.OK != 2 || m.Failed != 1 || m.Missing != 2 {
		t.Fatalf("unexpected counts: %+v", m)
	}
	near(t, m.LatencyMS, 20.06)
	near(t, m.JitterMS, 2)
	near(t, m.LossPct, 125.0/3)
	near(t, m.Availability, 200.0/3)
	near(t, m.P50, 10)
	near(t, m.P95, 30.12)
	near(t, m.P99, 30.12)
	if m.AvgMbps != nil || m.PeakMbps != nil || n.Components["throughput"] != nil {
		t.Fatal("unselected service affected statistics")
	}
	if n.OffPeak.OK != 1 || n.Peak.OK != 1 || n.Peak.Failed != 1 || n.Peak.Missing != 2 {
		t.Fatal("peak window misclassified")
	}
	near(t, n.Series[0].LossPct, 0)
	near(t, n.Series[0].JitterMS, 0)
	near(t, n.Series[2].Availability, 0)
	for i := 3; i <= 4; i++ {
		if n.Series[i].Missing != 1 || n.Series[i].Availability != nil || n.Series[i].LatencyMS != nil || n.Series[i].LossPct != nil {
			t.Fatalf("gap %d is not empty", i)
		}
	}
	if n.MonthlyCost != 75 {
		t.Fatal("wrong monthly cost")
	}
	near(t, n.Components["latency"], 100*(1-20.06/300))
	near(t, n.Components["loss"], 0)
	near(t, n.Components["cost"], 62.5)
	near(t, n.Score, (25*100*(1-20.06/300)+10*96+25*200.0/3+10*62.5)/90)
	n2 := full.Nodes[1]
	if n2.Score != nil || n2.Summary.Availability != nil || n2.Summary.Missing != 5 {
		t.Fatal("unobserved node gained a score or availability")
	}
	near(t, n2.Components["cost"], 0)

	q.BandwidthTarget = &model.Target{ID: 2, Kind: "throughput", IntervalSec: 3600}
	combined := compute(t, db, q)
	m = combined.Nodes[0].Summary
	near(t, m.AvgMbps, 42)
	near(t, m.PeakMbps, 42)
	near(t, combined.Nodes[0].Series[0].AvgMbps, 42)
	m.AvgMbps, m.PeakMbps = nil, nil
	if !reflect.DeepEqual(m, n.Summary) {
		t.Fatal("secondary service changed primary statistics")
	}
	if combined.Nodes[1].Score != nil {
		t.Fatal("download alone should not rank a missing primary target")
	}
	near(t, combined.Nodes[1].Components["throughput"], 100)
}

func TestBandwidthAsPrimary(t *testing.T) {
	db, q := fixture(t)
	q.Target = model.Target{ID: 2, Kind: "throughput", IntervalSec: 3600}
	q.BandwidthTarget = &q.Target
	q.Step = hour
	q.To = q.From + 3*hour
	observe(t, db, 1, 2, q.From, "ok", nil, nil, nil, 100.25)
	observe(t, db, 1, 2, q.From+hour, "ok", nil, nil, nil, 30)
	observe(t, db, 1, 2, q.From+2*hour, "failed", nil, nil, nil, nil)
	a := compute(t, db, q)
	m := a.Nodes[0].Summary
	if a.BandwidthTarget != nil || m.OK != 2 || m.Failed != 1 || m.LatencyMS != nil || m.LossPct != nil || m.P50 != nil {
		t.Fatalf("bad primary throughput: %+v", m)
	}
	near(t, m.AvgMbps, 65.125)
	near(t, m.PeakMbps, 100.25)
	near(t, m.Availability, 200.0/3)
	near(t, a.Nodes[0].Peak.AvgMbps, 30)
	near(t, a.Nodes[0].OffPeak.AvgMbps, 100.25)
}

func TestScheduleBoundariesAndClippedAxis(t *testing.T) {
	db, q := fixture(t)
	start := q.From
	// Delayed assignment, two frequency changes with inactive time in between.
	schedule(t, db, 1, start+60, start+120, 30)
	schedule(t, db, 1, start+180, start+240, 60)
	schedule(t, db, 1, start+240, 0, 30)
	q.From += 23
	q.To -= 12
	n := compute(t, db, q).Nodes[0]
	if len(n.Series) != 5 || n.Series[0].At != start+23 || n.Series[1].At != start+60 || n.Series[4].At != start+240 {
		t.Fatal("axis is not clipped to requested range")
	}
	if n.Summary.Missing != 4 || n.Peak.Missing != 4 || n.OffPeak.Missing != 0 {
		t.Fatalf("expected 4 missing, got %+v", n.Summary)
	}
	for i, want := range []int64{0, 2, 0, 1, 1} {
		if n.Series[i].Missing != want {
			t.Fatalf("point %d has %d missing, want %d", i, n.Series[i].Missing, want)
		}
	}
	// Multiple explicit missing records cannot disappear in the estimate.
	observe(t, db, 1, 1, start+180, "missing", nil, nil, nil, nil)
	observe(t, db, 1, 1, start+220, "missing", nil, nil, nil, nil)
	updated := compute(t, db, q)
	if updated.Nodes[0].Series[3].Missing != 2 {
		t.Fatal("explicit misses were discarded")
	}
	if updated.Nodes[1].Summary.Missing != 0 {
		t.Fatal("inactive target reported missing")
	}
}

func TestPeakAcrossMidnight(t *testing.T) {
	db, q := fixture(t)
	q.To = q.From + 2*hour
	q.Step = hour
	schedule(t, db, 1, q.From, 0, 60)
	for _, offset := range []int64{59, 60, hour, hour + 599, hour + 600} {
		observe(t, db, 1, 1, q.From+offset, "ok", offset, nil, 0, nil)
	}
	n := compute(t, db, q).Nodes[0]
	if n.Peak.OK != 3 || n.OffPeak.OK != 2 || n.Peak.Missing != 66 || n.OffPeak.Missing != 49 {
		t.Fatalf("overnight split: peak %+v, off %+v", n.Peak, n.OffPeak)
	}
	near(t, n.Peak.P50, hour)
	near(t, n.OffPeak.P50, 59)
}

func TestComputeCancellation(t *testing.T) {
	db, q := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compute(ctx, db, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
