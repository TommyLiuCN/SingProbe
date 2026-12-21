package api

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/analysis"
	"github.com/singprobe/singprobe/internal/model"
)

func body(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDemoPermissions(t *testing.T) {
	c := setup(t, Config{Demo: true})
	session := decode[struct{ Authenticated, Demo bool }](t, c.call(t, "GET", "/session", "", 200))
	if !session.Authenticated || !session.Demo {
		t.Fatal("demo session must be authenticated and marked as simulated")
	}
	for _, route := range []string{
		"POST /login", "POST /agent/heartbeat", "POST /nodes", "PUT /nodes/1", "DELETE /nodes/1",
		"POST /nodes/1/rotate", "POST /nodes/1/revoke", "POST /targets", "PUT /targets/1",
		"DELETE /targets/1", "PUT /channels",
	} {
		method, path, _ := strings.Cut(route, " ")
		c.call(t, method, path, "{}", 403)
	}
	for _, path := range []string{"/nodes", "/targets", "/latest", "/events?active=true&limit=500"} {
		if strings.TrimSpace(c.call(t, "GET", path, "", 200).Body.String()) != "[]" {
			t.Fatalf("%s should return an empty array", path)
		}
	}
	cfg := model.DefaultSettings()
	cfg.PeakStart, cfg.PeakEnd = "22:30", "02:15"
	c.call(t, "PUT", "/settings", body(t, cfg), 200)
	c.call(t, "PUT", "/settings", "{}", 400)
	if got := decode[model.Settings](t, c.call(t, "GET", "/settings", "", 200)); got != cfg {
		t.Fatal("settings were not saved atomically")
	}
	rules := decode[[]model.Rule](t, c.call(t, "GET", "/rules", "", 200))
	if len(rules) != 7 {
		t.Fatalf("expected seven rules, got %d", len(rules))
	}
	rules[0].Enabled = false
	c.call(t, "PUT", "/rules", body(t, rules), 200)
	c.call(t, "PUT", "/rules", body(t, rules[1:]), 400)
	if got := decode[[]model.Rule](t, c.call(t, "GET", "/rules", "", 200)); len(got) != 7 || got[0].Enabled {
		t.Fatal("rule change lost after invalid replacement")
	}
}

func TestChannelSecretsAreWriteOnly(t *testing.T) {
	c := setup(t, Config{})
	c.login(t)
	// No delivery loop runs in these tests.
	address := "https://hooks.example.com/" + rand.Text()
	check := func(rr *httptest.ResponseRecorder, enabled bool) {
		t.Helper()
		flags := decode[map[string]bool](t, rr)
		if len(flags) != 2 || flags["webhook"] != enabled || flags["telegram"] || strings.Contains(rr.Body.String(), address) {
			t.Fatal("unexpected channel state or credential disclosure")
		}
	}
	check(c.call(t, "PUT", "/channels", body(t, map[string]string{"webhook_url": address}), 200), true)
	check(c.call(t, "PUT", "/channels", "{}", 200), true)
	c.call(t, "PUT", "/channels", `{"webhook_url":"https://127.0.0.1/"}`, 400)
	check(c.call(t, "GET", "/channels", "", 200), true)
	check(c.call(t, "PUT", "/channels", `{"webhook_url":""}`, 200), false)
}

func TestNodeAndAgentAPI(t *testing.T) {
	c := setup(t, Config{})
	c.login(t)
	const input = `{"name":"测试节点","billing_months":1}`
	created := decode[struct {
		Node  model.Node
		Token string
	}](t, c.call(t, "POST", "/nodes", input, 201))
	if created.Node.ID <= 0 || !strings.HasPrefix(created.Token, "sp_") || len(created.Token) != 46 {
		t.Fatal("invalid new node or credential")
	}
	nodePath := fmt.Sprintf("/nodes/%d", created.Node.ID)
	for _, rr := range []*httptest.ResponseRecorder{
		c.call(t, "GET", "/nodes", "", 200), c.call(t, "PUT", nodePath, input, 200),
	} {
		if strings.Contains(rr.Body.String(), created.Token) || strings.Contains(rr.Body.String(), `"token`) {
			t.Fatal("node read or update disclosed a credential")
		}
	}
	target := model.Target{
		Name: "本地测试配置", Kind: "tcp", Host: "service.example.com", Port: 443,
		Family: 4, IntervalSec: 60, Enabled: true, NodeIDs: []int64{created.Node.ID},
	}
	c.call(t, "POST", "/targets", body(t, target), 400)
	target.Authorized = true
	target = decode[model.Target](t, c.call(t, "POST", "/targets", body(t, target), 201))
	targetPath := fmt.Sprintf("/targets/%d", target.ID)
	target.Name = "已改名"
	c.call(t, "PUT", targetPath, body(t, target), 200)

	heartbeat := func(token, data string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := c.request("POST", apiRoot+"/agent/heartbeat", data)
		req.Header.Del("Cookie")
		req.Header.Del("Origin")
		req.Header.Set("Authorization", "Bearer "+token)
		return c.do(t, req, status)
	}
	const empty = `{"system":{},"results":[]}`
	c.call(t, "POST", "/agent/heartbeat", empty, 401) // Admin cookies are not agent credentials.
	duplicate := c.request("POST", apiRoot+"/agent/heartbeat", empty)
	duplicate.Header.Add("Authorization", "Bearer "+created.Token)
	duplicate.Header.Add("Authorization", "Bearer "+created.Token)
	if strings.Contains(c.do(t, duplicate, 401).Body.String(), created.Token) {
		t.Fatal("heartbeat error disclosed a credential")
	}
	heartbeat(created.Token, `{"results":[]}`, 400)
	heartbeat(created.Token, `{"system":{},"results":null}`, 400)
	heartbeat(created.Token, strings.Repeat(" ", (256<<10)+1), 413)
	plan := decode[model.Plan](t, heartbeat(created.Token, empty, 200))
	if plan.NodeID != created.Node.ID || len(plan.Targets) != 1 || plan.Targets[0].ID != target.ID ||
		plan.Targets[0].Name != target.Name || len(plan.Targets[0].NodeIDs) != 0 {
		t.Fatal("agent received a wrong plan or other nodes' assignments")
	}
	rotated := decode[struct{ Token string }](t, c.call(t, "POST", nodePath+"/rotate", "{}", 200))
	if rotated.Token == "" || rotated.Token == created.Token {
		t.Fatal("rotation must issue a different credential")
	}
	heartbeat(created.Token, empty, 401)
	heartbeat(rotated.Token, empty, 200)
	c.call(t, "POST", nodePath+"/revoke", "{}", 204)
	heartbeat(rotated.Token, empty, 401)

	to := time.Now().Unix()
	query := fmt.Sprintf("?target_id=%d&node_ids=%d&from=%d&to=%d", target.ID, created.Node.ID, to-3600, to)
	report := decode[analysis.Analysis](t, c.call(t, "GET", "/analysis"+query, "", 200))
	if report.Target.ID != target.ID || len(report.Nodes) != 1 || report.Nodes[0].Summary.Availability != nil {
		t.Fatal("empty analysis must preserve target scope and null availability")
	}
	checkEmptyExports(t, c, query, report)
	c.call(t, "DELETE", targetPath, "", 204)
	c.call(t, "DELETE", nodePath, "", 204)
	c.call(t, "DELETE", nodePath, "", 404)
}

func checkEmptyExports(t *testing.T, c *testClient, query string, report analysis.Analysis) {
	t.Helper()
	for ext, media := range map[string]string{"csv": "text/csv", "json": "application/json", "html": "text/html"} {
		rr := c.call(t, "GET", "/export"+query+"&format="+ext, "", 200)
		want := fmt.Sprintf(`attachment; filename="singprobe-%d-%d.%s"`, report.From, report.To, ext)
		if rr.Header().Get("Content-Disposition") != want || rr.Header().Get("Content-Type") != media+"; charset=utf-8" {
			t.Fatalf("unexpected %s attachment headers: %v", ext, rr.Header())
		}
		switch ext {
		case "json":
			got := decode[analysis.Analysis](t, rr)
			if got.Demo || !reflect.DeepEqual(got, report) {
				t.Fatal("empty JSON export differs from analysis")
			}
		case "csv":
			rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rr.Body.String(), "\ufeff"))).ReadAll()
			if err != nil || len(rows) != 4+len(report.Nodes[0].Series) {
				t.Fatalf("unexpected CSV rows: %d, error: %v", len(rows), err)
			}
			for column, want := range map[string]string{"source": "探针观测", "ok": "0", "failed": "0", "latency_ms": "", "availability_pct": "", "score": ""} {
				idx := slices.Index(rows[0], column)
				if idx < 0 || rows[1][idx] != want {
					t.Errorf("empty CSV summary: expected %s=%q", column, want)
				}
			}
		case "html":
			html := rr.Body.String()
			if !strings.Contains(html, "探针观测") || strings.Contains(html, "模拟数据") || !strings.Contains(html, "暂无平均延迟样本") {
				t.Fatal("HTML missing source or empty trend label")
			}
		}
	}
}

func TestInvalidResourceQueries(t *testing.T) {
	c := setup(t, Config{})
	c.login(t)
	for _, path := range []string{
		"/events?limit=0", "/events?limit=501", "/events?active=maybe", "/events?node_id=-1",
		"/latest?node_id=bad", "/analysis", "/analysis?target_id=0", "/export?format=pdf",
	} {
		c.call(t, "GET", path, "", 400)
	}
	c.call(t, "GET", "/analysis?target_id=1", "", 404)
	c.call(t, "DELETE", "/nodes/0", "", 400)
	c.call(t, "DELETE", "/targets/bad", "", 400)
}
