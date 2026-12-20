package analysis

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/singprobe/singprobe/internal/model"
)

// Export serializes the same snapshot used by the dashboard. It does not
// re-query the database or fetch any third-party resources.
func Export(w io.Writer, format string, a Analysis) error {
	switch format {
	case "json":
		return json.NewEncoder(w).Encode(a)
	case "csv":
		return exportCSV(w, a)
	case "html":
		return exportReport(w, a)
	default:
		return errors.New("导出仅支持 csv、json、html")
	}
}

func instant(sec int64) string {
	return time.Unix(sec, 0).In(beijing).Format("2006-01-02 15:04:05")
}

func direction(t model.Target) string {
	if t.Kind == "throughput" {
		return "目标 → VPS（HTTPS 下载）"
	}
	return "VPS → 目标"
}

func endpoint(t model.Target) string {
	host := t.Host
	if t.Port != 0 {
		host = net.JoinHostPort(host, strconv.Itoa(t.Port))
	}
	return host + t.Path
}

// CSV quoting alone does not prevent a spreadsheet from evaluating cells.
// Prefix formula markers even if hidden behind whitespace or format runes.
func csvCell(s string) string {
	first := strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	if first != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(first)[0]) {
		return "'" + s
	}
	return s
}

func csvNumber(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func integer(n int64) string { return strconv.FormatInt(n, 10) }

func exportCSV(out io.Writer, a Analysis) error {
	// A BOM keeps Chinese node names readable in spreadsheet defaults.
	if _, err := io.WriteString(out, "\uFEFF"); err != nil {
		return err
	}
	w := csv.NewWriter(out)
	w.UseCRLF = true
	if err := w.Write([]string{
		"source", "includes_archive", "retained_from_unix", "node_id", "node_name", "provider", "region", "line", "target_id", "target_name",
		"kind", "family", "endpoint", "direction", "download_target_id", "download_endpoint", "period",
		"from_unix", "to_exclusive_unix", "from_utc8", "to_exclusive_utc8", "peak_start_utc8", "peak_end_utc8",
		"ok", "failed", "missing_estimated", "latency_ms", "jitter_ms", "loss_pct", "availability_pct",
		"p50_ms", "p95_ms", "p99_ms", "avg_mbps", "peak_mbps", "monthly_cost_cny", "score",
		"weight_latency", "weight_jitter", "weight_loss", "weight_availability", "weight_throughput", "weight_cost",
	}); err != nil {
		return err
	}
	source := "探针观测"
	if a.Demo {
		source = "模拟数据"
	}
	downloadID, downloadEndpoint := "", ""
	if a.BandwidthTarget != nil {
		downloadID = integer(a.BandwidthTarget.ID)
		downloadEndpoint = csvCell(endpoint(*a.BandwidthTarget))
	} else if a.Target.Kind == "throughput" {
		downloadID = integer(a.Target.ID)
		downloadEndpoint = csvCell(endpoint(a.Target))
	}
	t, weights := a.Target, a.Settings.Weights
	for _, node := range a.Nodes {
		n := node.Node
		prefix := []string{source, strconv.FormatBool(a.Archived), integer(a.RetainedFrom), integer(n.ID), csvCell(n.Name), csvCell(n.Provider),
			csvCell(n.Region), csvCell(n.Line), integer(t.ID), csvCell(t.Name), csvCell(t.Kind), strconv.Itoa(t.Family),
			csvCell(endpoint(t)), direction(t), downloadID, downloadEndpoint}
		write := func(period string, from, to int64, m Metrics, score *float64) error {
			return w.Write(append(prefix, period, integer(from), integer(to), instant(from), instant(to),
				csvCell(a.Settings.PeakStart), csvCell(a.Settings.PeakEnd), integer(m.OK), integer(m.Failed), integer(m.Missing),
				csvNumber(m.LatencyMS), csvNumber(m.JitterMS), csvNumber(m.LossPct), csvNumber(m.Availability),
				csvNumber(m.P50), csvNumber(m.P95), csvNumber(m.P99), csvNumber(m.AvgMbps), csvNumber(m.PeakMbps),
				csvNumber(&node.MonthlyCost), csvNumber(score), csvNumber(&weights.Latency), csvNumber(&weights.Jitter),
				csvNumber(&weights.Loss), csvNumber(&weights.Availability), csvNumber(&weights.Throughput), csvNumber(&weights.Cost)))
		}
		if err := write("summary", a.From, a.To, node.Summary, node.Score); err != nil {
			return err
		}
		if err := write("peak", a.From, a.To, node.Peak, nil); err != nil {
			return err
		}
		if err := write("off_peak", a.From, a.To, node.OffPeak, nil); err != nil {
			return err
		}
		for i, p := range node.Series {
			end := a.To
			if i+1 < len(node.Series) {
				end = node.Series[i+1].At
			}
			if err := write("point", p.At, end, p.Metrics, nil); err != nil {
				return err
			}
		}
	}
	w.Flush()
	return w.Error()
}
