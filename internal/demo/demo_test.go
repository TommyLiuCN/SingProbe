package demo

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/analysis"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

// Beijing before 08:00 exercises the UTC date boundary too.
var testLaunch = time.Date(2026, time.December, 20, 3, 14, 0, 0, beijing).Unix()

func openDB(t testing.TB, demo bool) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite"), demo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSeedIsIsolatedAndAtomic(t *testing.T) {
	ctx := t.Context()
	live := openDB(t, false)
	if err := Seed(ctx, live, testLaunch); err == nil {
		t.Fatal("seeded a live database")
	}
	if err := Tick(ctx, live, testLaunch); err == nil {
		t.Fatal("updated a live database")
	}
	if got := count(t, live, "SELECT count(*) FROM nodes"); got != 0 {
		t.Fatalf("nodes on live: %d", got)
	}
	db := openDB(t, true)
	if err := Tick(ctx, db, testLaunch); err == nil {
		t.Fatal("tick initialized a database")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := Seed(cancelled, db, testLaunch); err == nil {
		t.Fatal("accepted cancelled initialization")
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_seed AFTER INSERT ON samples WHEN NEW.id>100
		BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, db, testLaunch); err == nil {
		t.Fatal("expected simulated insert failure")
	}
	for _, table := range []string{"nodes", "targets", "target_nodes", "schedules", "samples", "events"} {
		if got := count(t, db, "SELECT count(*) FROM "+table); got != 0 {
			t.Fatalf("%s survived rollback: %d", table, got)
		}
	}
}

func TestSeedAndResume(t *testing.T) {
	db := openDB(t, true)
	ctx := t.Context()
	now := testLaunch + 7
	if err := Seed(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.Nodes(ctx, db, now)
	if err != nil || len(nodes) != 3 {
		t.Fatalf("nodes: %+v %v", nodes, err)
	}
	for i, n := range nodes {
		if !n.Online || n.LastSeen != now || n.Name != fleet[i].Name || n.Line != fleet[i].Line || !strings.HasSuffix(n.System.Version, "-demo") {
			t.Errorf("unexpected node %d: %+v", i, n)
		}
	}
	if got := count(t, db, "SELECT count(*) FROM nodes WHERE token_hash IS NOT NULL"); got != 0 {
		t.Fatal("active agent credentials in demo")
	}
	targets, err := store.Targets(ctx, db)
	if err != nil || len(targets) != len(services) {
		t.Fatalf("targets: %+v %v", targets, err)
	}
	var expected int64
	for _, target := range targets {
		if len(target.NodeIDs) != len(nodes) || !strings.HasSuffix(target.Host, ".invalid") {
			t.Fatalf("target: %+v", target)
		}
		expected += int64(len(nodes)) * (history/int64(target.IntervalSec) + 1)
	}
	if got := count(t, db, "SELECT count(*) FROM schedules WHERE started_at=? AND ended_at=0", testLaunch-history); got != 27 {
		t.Fatalf("schedules: %d", got)
	}
	checkSamples := func(want int64) {
		t.Helper()
		if got := count(t, db, "SELECT count(*) FROM samples"); got != want {
			t.Fatalf("samples=%d want %d", got, want)
		}
	}
	checkSamples(expected)
	latest, err := store.LatestResults(ctx, db, 0)
	if err != nil || len(latest) != 27 {
		t.Fatalf("latest: %+v %v", latest, err)
	}
	for _, v := range latest {
		if v.At != testLaunch || v.Status != "ok" {
			t.Fatalf("sample: %+v", v)
		}
	}
	if got := count(t, db, "SELECT count(DISTINCT kind) FROM events WHERE resolved_at>started_at"); got != 4 {
		t.Fatalf("historical event types: %d", got)
	}
	if got := count(t, db, `SELECT count(*) FROM events e JOIN samples s ON e.node_id=s.node_id AND e.target_id=s.target_id AND e.resolved_at=s.at
		WHERE e.kind='failure' AND s.status!='ok'`); got != 0 {
		t.Fatalf("false recoveries: %d", got)
	}
	engine, err := alerts.New(db, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.Evaluate(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, "SELECT count(*) FROM events WHERE kind='expiry' AND node_id=3 AND resolved_at=0"); got != 1 {
		t.Fatalf("expected one expiry reminder, got %d", got)
	}
	if got := count(t, db, "SELECT count(*) FROM alert_outbox"); got != 0 {
		t.Fatalf("demo queued %d notifications", got)
	}

	t.Run("daily report", func(t *testing.T) {
		report, err := analysis.Compute(ctx, db, analysis.Query{
			Demo: true, From: now - day, To: now, Nodes: nodes, Target: targets[0],
			BandwidthTarget: &targets[1], Settings: model.DefaultSettings(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if !report.Demo || len(report.Nodes) != 3 {
			t.Fatal("bad demo report")
		}
		for i, n := range report.Nodes {
			m := n.Summary
			if m.OK+m.Failed+m.Missing != day/minute || m.Missing != [3]int64{0, 0, 2}[i] || m.Failed != [3]int64{0, 2, 8}[i] {
				t.Fatalf("%s: wrong sample counts %+v", n.Node.Name, m)
			}
			if n.Peak.LatencyMS == nil || n.OffPeak.LatencyMS == nil || *n.Peak.LatencyMS <= *n.OffPeak.LatencyMS ||
				m.LossPct == nil || m.JitterMS == nil || m.Availability == nil || m.P99 == nil ||
				m.AvgMbps == nil || m.PeakMbps == nil || *m.AvgMbps >= *m.PeakMbps || n.Score == nil || n.MonthlyCost != [3]float64{98, 58, 23}[i] {
				t.Fatalf("%s: incomplete metrics %+v", n.Node.Name, m)
			}
			t.Logf("%s peak=%.1f off-peak=%.1f ms, loss=%.2f%%, availability=%.2f%%, speed=%.1f Mbps, score=%.1f",
				n.Node.Name, *n.Peak.LatencyMS, *n.OffPeak.LatencyMS, *m.LossPct, *m.Availability, *m.AvgMbps, *n.Score)
		}
	})

	// Repeated calls, an out-of-order tick, and a sub-minute update must
	// not duplicate samples or change the original schedule.
	for _, at := range []int64{now, now - 15, now + 15} {
		if err := Tick(ctx, db, at); err != nil {
			t.Fatal(err)
		}
		checkSamples(expected)
	}
	if got := count(t, db, "SELECT min(last_seen) FROM nodes"); got != now+15 {
		t.Fatalf("last_seen=%d", got)
	}
	if err := Tick(ctx, db, now+minute); err != nil {
		t.Fatal(err)
	}
	checkSamples(expected + 3)

	// A restart adds the nine outstanding ICMP slots and the first TCP,
	// TLS and TCP v6 slots. Inter-sample jitter spans the restart.
	after := now + 10*minute
	if err := Seed(ctx, db, after); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, db, after); err != nil {
		t.Fatal(err)
	}
	checkSamples(expected + 3*(10+3))
	var jitter float64
	if err := db.QueryRow("SELECT jitter_ms FROM samples WHERE target_id=3 AND node_id=1 ORDER BY at DESC LIMIT 1").Scan(&jitter); err != nil {
		t.Fatal(err)
	}
	a := fleet[0].observation(services[2], testLaunch, testLaunch)
	b := fleet[0].observation(services[2], testLaunch+10*minute, testLaunch)
	if want := round(math.Abs(*a.LatencyMS - *b.LatencyMS)); jitter != want {
		t.Fatalf("jitter=%f want %f", jitter, want)
	}

	t.Run("live incident and recovery", func(t *testing.T) {
		outage := fleet[2].outage
		start := testLaunch + outage.period - outage.ago
		for _, at := range []int64{start, start + minute, start + outage.duration} {
			if err := Tick(ctx, db, at); err != nil {
				t.Fatal(err)
			}
			if err := engine.Evaluate(ctx, at); err != nil {
				t.Fatal(err)
			}
		}
		if got := count(t, db, `SELECT count(*) FROM events WHERE node_id=3 AND target_id=1
			AND kind='failure' AND started_at=? AND resolved_at=?`, start, start+outage.duration); got != 1 {
			t.Fatalf("expected exactly one live incident and recovery, got %d", got)
		}
		if got := count(t, db, "SELECT count(*) FROM alert_outbox"); got != 0 {
			t.Fatalf("queued %d real notifications", got)
		}
	})
}

func TestProtocolSemantics(t *testing.T) {
	p := fleet[2]
	for _, target := range services {
		got := p.observation(target, testLaunch, testLaunch)
		if !reflect.DeepEqual(got, p.observation(target, testLaunch, testLaunch)) {
			t.Fatalf("%s is not deterministic", target.Kind)
		}
		if got.Status != "ok" || got.Reason != "" {
			t.Fatalf("expected success: %+v", got)
		}
		if (got.LossPct != nil) != (target.Kind == "icmp") {
			t.Fatalf("loss mixed with %s", target.Kind)
		}
		if target.Kind == "throughput" {
			if got.Mbps == nil || *got.Mbps <= 0 || got.Bytes != target.MaxBytes || got.LatencyMS != nil {
				t.Fatalf("download: %+v", got)
			}
		} else if got.LatencyMS == nil || *got.LatencyMS <= 0 || got.Mbps != nil || got.Bytes != 0 {
			t.Fatalf("latency: %+v", got)
		}
		if target.Kind == "trace" {
			if len(got.Hops) != 7 || got.Hops[2].IP != "" || got.Hops[2].LatencyMS != nil || *got.Hops[6].LatencyMS != *got.LatencyMS {
				t.Fatalf("path: %+v", got)
			}
		}
	}
	icmp := services[0]
	missing := p.observation(icmp, testLaunch-busy.ago, testLaunch)
	if missing.Status != "missing" || missing.LossPct != nil || missing.LatencyMS != nil || missing.Reason != "busy" {
		t.Fatalf("missing: %+v", missing)
	}
	at := testLaunch - p.outage.ago
	failed := p.observation(icmp, at, testLaunch)
	if failed.Status != "failed" || failed.LossPct == nil || *failed.LossPct != 100 || failed.LatencyMS != nil || failed.Reason != "timeout" {
		t.Fatalf("failure: %+v", failed)
	}
	if got := p.observation(icmp, at+p.outage.duration, testLaunch); got.Status != "ok" {
		t.Fatalf("recovery: %+v", got)
	}
	drop := p.observation(icmp, testLaunch-p.loss.ago, testLaunch)
	if drop.Status != "ok" || drop.LossPct == nil || (*drop.LossPct != 33.33 && *drop.LossPct != 66.67) || (drop.JitterMS == nil) != (*drop.LossPct == 66.67) {
		t.Fatalf("partial loss: %+v", drop)
	}
}

func TestBeijingPeakAndRenewal(t *testing.T) {
	const date = "2026-12-26"
	p := fleet[2]
	next := time.Date(2026, time.December, 27, 0, 0, 0, 0, beijing).Unix()
	if _, expiry := p.machine(next-1, testLaunch); expiry != date {
		t.Fatalf("renewed before end of day: %s", expiry)
	}
	if _, expiry := p.machine(next, testLaunch); expiry != "2027-12-26" {
		t.Fatalf("did not renew on new date: %s", expiry)
	}
	launch := time.Date(2027, time.January, 9, 3, 0, 0, 0, beijing).Unix()
	for month, want := range map[time.Month]string{time.February: "2027-02-28", time.March: "2027-03-31"} {
		at := time.Date(2027, month, 1, 0, 0, 0, 0, beijing).Unix()
		if _, expiry := fleet[0].machine(at, launch); expiry != want {
			t.Fatalf("monthly renewal=%s want %s", expiry, want)
		}
	}
	midnight := time.Date(2026, time.December, 20, 0, 0, 0, 0, beijing).Unix()
	if peak(midnight+21*hour) != 1 || peak(midnight+17*hour) != 0 || peak(midnight) != 0 {
		t.Fatal("peak zone differs from Beijing")
	}
	for _, p := range fleet {
		var congestion float64
		for i := range int64(24) {
			at := midnight + i*day
			before, _ := p.route(at + 15*hour)
			during, _ := p.route(at + 21*hour)
			congestion += during - before
		}
		if congestion/24 < p.evening*.55 {
			t.Fatalf("node %s peak Δ=%.1f", p.Name, congestion/24)
		}
	}
}

func BenchmarkSeed(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		path := filepath.Join(dir, fmt.Sprintf("%d.sqlite", i))
		db, err := store.Open(path, true)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		err = Seed(b.Context(), db, testLaunch)
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
		reportBytes := func(name, suffix string) {
			info, err := os.Stat(path + suffix)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(info.Size()), name)
		}
		reportBytes("main-B", "")
		reportBytes("wal-B", "-wal")
		reportBytes("shm-B", "-shm")
		if err := db.Close(); err != nil {
			b.Fatal(err)
		}
		reportBytes("checkpointed-B", "")
		b.StartTimer()
	}
}

func BenchmarkTick(b *testing.B) {
	db := openDB(b, true)
	if err := Seed(b.Context(), db, testLaunch); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for at := testLaunch + 15; b.Loop(); at += 15 {
		if err := Tick(b.Context(), db, at); err != nil {
			b.Fatal(err)
		}
	}
}
