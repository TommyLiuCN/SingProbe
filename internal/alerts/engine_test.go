package alerts_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

var (
	testKey = bytes.Repeat([]byte{0xA3}, 32)
	// 00:00:00 on 2026-07-01 in Beijing.
	start = time.Date(2026, 6, 30, 16, 0, 0, 0, time.UTC).Unix()
)

type fixture struct {
	*alerts.Engine
	db *sql.DB
	t  *testing.T
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T, demo bool) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "alerts.sqlite"), demo)
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	e, err := alerts.New(db, testKey, demo)
	check(t, err)
	return &fixture{e, db, t}
}

func (f *fixture) node(name, expires string, at int64) int64 {
	f.t.Helper()
	n, _, err := store.SaveNode(f.t.Context(), f.db, 0, store.NodeInput{Name: name, BillingMonths: 1, Expires: expires}, at)
	check(f.t, err)
	return n.ID
}

func (f *fixture) target(name string, nodes ...int64) model.Target {
	f.t.Helper()
	target, err := store.SaveTarget(f.t.Context(), f.db, 0, model.Target{
		Name: name, Kind: "icmp", Host: fmt.Sprintf("monitor-%x.example.com", name), Family: 4, IntervalSec: 15,
		Enabled: true, Authorized: true, NodeIDs: nodes,
	}, start-3600)
	check(f.t, err)
	return target
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	_, err := f.db.ExecContext(f.t.Context(), query, args...)
	check(f.t, err)
}

func (f *fixture) sample(node, target, at int64, status string, latency, loss any) {
	f.t.Helper()
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", at, node)
	f.exec("INSERT INTO samples(node_id,target_id,at,status,latency_ms,loss_pct) VALUES(?,?,?,?,?,?)",
		node, target, at, status, latency, loss)
}

func (f *fixture) tick(at int64) {
	f.t.Helper()
	check(f.t, f.Evaluate(f.t.Context(), at))
}

func (f *fixture) active(expected ...string) {
	f.t.Helper()
	events, err := f.Events(f.t.Context(), 0, true, 100)
	check(f.t, err)
	var got []string
	for _, ev := range events {
		if ev.ID <= 0 || ev.ResolvedAt != 0 || ev.Message == "" || ev.StartedAt <= 0 {
			f.t.Fatal("invalid active event")
		}
		got = append(got, ev.Kind)
	}
	slices.Sort(expected)
	slices.Sort(got)
	if !slices.Equal(got, expected) {
		f.t.Fatalf("active %v, want %v", got, expected)
	}
}

func (f *fixture) pending(want int) {
	f.t.Helper()
	var got int
	check(f.t, f.db.QueryRow("SELECT count(*) FROM alert_outbox").Scan(&got))
	if got != want {
		f.t.Fatalf("pending %d, want %d", got, want)
	}
}

func TestRulesValidation(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	rules, err := f.Rules(ctx)
	check(t, err)
	if len(rules) != 7 {
		t.Fatal("expected seven rules")
	}
	if err := f.SetRules(ctx, rules[:6]); !errors.Is(err, alerts.ErrInvalid) {
		t.Fatal("incomplete rules accepted")
	}
	for _, invalid := range []model.Rule{
		{Kind: "unknown", Threshold: 5},
		{Kind: "loss", Threshold: 5}, // duplicates second rule
		{Kind: "latency", Threshold: 0},
		{Kind: "latency", Threshold: math.NaN()},
		{Kind: "latency", Threshold: 60001},
		{Kind: "latency", Threshold: 5, CooldownSec: -1},
		{Kind: "latency", Threshold: 5, CooldownSec: 604801},
	} {
		proposed := slices.Clone(rules)
		proposed[0] = invalid
		if err := f.SetRules(ctx, proposed); !errors.Is(err, alerts.ErrInvalid) {
			t.Fatalf("invalid rule accepted %v", invalid)
		}
	}
	for index, threshold := range map[int]float64{1: 101, 2: 60.2, 3: 100.1, 4: -1, 5: 0, 6: 365.5} {
		proposed := slices.Clone(rules)
		proposed[index].Threshold = threshold
		if err := f.SetRules(ctx, proposed); !errors.Is(err, alerts.ErrInvalid) {
			t.Fatalf("invalid threshold accepted at %d", index)
		}
	}
	got, err := f.Rules(ctx)
	check(t, err)
	if !reflect.DeepEqual(rules, got) {
		t.Fatal("invalid update changed settings")
	}
	rules[0].Enabled = false
	rules[2].Threshold = 120
	rules[6].Threshold = 0
	check(t, f.SetRules(ctx, rules))
	got, err = f.Rules(ctx)
	check(t, err)
	if !reflect.DeepEqual(rules, got) {
		t.Fatal("persisted rules differ")
	}
}

func TestLifecycle(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	n1 := f.node("香港", "2026-07-08", start-3600)
	n2 := f.node("东京", "", start-60)
	t1 := f.target("上海", n1, n2)
	t2 := f.target("广州", n1)
	f.exec(`UPDATE nodes SET system_json='{"cores":1,"memory_mb":1024,"disk_gb":10,"cpu_percent":90,"memory_percent":91,"disk_percent":99}'`)
	f.sample(n1, t1.ID, start, "ok", 200, 5)
	f.sample(n1, t2.ID, start, "failed", nil, 100)
	f.tick(start)
	f.tick(start + 1)
	kinds := []string{"expiry", "offline", "cpu", "memory", "disk", "latency", "loss", "loss", "failure"}
	f.active(kinds...)
	f.pending(0)
	one, err := f.Events(ctx, n2, false, 1)
	check(t, err)
	if len(one) != 1 || one[0].Kind != "offline" || one[0].TargetID != 0 {
		t.Fatal("node filter")
	}
	// Missing data leaves existing incidents untouched and never creates failures.
	f.sample(n1, t1.ID, start+15, "missing", nil, nil)
	f.sample(n1, t2.ID, start+15, "missing", nil, nil)
	f.tick(start + 15)
	f.active(kinds...)

	f.exec(`UPDATE nodes SET last_seen=?,system_json='{"cores":1,"memory_mb":1024,"disk_gb":10}'`, start+30)
	f.exec("UPDATE nodes SET expires='2026-08-08' WHERE id=?", n1)
	f.sample(n1, t1.ID, start+30, "ok", 10, 0)
	f.sample(n1, t2.ID, start+30, "ok", 50, 0)
	f.tick(start + 30)
	f.active()
	history, err := f.Events(ctx, 0, false, 0)
	check(t, err)
	if len(history) != len(kinds) {
		t.Fatalf("unexpected history %v", history)
	}
	for _, ev := range history {
		if ev.StartedAt != start || ev.ResolvedAt != start+30 {
			t.Fatalf("unexpected event times %v", ev)
		}
	}
	check(t, store.DeleteTarget(ctx, f.db, t1.ID))
	history, err = f.Events(ctx, n1, false, 0)
	check(t, err)
	for _, ev := range history {
		if ev.TargetID == t1.ID {
			t.Fatal("deleted target retained events")
		}
	}
	check(t, store.DeleteNode(ctx, f.db, n1))
	history, err = f.Events(ctx, 0, false, 0)
	check(t, err)
	if len(history) != 1 || history[0].NodeID != n2 {
		t.Fatal("node deletion did not cascade")
	}
}

func TestExpiryAndOfflineBoundary(t *testing.T) {
	f := setup(t, false)
	n := f.node("北京", "2026-07-08", start-60)
	f.tick(start - 1)
	f.active()
	f.tick(start)
	f.active("expiry", "offline")
	// Rotating the key must not claim a recovery before the first heartbeat.
	f.exec("UPDATE nodes SET key_changed_at=?,last_seen=0 WHERE id=?", start+1, n)
	f.tick(start + 1)
	f.active("expiry", "offline")
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+2, n)
	f.tick(start + 2)
	f.active("expiry")
	f.exec("UPDATE nodes SET key_changed_at=?,last_seen=0 WHERE id=?", start+3, n)
	f.tick(start + 62)
	f.active("expiry")
	f.tick(start + 63)
	f.active("expiry", "offline")
	f.exec("UPDATE nodes SET revoked=1 WHERE id=?", n)
	f.tick(start + 64)
	f.active("expiry")
	f.exec("UPDATE nodes SET expires='' WHERE id=?", n)
	f.tick(start + 65)
	f.active()
	events, err := f.Events(t.Context(), 0, false, 1)
	check(t, err)
	if len(events) != 1 || !strings.Contains(events[0].Message, "未确认恢复") {
		t.Fatal("revoke misreported as recovery")
	}

	f.node("到期", "2026-07-01", start+65)
	f.node("过期", "2026-06-30", start+65)
	f.tick(start + 65)
	f.active("expiry", "expiry")
	events, err = f.Events(t.Context(), 0, true, 2)
	check(t, err)
	if !strings.Contains(events[0].Message, "已于") || !strings.Contains(events[1].Message, "今日") {
		t.Fatal("expiry messages")
	}
}

func TestFreshObservationsOnly(t *testing.T) {
	f := setup(t, false)
	n := f.node("节点", "", start-3600)
	target := f.target("解析服务", n)
	f.sample(n, target.ID, start-120, "failed", nil, 100)
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start, n)
	f.tick(start)
	f.active()
	f.sample(n, target.ID, start, "ok", 230, nil)
	f.tick(start)
	f.active("latency")
	target.Enabled = false
	_, err := store.SaveTarget(t.Context(), f.db, target.ID, target, start+1)
	check(t, err)
	f.tick(start + 1)
	f.active()
	target.Enabled = true
	_, err = store.SaveTarget(t.Context(), f.db, target.ID, target, start+2)
	check(t, err)
	f.tick(start + 2)
	f.active() // Do not recycle a stale measurement from the old assignment.
	f.sample(n, target.ID, start+15, "ok", 280, nil)
	f.tick(start + 15)
	f.active("latency")
	rules, err := f.Rules(t.Context())
	check(t, err)
	rules[0].Enabled = false
	check(t, f.SetRules(t.Context(), rules))
	f.tick(start + 16)
	f.active()
}

func TestCooldownMigration(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE nodes(id INTEGER PRIMARY KEY);
        CREATE TABLE targets(id INTEGER PRIMARY KEY);
        INSERT INTO nodes VALUES(1);
        INSERT INTO targets VALUES(4);` + alerts.Schema + `
        INSERT INTO events(node_id,target_id,kind,message,started_at,resolved_at,notified_at) VALUES
            (1,4,'latency','first',1,2,1),(1,4,'latency','second',3,4,3),
            (1,4,'latency','muted',5,6,0),(1,4,'loss','muted',5,6,0),
            (1,0,'cpu','active',7,0,7);`)
	check(t, err)
	_, err = db.Exec(alerts.CooldownSchema)
	check(t, err)
	var count, latest int
	check(t, db.QueryRow("SELECT count(*) FROM alert_cooldowns").Scan(&count))
	check(t, db.QueryRow("SELECT notified_at FROM alert_cooldowns WHERE kind='latency'").Scan(&latest))
	if count != 2 || latest != 3 {
		t.Fatal("migration did not preserve the last notification for each scope")
	}
	_, err = db.Exec("DELETE FROM targets")
	check(t, err)
	check(t, db.QueryRow("SELECT count(*) FROM alert_cooldowns").Scan(&count))
	if count != 1 {
		t.Fatal("deleting target should preserve node-level state only")
	}
	_, err = db.Exec("DELETE FROM nodes")
	check(t, err)
	check(t, db.QueryRow("SELECT count(*) FROM alert_cooldowns").Scan(&count))
	if count != 0 {
		t.Fatal("dangling suppression state")
	}
}

func TestCooldownOutlivesEventHistory(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	n := f.node("测试", "", start-60)
	check(t, f.SetChannels(ctx, hook()))
	rules, err := f.Rules(ctx)
	check(t, err)
	const week = 7 * 24 * 60 * 60
	rules[2].CooldownSec = week
	check(t, f.SetRules(ctx, rules))
	f.tick(start)
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+1, n)
	f.tick(start + 1)
	f.pending(2)
	f.exec("DELETE FROM events WHERE resolved_at>0")
	f.pending(0)
	f.tick(start + week - 1)
	f.active("offline")
	f.pending(0)
	f.tick(start + week)
	f.pending(1)
}

func TestAtomicIncidentAndOutbox(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	f.node("测试", "", start-60)
	check(t, f.SetChannels(ctx, both()))
	f.exec(`CREATE TRIGGER test_error BEFORE INSERT ON alert_outbox WHEN NEW.channel='telegram'
        BEGIN SELECT RAISE(ABORT,'test queue failure'); END;`)
	if err := f.Evaluate(ctx, start); err == nil {
		t.Fatal("ignored queue failure")
	}
	f.active()
	f.pending(0)
	f.exec("DROP TRIGGER test_error")
	f.tick(start + 1)
	f.active("offline")
	f.pending(2)
}
