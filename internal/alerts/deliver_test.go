package alerts_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestDurableFiringAndRecovery(t *testing.T) {
	ctx := t.Context()
	f := setup(t, false)
	check(t, f.SetChannels(ctx, both()))
	n := f.node("香港", "", start-60)
	f.tick(start)
	f.pending(2)
	f.tick(start + 1)
	f.pending(2)
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+2, n)
	f.tick(start + 2)
	f.pending(4)
	// Simulate process restart after recording both transitions.
	e, err := alerts.New(f.db, testKey, false)
	check(t, err)
	phases := []string{"firing", "resolved"}
	calls := 0
	e.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 4 {
			t.Fatal("duplicate delivery")
		}
		phase := phases[(calls-1)/2]
		id := "event-1-" + phase
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-SingProbe-Delivery") != id {
			t.Fatal("HTTP headers")
		}
		body, err := io.ReadAll(r.Body)
		check(t, err)
		if strings.Contains(string(body), fakeBot) || strings.Contains(string(body), hookURL) {
			t.Fatal("secret included in message body")
		}
		switch r.URL.Host {
		case "notify.example.com":
			var msg struct {
				Status     string      `json:"status"`
				DeliveryID string      `json:"delivery_id"`
				Event      model.Event `json:"event"`
			}
			check(t, json.Unmarshal(body, &msg))
			if r.URL.String() != hookURL || msg.DeliveryID != id || msg.Status != phase || msg.Event.Kind != "offline" || msg.Event.NodeID != n || msg.Event.StartedAt != start {
				t.Fatal("webhook envelope")
			}
			if (msg.Event.ResolvedAt != 0) != (phase == "resolved") {
				t.Fatal("recovery order")
			}
			return reply(204, ""), nil
		case "api.telegram.org":
			var msg struct {
				Chat string `json:"chat_id"`
				Text string `json:"text"`
			}
			check(t, json.Unmarshal(body, &msg))
			if r.URL.Path != "/bot"+fakeBot+"/sendMessage" || msg.Chat != fakeChat || !strings.Contains(msg.Text, "香港") || !strings.Contains(msg.Text, "2026-07-01") || strings.Contains(msg.Text, "恢复") != (phase == "resolved") {
				t.Fatal("Telegram envelope")
			}
			return reply(200, `{"ok":true}`), nil
		default:
			t.Fatal("unexpected channel")
		}
		return nil, nil
	}))
	check(t, e.Deliver(ctx, start+3))
	f.pending(2)
	check(t, e.Deliver(ctx, start+4))
	check(t, e.Deliver(ctx, start+5))
	if calls != 4 {
		t.Fatal("missing delivery")
	}
	f.pending(0)
}

func TestCooldownAndSustainedBreach(t *testing.T) {
	f := setup(t, false)
	check(t, f.SetChannels(t.Context(), hook()))
	n := f.node("测试", "", start)
	id := f.target("线路", n).ID
	rules, err := f.Rules(t.Context())
	check(t, err)
	rules[0].CooldownSec = 90
	check(t, f.SetRules(t.Context(), rules))
	for _, step := range []struct {
		sec              int64
		latency, pending int
	}{
		{0, 350, 1}, {15, 50, 2}, {30, 350, 2}, {45, 50, 2}, // no orphan recovery for a suppressed alert
		{60, 350, 2}, {75, 350, 2}, {90, 350, 3}, // delayed until cooldown elapsed
		{180, 350, 3}, {270, 350, 3}, {285, 50, 4}, // no repeat while active
	} {
		f.sample(n, id, start+step.sec, "ok", step.latency, nil)
		f.tick(start + step.sec)
		f.pending(step.pending)
	}
	history, err := f.Events(t.Context(), 0, false, 0)
	check(t, err)
	if len(history) != 3 {
		t.Fatal("flaps not recorded")
	}
}

func TestHeartbeatToRecoveryAcrossCooldown(t *testing.T) {
	ctx := t.Context()
	f := setup(t, false)
	check(t, f.SetChannels(ctx, hook()))
	rules, err := f.Rules(ctx)
	check(t, err)
	for i := range rules {
		if rules[i].Kind == "latency" {
			rules[i].CooldownSec = 90
		}
	}
	check(t, f.SetRules(ctx, rules))
	node, token, err := store.SaveNode(ctx, f.db, 0, store.NodeInput{Name: "测试节点", BillingMonths: 1}, start-60)
	check(t, err)
	target := f.target("测试服务", node.ID)

	type notification struct {
		Status string      `json:"status"`
		Event  model.Event `json:"event"`
	}
	var received []notification
	f.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		var msg notification
		check(t, json.NewDecoder(r.Body).Decode(&msg))
		if r.URL.String() != hookURL || msg.Event.NodeID != node.ID || msg.Event.TargetID != target.ID || msg.Event.Kind != "latency" {
			t.Fatal("unexpected notification destination or scope")
		}
		received = append(received, msg)
		return reply(http.StatusNoContent, ""), nil
	}))

	for _, step := range []struct {
		sec     int64
		latency float64 // negative denotes a missing observation
		want    int
	}{
		{0, 200, 1}, {15, -1, 1}, {30, 199, 2},
		{45, 210, 2}, {60, 190, 2}, // both transitions suppressed
		{75, 220, 2}, {90, -1, 2}, // cooldown elapsed without a fresh reading
		{105, 230, 3}, {120, 240, 3}, {135, 180, 4},
	} {
		now := start + step.sec
		r := model.Result{TargetID: target.ID, At: now, Status: "missing", Reason: "permission"}
		if step.latency >= 0 {
			r.Status, r.Reason, r.LatencyMS, r.LossPct = "ok", "", &step.latency, new(float64)
		}
		_, err := store.Heartbeat(ctx, f.db, token, model.Heartbeat{Results: []model.Result{r}}, now)
		check(t, err)
		f.tick(now)
		check(t, f.Deliver(ctx, now))
		if len(received) != step.want {
			t.Fatalf("at +%ds: got %d notifications, want %d", step.sec, len(received), step.want)
		}
	}
	f.pending(0)
	history, err := f.Events(ctx, node.ID, false, 10)
	check(t, err)
	if len(history) != 3 || history[1].StartedAt != start+45 || history[1].ResolvedAt != start+60 {
		t.Fatalf("missing suppressed incident: %+v", history)
	}
	for i, event := range []model.Event{history[2], history[0]} {
		firing, recovery := received[2*i], received[2*i+1]
		if firing.Status != "firing" || firing.Event.ID != event.ID || firing.Event.ResolvedAt != 0 ||
			recovery.Status != "resolved" || recovery.Event != event || event.ResolvedAt == 0 {
			t.Fatalf("mismatched firing and recovery for event %d", event.ID)
		}
	}
}

func TestBoundedRetriesAndRedaction(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	check(t, f.SetChannels(ctx, hook()))
	n := f.node("测试", "", start-60)
	f.tick(start)
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+1, n)
	f.tick(start + 1)
	f.pending(2)
	calls := 0
	f.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != hookURL || r.Header.Get("X-SingProbe-Delivery") != "event-1-firing" {
			t.Fatal("redirect or orphan recovery")
		}
		switch calls {
		case 1:
			redirect := reply(302, "")
			redirect.Header.Set("Location", "https://127.0.0.1/private")
			return redirect, nil
		case 2:
			return nil, errors.New(hookURL)
		default:
			return reply(503, hookURL), nil
		}
	}))
	for _, sec := range []int64{1, 16, 76, 376} {
		err := f.Deliver(ctx, start+sec)
		if !errors.Is(err, alerts.ErrDelivery) || strings.Contains(err.Error(), hookURL) {
			t.Fatal("unredacted or missing delivery error")
		}
		check(t, f.Deliver(ctx, start+sec+1)) // backoff / empty
	}
	if calls != 4 {
		t.Fatalf("attempts %d", calls)
	}
	f.pending(0)
}

func TestTelegramFailureAndExpiration(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	check(t, f.SetChannels(ctx, alerts.ChannelInput{TelegramToken: ptr(fakeBot), TelegramChatID: ptr(fakeChat)}))
	n := f.node("测试", "", start-60)
	f.tick(start)
	calls := 0
	f.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return reply(200, `{"ok":false,"description":"test-only"}`), nil
	}))
	if !errors.Is(f.Deliver(ctx, start), alerts.ErrDelivery) {
		t.Fatal("telegram rejected message treated as success")
	}
	f.pending(1)
	if !errors.Is(f.Deliver(ctx, start+90000), alerts.ErrDelivery) {
		t.Fatal("expired message not discarded")
	}
	if calls != 1 {
		t.Fatal("expired notification sent")
	}
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+90001, n)
	f.tick(start + 90001)
	f.pending(0)
}

func TestQueueBound(t *testing.T) {
	f := setup(t, false)
	check(t, f.SetChannels(t.Context(), hook()))
	n := f.node("测试", "", start-60)
	f.exec(`WITH RECURSIVE seq(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM seq WHERE x<1024)
        INSERT INTO events(node_id,kind,message,started_at,resolved_at)
        SELECT ?,'cpu','历史事件',x,x+1 FROM seq`, n)
	f.exec("INSERT INTO alert_outbox(event_id,channel,phase,due_at) SELECT id,'webhook','resolved',? FROM events ORDER BY id", start)
	f.pending(1024)
	f.tick(start)
	f.pending(1024)
	var oldest int
	check(t, f.db.QueryRow("SELECT min(event_id) FROM alert_outbox").Scan(&oldest))
	if oldest != 2 {
		t.Fatal("queue did not evict the oldest entry")
	}
	f.active("offline")
}
