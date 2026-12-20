package analysis

import (
	"database/sql"
	"math"
	"slices"

	"github.com/singprobe/singprobe/internal/model"
)

type measure struct {
	n   int64
	sum float64
}

func (m *measure) add(v sql.NullFloat64) {
	if v.Valid {
		m.n++
		m.sum += v.Float64
	}
}

func (m *measure) merge(other measure) {
	m.n += other.n
	m.sum += other.sum
}

func (m measure) mean() *float64 {
	if m.n == 0 {
		return nil
	}
	return number(m.sum / float64(m.n))
}

func number(v float64) *float64 { return &v }

type sample struct {
	status                      string
	latency, jitter, loss, mbps sql.NullFloat64
}

// Counts and sums are mergeable. In particular, the average of two hours
// with different numbers of observations must not be their unweighted mean.
type totals struct {
	ok, failed, missing         int64
	latency, jitter, loss, mbps measure
	peakMbps                    float64
}

// add returns true if this sample contributes a latency percentile vote.
// An ICMP test with no replies is a failed test with a valid 100% loss.
func (t *totals) add(s sample) bool {
	switch s.status {
	case "ok":
		t.ok++
		t.latency.add(s.latency)
		t.jitter.add(s.jitter)
		t.loss.add(s.loss)
		t.mbps.add(s.mbps)
		if s.mbps.Valid {
			t.peakMbps = max(t.peakMbps, s.mbps.Float64)
		}
		return s.latency.Valid
	case "failed":
		t.failed++
		t.loss.add(s.loss)
	default:
		t.missing++
	}
	return false
}

func (t *totals) merge(other *totals, bandwidthOnly bool) {
	t.mbps.merge(other.mbps)
	t.peakMbps = max(t.peakMbps, other.peakMbps)
	if !bandwidthOnly {
		t.ok += other.ok
		t.failed += other.failed
		t.missing += other.missing
		t.latency.merge(other.latency)
		t.jitter.merge(other.jitter)
		t.loss.merge(other.loss)
	}
}

// Raw-only windows use exact nearest ranks. A window containing archived
// latency votes uses 0.1 ms bins. This bounds memory over long time ranges.
type distribution struct {
	raw  []float64
	bins map[int64]int64
}

func latencyBin(v float64) int64 { return int64(math.Round(v * 10)) }

func (d *distribution) add(v []float64, archived bool) {
	if len(v) == 0 {
		return
	}
	if archived && d.bins == nil {
		d.bins = make(map[int64]int64)
		for _, x := range d.raw {
			d.bins[latencyBin(x)]++
		}
		d.raw = nil
	}
	if d.bins == nil {
		d.raw = append(d.raw, v...)
		return
	}
	for _, x := range v {
		d.bins[latencyBin(x)]++
	}
}

func (d distribution) percentiles(n int64) (p50, p95, p99 *float64) {
	if n == 0 {
		return
	}
	// One-based, nearest-rank indices in ascending order.
	ranks := [3]int64{(50*n + 99) / 100, (95*n + 99) / 100, (99*n + 99) / 100}
	if d.bins == nil {
		slices.Sort(d.raw)
		return number(d.raw[ranks[0]-1]), number(d.raw[ranks[1]-1]), number(d.raw[ranks[2]-1])
	}
	keys := make([]int64, 0, len(d.bins))
	for k := range d.bins {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	results := [3]**float64{&p50, &p95, &p99}
	var count int64
	idx := 0
	for _, k := range keys {
		count += d.bins[k]
		for idx < len(ranks) && count >= ranks[idx] {
			*results[idx] = number(float64(k) / 10)
			idx++
		}
		if idx == len(ranks) {
			break
		}
	}
	return
}

type bucket struct {
	totals
	delays   distribution
	expected int64
}

func (b *bucket) metrics() Metrics {
	observed := b.ok + b.failed
	m := Metrics{
		OK: b.ok, Failed: b.failed, Missing: max(b.missing, b.expected-observed),
		LatencyMS: b.latency.mean(), JitterMS: b.jitter.mean(), LossPct: b.loss.mean(),
		AvgMbps: b.mbps.mean(),
	}
	if observed > 0 {
		m.Availability = number(float64(b.ok) * 100 / float64(observed))
	}
	if b.mbps.n > 0 {
		m.PeakMbps = number(b.peakMbps)
	}
	m.P50, m.P95, m.P99 = b.delays.percentiles(b.latency.n)
	return m
}

func decreasing(measured *float64, limit float64) *float64 {
	if measured == nil {
		return nil
	}
	return number(min(100, max(0, 100*(1-*measured/limit))))
}

func (n *NodeAnalysis) score(w model.Weights) {
	m := n.Summary
	var cost, speed *float64
	if n.Node.BillingMonths > 0 {
		n.MonthlyCost = n.Node.Price / float64(n.Node.BillingMonths)
		cost = decreasing(&n.MonthlyCost, 200)
	}
	if m.AvgMbps != nil {
		speed = number(min(100, max(0, *m.AvgMbps)))
	}
	items := []struct {
		key      string
		subscore *float64
		weight   float64
	}{
		{"latency", decreasing(m.LatencyMS, 300), w.Latency},
		{"jitter", decreasing(m.JitterMS, 50), w.Jitter},
		{"loss", decreasing(m.LossPct, 10), w.Loss},
		{"availability", m.Availability, w.Availability},
		{"throughput", speed, w.Throughput},
		{"cost", cost, w.Cost},
	}
	n.Components = make(map[string]*float64, len(items))
	var weighted, total float64
	for _, item := range items {
		n.Components[item.key] = item.subscore
		if item.subscore != nil && item.weight > 0 {
			weighted += *item.subscore * item.weight
			total += item.weight
		}
	}
	if total > 0 && m.OK+m.Failed > 0 {
		n.Score = number(min(100, max(0, weighted/total)))
	}
}
