package store

import (
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
)

const baseTime int64 = 1790000000

func testDB(t testing.TB) *sql.DB {
	t.Helper()
	name := "测试 ?mode=ro&.db"
	if runtime.GOOS == "windows" {
		name = "测试 #mode=ro%26.db" // Windows forbids '?' in file names.
	}
	db, err := Open(filepath.Join(t.TempDir(), name), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustCount(t *testing.T, db *sql.DB, query string, n int, args ...any) {
	t.Helper()
	var actual int
	if err := db.QueryRow(query, args...).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if actual != n {
		t.Fatalf("%s: got %d, want %d", query, actual, n)
	}
}

func newNode(t testing.TB, db *sql.DB) (model.Node, string) {
	t.Helper()
	node, token, err := SaveNode(t.Context(), db, 0, NodeInput{Name: "香港 01", Price: 99, BillingMonths: 3}, baseTime)
	if err != nil {
		t.Fatal(err)
	}
	return node, token
}

func targetFor(id int64) model.Target {
	return model.Target{Name: "服务 A", Kind: "tcp", Host: "SERVICE.example.com", Port: 443, Family: 4, IntervalSec: 15, Enabled: true, Authorized: true, NodeIDs: []int64{id}}
}

func TestTransactionalMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	v2 := []string{monitoringSQL, alerts.Schema}
	if err = migrate(ctx, db, false, v2); err != nil {
		t.Fatal(err)
	}
	n, _ := newNode(t, db)
	_, err = db.Exec("INSERT INTO events(node_id,kind,message,started_at,notified_at) VALUES(?,'cpu','hot',?,?)", n.ID, baseTime, baseTime+1)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(ctx, db, false, append(v2, "CREATE TABLE tentative(x); NOT VALID;")); err == nil {
		t.Fatal("bad migration accepted")
	}
	mustCount(t, db, "SELECT count(*) FROM sqlite_schema WHERE name='tentative'", 0)
	mustCount(t, db, "SELECT count(*) FROM schema_migrations", 2)
	db.Close()
	if _, err = Open(path, true); !errors.Is(err, ErrMode) {
		t.Fatalf("mixed modes: %v", err)
	}
	for i := 0; i < 2; i++ {
		db, err = Open(path, false)
		if err != nil {
			t.Fatal(err)
		}
		mustCount(t, db, "SELECT count(*) FROM schema_migrations", 3)
		mustCount(t, db, "SELECT count(*) FROM alert_cooldowns WHERE notified_at=?", 1, baseTime+1)
		mustCount(t, db, "PRAGMA foreign_keys", 1)
		db.Close()
	}
	if _, err = Open("", true); err == nil {
		t.Fatal("empty database name")
	}
}

func TestNodeInputAndKeyLifecycle(t *testing.T) {
	db := testDB(t)
	ctx := t.Context()
	n, token := newNode(t, db)
	if token == "" || n.Online || n.Revoked {
		t.Fatal("initial state")
	}
	mustCount(t, db, "SELECT COUNT(*) FROM nodes WHERE token_hash=? AND length(token_hash)=32", 1, tokenHash(token))
	for _, m := range []NodeInput{
		{Name: "", BillingMonths: 1}, {Name: "ok", BillingMonths: 0}, {Name: "ok", BillingMonths: 1, Price: -1},
		{Name: "ok", BillingMonths: 1, Expires: "2025-02-29"}, {Name: "ok", BillingMonths: 1, Config: strings.Repeat("字", 257)},
		{Name: "\u202eA", BillingMonths: 1}, {Name: "ok", BillingMonths: 2, Price: math.NaN()},
	} {
		if _, _, err := SaveNode(ctx, db, n.ID, m, baseTime); !errors.Is(err, ErrInvalid) {
			t.Errorf("node accepted %+v", m)
		}
	}
	edited, secret, err := SaveNode(ctx, db, n.ID, NodeInput{Name: "  node  ", BillingMonths: 12, Price: 14, Expires: "2028-02-29"}, baseTime)
	if err != nil || secret != "" || edited.Name != "node" {
		t.Fatal(edited, err)
	}
	h := model.Heartbeat{System: model.System{OS: "Linux", Cores: 2, MemoryMB: 1024, CPUPercent: 12.5}}
	if _, err := Heartbeat(ctx, db, token, h, baseTime); err != nil {
		t.Fatal(err)
	}
	if _, err := Heartbeat(ctx, db, token, h, baseTime+1); !errors.Is(err, ErrRate) {
		t.Fatal(err)
	}
	for _, offset := range []int64{0, 59, 60, 61} {
		list, err := Nodes(ctx, db, baseTime+offset)
		if err != nil || len(list) != 1 || list[0].Online != (offset < model.OfflineSec) || list[0].System != h.System {
			t.Fatal(list, err)
		}
	}
	next, err := ChangeKey(ctx, db, n.ID, false)
	if err != nil || next == token || next == "" {
		t.Fatal("rotation failed", err)
	}
	if _, err = Heartbeat(ctx, db, token, h, baseTime+15); !errors.Is(err, ErrAuth) {
		t.Fatal("old token valid")
	}
	if _, err = Heartbeat(ctx, db, next, h, baseTime+15); err != nil {
		t.Fatal(err)
	}
	if key, err := ChangeKey(ctx, db, n.ID, true); err != nil || key != "" {
		t.Fatal("revoke failed")
	}
	if _, err = Heartbeat(ctx, db, next, h, baseTime+30); !errors.Is(err, ErrAuth) {
		t.Fatal("revoked token valid")
	}
	if err = DeleteNode(ctx, db, n.ID); err != nil {
		t.Fatal(err)
	}
	if err = DeleteNode(ctx, db, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	again, _ := newNode(t, db)
	if again.ID <= n.ID {
		t.Fatal("node ID was reused")
	}
}

func TestScheduleEditAndLimits(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	n, _ := newNode(t, db)
	second, _ := newNode(t, db)
	a, err := SaveTarget(ctx, db, 0, targetFor(n.ID), baseTime)
	if err != nil || a.Host != "service.example.com" {
		t.Fatal(a, err)
	}
	dup := targetFor(n.ID)
	dup.NodeIDs = []int64{second.ID, n.ID}
	if _, err = SaveTarget(ctx, db, 0, dup, baseTime); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate allowed")
	}
	mustCount(t, db, "SELECT count(*) FROM targets", 1)
	a.Name = "renamed"
	a.NodeIDs = []int64{n.ID, second.ID}
	if _, err = SaveTarget(ctx, db, a.ID, a, baseTime+10); err != nil {
		t.Fatal(err)
	}
	a.IntervalSec = 30
	a.NodeIDs = []int64{second.ID}
	if _, err = SaveTarget(ctx, db, a.ID, a, baseTime+20); err != nil {
		t.Fatal(err)
	}
	a.Enabled = false
	if _, err = SaveTarget(ctx, db, a.ID, a, baseTime+30); err != nil {
		t.Fatal(err)
	}
	mustCount(t, db, "SELECT count(*) FROM schedules", 3)
	mustCount(t, db, "SELECT count(*) FROM schedules WHERE ended_at=0", 0)
	mustCount(t, db, "SELECT count(*) FROM schedules WHERE ended_at=? AND interval_sec=15", 2, baseTime+20)
	for _, f := range []func(*model.Target){
		func(v *model.Target) { v.NodeIDs = nil }, func(v *model.Target) { v.NodeIDs = []int64{n.ID, n.ID} },
		func(v *model.Target) { v.Port = 1234 }, func(v *model.Target) { v.ID++ }, func(v *model.Target) { v.NodeIDs = []int64{9999} },
		func(v *model.Target) { v.Authorized = false }, func(v *model.Target) { v.Kind = "unknown" },
	} {
		bad := a
		f(&bad)
		if _, err = SaveTarget(ctx, db, a.ID, bad, baseTime+40); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}
	list, err := Targets(ctx, db)
	if err != nil || len(list) != 1 || list[0].Name != "renamed" || len(list[0].NodeIDs) != 1 || list[0].NodeIDs[0] != second.ID {
		t.Fatal(list, err)
	}
	if err = DeleteTarget(ctx, db, a.ID); err != nil {
		t.Fatal(err)
	}
	mustCount(t, db, "SELECT count(*) FROM schedules", 0)
	b := targetFor(n.ID)
	b.Kind = "throughput"
	b.IntervalSec = 3600
	b.MaxBytes = 65536
	for i, path := range []string{"/a", "/b", "/c"} {
		b.Path = path
		_, err := SaveTarget(ctx, db, 0, b, baseTime)
		if (err == nil) != (i < 2) {
			t.Fatal(i, err)
		}
	}
}

func TestConcurrentAssignmentCap(t *testing.T) {
	db := testDB(t)
	n, _ := newNode(t, db)
	var group sync.WaitGroup
	for port := 1024; port < 1060; port++ {
		group.Go(func() {
			v := targetFor(n.ID)
			v.Port = port
			_, err := SaveTarget(t.Context(), db, 0, v, baseTime)
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Error(err)
			}
		})
	}
	group.Wait()
	mustCount(t, db, "SELECT count(*) FROM targets", 32)
	mustCount(t, db, "SELECT count(*) FROM target_nodes", 32)
}

func TestResultsAreIsolatedAndOrdered(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	n, key := newNode(t, db)
	other, _ := newNode(t, db)
	a, err := SaveTarget(ctx, db, 0, targetFor(n.ID), baseTime)
	if err != nil {
		t.Fatal(err)
	}
	b, err := SaveTarget(ctx, db, 0, targetFor(other.ID), baseTime)
	if err != nil {
		t.Fatal(err)
	}
	latency := 32.3
	h := model.Heartbeat{Results: []model.Result{
		{TargetID: b.ID, Status: "ok", At: baseTime + 30, LatencyMS: &latency},
		{TargetID: a.ID, Status: "ok", At: baseTime - 1, LatencyMS: &latency},
		{TargetID: a.ID, Status: "failed", Reason: "timeout", At: baseTime + 430},
		{TargetID: a.ID, Status: "ok", At: baseTime + 30, LatencyMS: &latency},
		{TargetID: a.ID, Status: "missing", Reason: "unsupported", At: baseTime + 15},
		{TargetID: a.ID, Status: "failed", Reason: "connect", At: baseTime},
		{TargetID: a.ID, Status: "failed", Reason: "connect", At: baseTime + 1},
		{TargetID: a.ID, Status: "failed", Reason: "connect", At: baseTime + 30},
		{TargetID: a.ID, Status: "invalid", At: baseTime + 45},
	}}
	for i := 0; i < 2; i++ {
		plan, err := Heartbeat(ctx, db, key, h, baseTime+30+int64(i)*5)
		if err != nil || plan.NodeID != n.ID || len(plan.Targets) != 1 || plan.Targets[0].ID != a.ID || len(plan.Targets[0].NodeIDs) != 0 {
			t.Fatal(plan, err)
		}
		mustCount(t, db, "SELECT count(*) FROM samples", 3)
	}
	out, err := LatestResults(ctx, db, 0)
	if err != nil || len(out) != 1 || out[0].Status != "ok" || *out[0].LatencyMS != latency || out[0].NodeID != n.ID {
		t.Fatal(out, err)
	}
	if list, err := LatestResults(ctx, db, other.ID); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	a.Enabled = false
	if _, err = SaveTarget(ctx, db, a.ID, a, baseTime+60); err != nil {
		t.Fatal(err)
	}
	h.Results = []model.Result{{TargetID: a.ID, Status: "ok", At: baseTime + 75, LatencyMS: &latency}}
	plan, err := Heartbeat(ctx, db, key, h, baseTime+75)
	if err != nil || len(plan.Targets) != 0 {
		t.Fatal(plan, err)
	}
	mustCount(t, db, "SELECT count(*) FROM samples", 3)
	if err = DeleteNode(ctx, db, n.ID); err != nil {
		t.Fatal(err)
	}
	mustCount(t, db, "SELECT count(*) FROM samples", 0)
}

func TestResultSemantics(t *testing.T) {
	v := 23.3
	loss := 100.0
	base := model.Result{At: baseTime, Status: "ok", LatencyMS: &v}
	task := model.Target{Kind: "tcp", Family: 4}
	for _, c := range []struct {
		kind string
		r    model.Result
		want bool
	}{
		{"tcp", base, true}, {"icmp", base, false}, {"trace", base, false}, {"throughput", base, false},
		{"trace", model.Result{At: baseTime, Status: "ok", LatencyMS: &v, Hops: []model.Hop{{TTL: 1, IP: "10.0.0.1", LatencyMS: &v}}}, false},
		{"trace", model.Result{At: baseTime, Status: "ok", LatencyMS: &v, Hops: []model.Hop{{TTL: 1, IP: "1.1.1.1", LatencyMS: &v}}}, true},
		{"icmp", model.Result{At: baseTime, Status: "failed", LossPct: &loss, Reason: "timeout"}, true},
		{"icmp", model.Result{At: baseTime, Status: "ok", LossPct: &loss, LatencyMS: &v}, false},
		{"tcp", model.Result{At: baseTime, Status: "failed", LossPct: &loss, Reason: "timeout"}, false},
		{"tcp", model.Result{At: baseTime, Status: "missing", Reason: "unsafe_target", LatencyMS: &v}, false},
		{"tcp", model.Result{At: baseTime, Status: "failed", Reason: "reflected content"}, false},
		{"throughput", model.Result{At: baseTime, Status: "ok", Bytes: 65536, Mbps: &v}, true},
		{"throughput", model.Result{At: baseTime, Status: "ok", Bytes: 100, Mbps: &v}, false},
	} {
		task.Kind = c.kind
		if c.kind == "throughput" {
			task.MaxBytes = 65536
		}
		if validResult(task, c.r, baseTime) != c.want {
			t.Errorf("unexpected status for %+v", c)
		}
	}
}

func TestSettingsValidation(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	s, err := Settings(ctx, db)
	if err != nil || s != model.DefaultSettings() {
		t.Fatal(s, err)
	}
	s.PeakStart = "21:15"
	s.PeakEnd = "00:40"
	if err = SaveSettings(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(*model.Settings){
		func(s *model.Settings) { s.Weights = model.Weights{} }, func(s *model.Settings) { s.Weights.Jitter = 101 },
		func(s *model.Settings) { s.PeakEnd = s.PeakStart }, func(s *model.Settings) { s.PeakStart = "24:45" },
		func(s *model.Settings) { s.RawDays = 91 }, func(s *model.Settings) { s.AggregateDays = s.RawDays - 1 },
	} {
		bad := s
		f(&bad)
		if err = SaveSettings(ctx, db, bad); !errors.Is(err, ErrInvalid) {
			t.Error("invalid settings accepted")
		}
	}
	got, err := Settings(ctx, db)
	if err != nil || got != s {
		t.Fatal(got, err)
	}
}
