// Package analysis computes per-service statistics from raw and hourly data.
// It never joins measurements made against different services into one RTT,
// loss or availability series.
package analysis

import (
	"errors"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

var ErrInvalidQuery = errors.New("无效的分析范围、节点、目标或高峰时间")

// Query is assembled by the authenticated API. From is inclusive, To exclusive.
type Query struct {
	From, To, Step  int64
	Target          model.Target
	BandwidthTarget *model.Target
	Nodes           []model.Node
	Settings        model.Settings
	Demo            bool
}

type Analysis struct {
	Demo            bool           `json:"demo"`
	Archived        bool           `json:"archived"`
	RetainedFrom    int64          `json:"retained_from,omitempty"`
	From            int64          `json:"from"`
	To              int64          `json:"to"`
	Step            int64          `json:"step"`
	Target          model.Target   `json:"target"`
	BandwidthTarget *model.Target  `json:"bandwidth_target,omitempty"`
	Settings        model.Settings `json:"settings"`
	Nodes           []NodeAnalysis `json:"nodes"`
}

type NodeAnalysis struct {
	Node        model.Node          `json:"node"`
	Summary     Metrics             `json:"summary"`
	Peak        Metrics             `json:"peak"`
	OffPeak     Metrics             `json:"off_peak"`
	Series      []Point             `json:"series"`
	MonthlyCost float64             `json:"monthly_cost"`
	Score       *float64            `json:"score"`
	Components  map[string]*float64 `json:"components"`
}

type Point struct {
	At int64 `json:"at"`
	Metrics
}

// Nil indicates that there were no valid measurements for the metric.
type Metrics struct {
	OK           int64    `json:"ok"`
	Failed       int64    `json:"failed"`
	Missing      int64    `json:"missing"`
	LatencyMS    *float64 `json:"latency_ms"`
	JitterMS     *float64 `json:"jitter_ms"`
	LossPct      *float64 `json:"loss_pct"`
	Availability *float64 `json:"availability"`
	P50          *float64 `json:"p50"`
	P95          *float64 `json:"p95"`
	P99          *float64 `json:"p99"`
	AvgMbps      *float64 `json:"avg_mbps"`
	PeakMbps     *float64 `json:"peak_mbps"`
}

const (
	hour      = 3600
	day       = 24 * hour
	utc8      = 8 * hour
	maxSpan   = 730 * day
	maxPoints = 1500
)

var beijing = time.FixedZone("Asia/Shanghai", utc8)

// window describes a daily, possibly overnight half-open interval in UTC+8.
type window struct {
	start  int64 // seconds after local midnight
	length int64
}

func (w window) contains(at int64) bool {
	return (at+utc8+day-w.start)%day < w.length
}

// duration counts peak seconds including the partial days on both ends.
// Shifting the day boundary to start makes overnight windows ordinary days.
func (w window) duration(from, to int64) int64 {
	before := func(t int64) int64 {
		s := t + utc8 + day - w.start
		return s/day*w.length + min(s%day, w.length)
	}
	return before(to) - before(from)
}

func (q *Query) normalize() (window, error) {
	if q.From < 0 || q.To <= q.From || q.To > 253402300800 || q.To-q.From > maxSpan ||
		q.Step < 0 || q.Step > maxSpan || q.Target.ID <= 0 || q.Target.IntervalSec <= 0 || q.Target.IntervalSec > day ||
		len(q.Nodes) == 0 || len(q.Nodes) > 16 {
		return window{}, ErrInvalidQuery
	}
	if b := q.BandwidthTarget; b != nil {
		if b.ID <= 0 || b.Kind != "throughput" || (q.Target.Kind == "throughput" && b.ID != q.Target.ID) {
			return window{}, ErrInvalidQuery
		}
		if b.ID == q.Target.ID {
			if q.Target.Kind != "throughput" {
				return window{}, ErrInvalidQuery
			}
			q.BandwidthTarget = nil
		}
	}
	seen := make(map[int64]bool, len(q.Nodes))
	for _, n := range q.Nodes {
		if n.ID <= 0 || seen[n.ID] {
			return window{}, ErrInvalidQuery
		}
		seen[n.ID] = true
	}
	parse := func(s string) (int64, bool) {
		t, err := time.Parse("15:04", s)
		return int64(t.Hour()*hour + t.Minute()*60), len(s) == 5 && err == nil
	}
	start, a := parse(q.Settings.PeakStart)
	end, b := parse(q.Settings.PeakEnd)
	if !a || !b || start == end {
		return window{}, ErrInvalidQuery
	}
	span := q.To - q.From
	if q.Step == 0 {
		switch {
		case span <= hour:
			q.Step = 15
		case span <= 6*hour:
			q.Step = 60
		case span <= day:
			q.Step = 300
		case span <= 7*day:
			q.Step = 1800
		case span <= 30*day:
			q.Step = hour
		case span <= 90*day:
			q.Step = 2 * hour
		case span <= 365*day:
			q.Step = 6 * hour
		default:
			q.Step = 12 * hour
		}
		// An automatic axis should not insert artificial gaps between
		// regular measurements of low-frequency targets.
		q.Step = max(q.Step, int64(q.Target.IntervalSec))
	}
	// A Shanghai-aligned axis can contain one extra partial point.
	if q.Step*(maxPoints-1) < span {
		q.Step = ((span-1)/((maxPoints-1)*60) + 1) * 60
	}
	return window{start, (end + day - start) % day}, nil
}

// Align interior points to civil minutes/hours/days. Edge buckets are clipped
// to the requested range; the first point cannot precede From.
func (q Query) origin() int64 {
	return (q.From+utc8)/q.Step*q.Step - utc8
}

func (q Query) index(at int64) int64 { return (at - q.origin()) / q.Step }

func (q Query) bounds(i int64) (int64, int64) {
	start := q.origin() + i*q.Step
	return max(q.From, start), min(q.To, start+q.Step)
}
