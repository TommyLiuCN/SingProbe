package analysis

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/singprobe/singprobe/internal/model"
)

func exportFixture(t *testing.T) Analysis {
	t.Helper()
	db, q := fixture(t)
	q.Demo = true
	q.Nodes[0].Name = " =SUM(1,2)"
	q.Nodes[0].Provider = "\t@unsafe"
	q.Nodes[0].Region = "\u200b\ufeff＋command"
	q.Nodes[0].Line = "-1+1"
	q.Target.Name = "</title><script>alert(1)</script>"
	q.BandwidthTarget = &model.Target{ID: 2, Kind: "throughput", Family: 6, Host: "2001:db8::1", Port: 443, Path: "/size"}
	observe(t, db, 1, 1, q.From, "ok", 1.2, 0, 0, nil)
	observe(t, db, 1, 1, q.From+60, "ok", 1.8, 0, 0, nil)
	observe(t, db, 1, 1, q.From+180, "ok", 2, 0, 0, nil)
	observe(t, db, 1, 2, q.From, "ok", nil, nil, nil, 88)
	maintain(t, db, q.From+2*day, 1, 10)
	return compute(t, db, q)
}

func TestJSONRetainsNullabilityAndContext(t *testing.T) {
	a := exportFixture(t)
	var buf bytes.Buffer
	if err := Export(&buf, "json", a); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{`"demo":true`, `"archived":true`, `"latency_ms":null`, `"score":null`, `"loss_pct":0`, `"components":`, `"bandwidth_target":`} {
		if !strings.Contains(buf.String(), token) {
			t.Errorf("missing %s", token)
		}
	}
	if strings.Contains(buf.String(), "<script>") {
		t.Fatal("dangerous text in JSON")
	}
	var got Analysis
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, got) {
		t.Fatal("round trip changed data")
	}
}

func TestCSVIsMachineReadableAndSafeForSpreadsheets(t *testing.T) {
	a := exportFixture(t)
	var buf bytes.Buffer
	if err := Export(&buf, "csv", a); err != nil {
		t.Fatal(err)
	}
	data, ok := strings.CutPrefix(buf.String(), "\ufeff")
	if !ok {
		t.Fatal("UTF-8 BOM missing")
	}
	records, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1+len(a.Nodes)*(3+len(a.Nodes[0].Series)) {
		t.Fatal("rows lost")
	}
	index := map[string]int{}
	for i, h := range records[0] {
		index[h] = i
	}
	check := func(row int, column, want string) {
		t.Helper()
		i, ok := index[column]
		if !ok || records[row][i] != want {
			t.Errorf("row %d col %s got %q, want %q", row, column, records[row][i], want)
		}
	}
	for i := 1; i < len(records); i++ {
		check(i, "source", "模拟数据")
	}
	check(1, "includes_archive", "true")
	check(1, "node_name", "' =SUM(1,2)")
	check(1, "provider", "'\t@unsafe")
	check(1, "region", "'\u200b\ufeff＋command")
	check(1, "line", "'-1+1")
	check(1, "from_utc8", "2026-01-15 23:00:00")
	check(1, "to_exclusive_utc8", "2026-01-15 23:05:00")
	check(1, "direction", "VPS → 目标")
	check(1, "download_endpoint", "[2001:db8::1]:443/size")
	check(1, "monthly_cost_cny", "75")
	check(1, "period", "summary")
	check(2, "period", "peak")
	check(3, "period", "off_peak")
	check(4, "period", "point")
	check(4, "loss_pct", "0")
	check(4, "score", "")
	check(4, "to_exclusive_utc8", "2026-01-15 23:01:00")
	check(6, "latency_ms", "")
	check(6, "availability_pct", "")
	check(6, "missing_estimated", "1")
	for _, v := range []string{"+1", "＝1", "\u2002＠sum", " \r\t-1", "\ufeff=1+1"} {
		if csvCell(v) != "'"+v {
			t.Errorf("unsafe cell %q", v)
		}
	}
	for _, v := range []string{"正常内容", "Taiwan, TW", "", "S+", "台北 = TW"} {
		if csvCell(v) != v {
			t.Errorf("changed safe cell %q", v)
		}
	}
}

func TestReportEscapesInputAndPreservesGaps(t *testing.T) {
	a := exportFixture(t)
	var buf bytes.Buffer
	if err := Export(&buf, "html", a); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	for _, wanted := range []string{"<!doctype html>", "模拟数据", "&lt;script&gt;", "2026-01-15 23:00:00", "目标 → VPS", "[2001:db8::1]:443/size", "暂无平均延迟样本", "高峰 23:01 – 00:10", "0.1 ms", "缺测估计", "子项得分", "综合分", "default-src 'none'"} {
		if !strings.Contains(body, wanted) {
			t.Errorf("report missing %q", wanted)
		}
	}
	for _, bad := range []string{"<script", "<iframe", "<img", "<link", "http:", "https:", "ZgotmplZ", "NaN", "-Inf", "+Inf"} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected %s", bad)
		}
	}
	trend := plot(a, a.Nodes[0].Series)
	if strings.Count(trend.Path, "M") != 2 || strings.Count(trend.Path, "L") != 1 || !strings.Contains(body, trend.Path) {
		t.Fatalf("line connected across gap or lost an isolated point: %s", trend.Path)
	}
	a.Target = *a.BandwidthTarget
	a.BandwidthTarget = nil
	a.Demo = false
	a.Archived = false
	a.RetainedFrom = a.From + 60
	buf.Reset()
	if err := Export(&buf, "html", a); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "平均下载吞吐量趋势") || strings.Contains(buf.String(), "模拟数据") || !strings.Contains(buf.String(), "已按保留策略清理") {
		t.Fatal("source or chart label incorrect")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestExportPropagatesWriteErrors(t *testing.T) {
	for _, kind := range []string{"json", "csv", "html"} {
		if err := Export(failingWriter{}, kind, Analysis{}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if err := Export(io.Discard, "other", Analysis{}); err == nil {
		t.Fatal("unexpected format accepted")
	}
}
