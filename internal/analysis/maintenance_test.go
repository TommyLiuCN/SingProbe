package analysis

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/singprobe/singprobe/internal/model"
)

func maintain(t testing.TB, db *sql.DB, now int64, raw, aggregate int) {
	t.Helper()
	s := model.DefaultSettings()
	s.RawDays, s.AggregateDays = raw, aggregate
	if err := Maintain(t.Context(), db, now, s); err != nil {
		t.Fatal(err)
	}
}

func count(t testing.TB, db *sql.DB, query string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMaintainCombinesArchivedAndLiveHours(t *testing.T) {
	db, q := fixture(t)
	q.To = q.From + 2*hour
	q.Step = hour
	q.BandwidthTarget = &model.Target{ID: 2, Kind: "throughput", IntervalSec: 3600}
	schedule(t, db, 1, q.From, 0, 60)
	// The first minute straddles a user-selected peak start at 23:01.
	for i, v := range []float64{10.04, 40.05, 21.01, 20.001} {
		observe(t, db, 1, 1, q.From+int64(i)*15, "ok", v, math.Pi, 0, nil)
	}
	observe(t, db, 1, 1, q.From+60, "ok", 7.515, nil, 10, nil)
	observe(t, db, 1, 1, q.From+120, "failed", nil, nil, 100, nil)
	observe(t, db, 1, 1, q.From+180, "missing", nil, nil, nil, nil)
	observe(t, db, 1, 1, q.From+hour, "ok", 12.633, 2.1, 0, nil)
	observe(t, db, 1, 2, q.From, "ok", nil, nil, nil, 80.556)
	observe(t, db, 1, 2, q.From+hour, "ok", nil, nil, nil, 61.15)
	before := compute(t, db, q)
	if before.Archived {
		t.Fatal("unexpected archive")
	}
	now := q.From + day + hour + 3599
	maintain(t, db, now, 1, 7)
	if count(t, db, "SELECT count(*) FROM hourly") != 2 || count(t, db, "SELECT count(*) FROM samples") != 2 {
		t.Fatal("partial hours should remain raw")
	}
	after := compute(t, db, q)
	if !after.Archived || after.RetainedFrom != q.From+hour-6*day {
		t.Fatalf("archive metadata %+v", after)
	}
	a, b := after.Nodes[0], before.Nodes[0]
	if a.Summary.OK != 6 || a.Summary.Failed != 1 || a.Summary.Missing != 113 || a.Peak.OK != 2 || a.OffPeak.OK != 4 || a.Peak.Failed != 1 {
		t.Fatalf("counts: summary %+v peak %+v off %+v", a.Summary, a.Peak, a.OffPeak)
	}
	near(t, a.Summary.LatencyMS, *b.Summary.LatencyMS)
	near(t, a.Summary.LossPct, *b.Summary.LossPct)
	near(t, a.Summary.Availability, *b.Summary.Availability)
	near(t, a.Summary.PeakMbps, 80.556)
	near(t, a.Summary.AvgMbps, (80.556+61.15)/2)
	near(t, a.Peak.AvgMbps, 61.15)
	near(t, a.OffPeak.AvgMbps, 80.556)
	if math.Abs(*a.Summary.JitterMS-*b.Summary.JitterMS) > 0.00005 {
		t.Fatal("sum quantization out of tolerance")
	}
	near(t, b.Summary.P50, 12.633)
	near(t, a.Summary.P50, 12.6)
	near(t, a.Summary.P95, 40.1)
	near(t, a.Series[1].P95, 12.633)
	if !reflect.DeepEqual(a.Series[1], b.Series[1]) {
		t.Fatal("raw point must stay exact")
	}
	// Running the same sweep again must not duplicate any observations.
	maintain(t, db, now, 1, 7)
	if !reflect.DeepEqual(after, compute(t, db, q)) {
		t.Fatal("maintenance not idempotent")
	}

	// Changing peak times after compaction still splits a single hour.
	q.Settings.PeakStart, q.Settings.PeakEnd = "23:02", "23:03"
	q.Step = 60
	q.From += 60
	q.To = q.From + 2*60
	part := compute(t, db, q).Nodes[0]
	if len(part.Series) != 2 || part.Summary.OK != 1 || part.Peak.Failed != 1 || part.Peak.OK != 0 || part.OffPeak.OK != 1 {
		t.Fatalf("partial archive classification: %+v", part)
	}
	near(t, part.OffPeak.P50, 7.5)
	near(t, part.Peak.LossPct, 100)
}

func TestMaintainRetentionAndReconfiguration(t *testing.T) {
	db, q := fixture(t)
	schedule(t, db, 1, q.From, 0, 60)
	schedule(t, db, 2, q.From, q.From+hour, 60)
	observe(t, db, 1, 1, q.From, "ok", 42, 0, 0, nil)
	observe(t, db, 1, 1, q.From+hour, "ok", 42, 0, 0, nil)
	maintain(t, db, q.From+day+hour, 1, 7)
	if count(t, db, "SELECT count(*) FROM hourly") != 1 {
		t.Fatal("missing archive before retention reduction")
	}
	// Both the not-yet-archived sample and its previous archive expire.
	maintain(t, db, q.From+day+2*hour, 1, 1)
	if count(t, db, "SELECT count(*) FROM samples") != 0 || count(t, db, "SELECT count(*) FROM hourly") != 0 || count(t, db, "SELECT count(*) FROM schedules") != 1 {
		t.Fatal("retention reduction did not prune all expired rows")
	}
	maintain(t, db, q.From+day+3*hour, 7, 365)
	q.To = q.From + 3*hour
	a := compute(t, db, q)
	if a.RetainedFrom != q.From+2*hour || a.Nodes[0].Summary.Missing != 60 || a.Nodes[0].Series[0].Missing != 0 || a.Nodes[0].Series[120].Missing != 1 {
		t.Fatal("deleted observations were incorrectly classified as missing")
	}
}

func TestMaintainHandlesMultipleBatches(t *testing.T) {
	db, q := fixture(t)
	q.To = q.From + 150*hour
	q.Step = hour
	execSQL(t, db, `WITH RECURSIVE i(x) AS (SELECT 0 UNION ALL SELECT x+1 FROM i WHERE x<149)
		INSERT INTO samples (node_id,target_id,at,status,latency_ms)
		SELECT 1,1,?+x*3600,'ok',x+0.01 FROM i`, q.From)
	maintain(t, db, q.To+day, 1, 14)
	if count(t, db, "SELECT count(*) FROM hourly") != 150 || count(t, db, "SELECT count(*) FROM samples") != 0 {
		t.Fatal("did not compact all batches")
	}
	m := compute(t, db, q).Nodes[0].Summary
	near(t, m.P50, 74)
	near(t, m.P95, 142)
	near(t, m.P99, 148)
	near(t, m.LatencyMS, 74.51)
	execSQL(t, db, "DELETE FROM targets WHERE id=1")
	if count(t, db, "SELECT count(*) FROM hourly") != 0 {
		t.Fatal("deleted target left orphaned hourly rows")
	}
}

func TestMaintainRollsBackOnConflictingHour(t *testing.T) {
	db, q := fixture(t)
	observe(t, db, 1, 1, q.From, "ok", 11, 1, 0, nil)
	observe(t, db, 1, 1, q.From+hour, "ok", 12, 2, 0, nil)
	execSQL(t, db, "INSERT INTO hourly(node_id,target_id,at,data) VALUES(1,1,?,?)", q.From+hour, []byte{archiveVersion})
	if err := Maintain(t.Context(), db, q.From+31*day, model.DefaultSettings()); err == nil {
		t.Fatal("should not overwrite existing archive")
	}
	if count(t, db, "SELECT count(*) FROM samples") != 2 || count(t, db, "SELECT count(*) FROM hourly") != 1 {
		t.Fatal("partial batch committed on write conflict")
	}
	q.To = q.From + 2*hour
	if _, err := Compute(t.Context(), db, q); !errors.Is(err, errArchive) {
		t.Fatalf("corrupt archive should fail closed, got %v", err)
	}
}

func TestMaintainInvalidOrCanceled(t *testing.T) {
	db, q := fixture(t)
	for _, s := range []model.Settings{{}, {RawDays: 7, AggregateDays: 1}, {RawDays: 3, AggregateDays: 731}, {RawDays: 91, AggregateDays: 92}} {
		if err := Maintain(t.Context(), db, q.To, s); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("invalid settings accepted %+v", s)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Maintain(ctx, db, q.To, model.DefaultSettings()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestHourDecoderSafety(t *testing.T) {
	bad := [][]byte{
		nil, {}, {archiveVersion + 1, 0}, {archiveVersion}, {archiveVersion, 0}, {archiveVersion, 60, 0, 1, 0, 0, 0, 0, 0},
		{archiveVersion, 0, 0, 0, 0, 0, 0, 0, 0}, {archiveVersion, 0, 61, 0, 0, 0, 0, 0, 0},
		{archiveVersion, 0, 1, 0, 0, 255, 0, 0, 0}, {archiveVersion, 0, 1, 0, 0, 1, 0, 0, 0, 128},
		{archiveVersion, 0, 1, 0, 0, 0, 0, 0, 1, 1}, {archiveVersion, 0, 1, 0, 0, 1, 0, 0, 0, 1, 128},
		{archiveVersion, 1, 0, 1, 0, 0, 0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0},
	}
	for i, b := range bad {
		if err := readHour(b, func(int64, *totals, []float64) {}); !errors.Is(err, errArchive) {
			t.Fatalf("accepted invalid archive %d", i)
		}
	}
}

func FuzzReadHour(f *testing.F) {
	f.Add([]byte{archiveVersion, 59, 1, 0, 0, 1, 0, 0, 0, 1, 1})
	f.Add([]byte{archiveVersion})
	f.Fuzz(func(t *testing.T, data []byte) {
		last := int64(-1)
		_ = readHour(data, func(offset int64, m *totals, votes []float64) {
			if offset <= last || offset >= hour || offset%60 != 0 || m.latency.n != int64(len(votes)) || m.ok+m.failed+m.missing > 60 {
				t.Fatalf("invalid decoded minute %d: %+v", offset, m)
			}
			last = offset
		})
	})
}
