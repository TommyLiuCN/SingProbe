package analysis

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/demo"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

// BenchmarkHistoricalQueries uses the actual demo generator and SQLite
// migrations. No external endpoints are contacted. Exclude seeding, key
// lookup and compaction time from query cost.
func BenchmarkHistoricalQueries(b *testing.B) {
	ctx := b.Context()
	db, err := store.Open(filepath.Join(b.TempDir(), "benchmark.db"), true)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, beijing).Unix()
	if err := demo.Seed(ctx, db, now); err != nil {
		b.Fatal(err)
	}
	nodes, err := store.Nodes(ctx, db, now)
	if err != nil {
		b.Fatal(err)
	}
	targets, err := store.Targets(ctx, db)
	if err != nil {
		b.Fatal(err)
	}
	q := Query{Demo: true, Target: targets[0], BandwidthTarget: &targets[1], To: now + 1, Nodes: nodes, Settings: model.DefaultSettings()}
	if q.Target.Kind != "icmp" || q.BandwidthTarget.Kind != "throughput" {
		b.Fatal("demo workloads changed")
	}
	rawCount := count(b, db, "SELECT count(*) FROM samples")
	for _, days := range []int64{1, 7, 30} {
		q.From = q.To - days*day
		b.Run(fmt.Sprintf("raw/%dd", days), func(b *testing.B) { benchmarkQuery(b, ctx, db, q) })
	}
	report := compute(b, db, q)
	for _, kind := range []string{"json", "csv", "html"} {
		b.Run("export/"+kind, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := Export(io.Discard, kind, report); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	// Move all complete hours to the archival tier. Keep the same query.
	q.Settings.RawDays = 1
	start := time.Now()
	if err := Maintain(ctx, db, now+day, q.Settings); err != nil {
		b.Fatal(err)
	}
	elapsed := time.Since(start)
	archivedSamples := rawCount - count(b, db, "SELECT count(*) FROM samples")
	archiveRows := count(b, db, "SELECT count(*) FROM hourly")
	archiveBytes := count(b, db, "SELECT sum(length(data)) FROM hourly")
	b.Logf("%d samples compacted to %d hourly rows (%d payload bytes) in %s",
		archivedSamples, archiveRows, archiveBytes, elapsed)
	b.Run("archive/30d", func(b *testing.B) { benchmarkQuery(b, ctx, db, q) })
}

func benchmarkQuery(b *testing.B, ctx context.Context, db *sql.DB, q Query) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		a, err := Compute(ctx, db, q)
		if err != nil {
			b.Fatal(err)
		}
		if len(a.Nodes) != 3 || a.Nodes[0].Summary.Availability == nil || a.Nodes[0].Summary.AvgMbps == nil {
			b.Fatal("invalid benchmark result")
		}
	}
}
