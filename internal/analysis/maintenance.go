package analysis

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/singprobe/singprobe/internal/model"
)

// Maintain compacts complete hours, without holding a writer lock across
// the entire retention backlog. A crash can only roll back the current batch.
func Maintain(ctx context.Context, db *sql.DB, now int64, settings model.Settings) error {
	if now < 0 || settings.RawDays < 1 || settings.RawDays > 90 || settings.AggregateDays < settings.RawDays || settings.AggregateDays > 730 {
		return ErrInvalidQuery
	}
	rawEnd := (now - int64(settings.RawDays)*day) / hour * hour
	expired := (now - int64(settings.AggregateDays)*day) / hour * hour
	// A retention reduction may leave whole raw hours beyond *both* limits.
	// They can be removed directly, with no intermediate compaction.
	const batch = 2048
	for _, stmt := range []string{
		"DELETE FROM samples WHERE id IN (SELECT id FROM samples WHERE at < ? LIMIT ?)",
		"DELETE FROM hourly WHERE (node_id,target_id,at) IN (SELECT node_id,target_id,at FROM hourly WHERE at < ? LIMIT ?)",
		"DELETE FROM schedules WHERE id IN (SELECT id FROM schedules WHERE ended_at>0 AND ended_at <= ? LIMIT ?)",
	} {
		for {
			result, err := db.ExecContext(ctx, stmt, expired, batch)
			if err != nil {
				return fmt.Errorf("清理过期记录: %w", err)
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n < batch {
				break
			}
		}
	}
	if expired > 0 {
		// An active schedule can outlive its samples. A later query must
		// not estimate deleted attempts as missing measurements.
		if _, err := db.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES('analysis_retained_from',?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value
			WHERE CAST(metadata.value AS INTEGER) < CAST(excluded.value AS INTEGER)`, expired); err != nil {
			return fmt.Errorf("记录历史保留范围: %w", err)
		}
	}
	for {
		more, err := compactBatch(ctx, db, rawEnd)
		if err != nil {
			return fmt.Errorf("汇总过期原始样本: %w", err)
		}
		if !more {
			return nil
		}
	}
}

type hourKey struct {
	node, target, at int64
}

func compactBatch(ctx context.Context, db *sql.DB, rawEnd int64) (bool, error) {
	const batch = 64
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// The expiry index lets SQLite stop as soon as the batch is full.
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT node_id,target_id,at-at%3600
		FROM samples WHERE at < ? ORDER BY at LIMIT ?`, rawEnd, batch)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	keys := make([]hourKey, 0, batch)
	for rows.Next() {
		var k hourKey
		if err = rows.Scan(&k.node, &k.target, &k.at); err != nil {
			return false, err
		}
		keys = append(keys, k)
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	if len(keys) == 0 {
		return false, nil
	}
	read, err := tx.PrepareContext(ctx, `SELECT at,status,latency_ms,jitter_ms,loss_pct,mbps FROM samples
		WHERE node_id=? AND target_id=? AND at>=? AND at<? ORDER BY at`)
	if err != nil {
		return false, err
	}
	defer read.Close()
	write, err := tx.PrepareContext(ctx, "INSERT INTO hourly(node_id,target_id,at,data) VALUES(?,?,?,?)")
	if err != nil {
		return false, err
	}
	defer write.Close()
	remove, err := tx.PrepareContext(ctx, "DELETE FROM samples WHERE node_id=? AND target_id=? AND at>=? AND at<?")
	if err != nil {
		return false, err
	}
	defer remove.Close()
	for _, k := range keys {
		data, err := compactHour(ctx, read, k)
		if err != nil {
			return false, err
		}
		// Deliberately no REPLACE: conflicting archives imply invalid
		// backfilled data. Roll back instead of silently losing history.
		if _, err = write.ExecContext(ctx, k.node, k.target, k.at, data); err != nil {
			return false, err
		}
		if _, err = remove.ExecContext(ctx, k.node, k.target, k.at, k.at+hour); err != nil {
			return false, err
		}
	}
	return len(keys) == batch, tx.Commit()
}

func compactHour(ctx context.Context, read *sql.Stmt, k hourKey) ([]byte, error) {
	rows, err := read.QueryContext(ctx, k.node, k.target, k.at, k.at+hour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := []byte{archiveVersion}
	minute := int64(-1)
	var t totals
	var s sample
	var at int64
	var votes [60]float64
	for rows.Next() {
		if err := rows.Scan(&at, &s.status, &s.latency, &s.jitter, &s.loss, &s.mbps); err != nil {
			return nil, err
		}
		offset := (at - k.at) / 60
		if offset != minute {
			if minute >= 0 {
				data = appendMinute(data, minute, &t, votes[:t.latency.n])
			}
			minute = offset
			t = totals{}
		}
		if t.add(s) {
			votes[t.latency.n-1] = s.latency.Float64
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if minute < 0 {
		return nil, sql.ErrNoRows
	}
	return appendMinute(data, minute, &t, votes[:t.latency.n]), nil
}
