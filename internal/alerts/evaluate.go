package alerts

import (
	"context"
	"database/sql"
	"errors"
)

type incident struct {
	id, notifiedAt int64
	channels       int
}

func activeIncidents(ctx context.Context, tx *sql.Tx) (map[scope]incident, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,node_id,target_id,kind,notified_at,notified_channels
        FROM events WHERE resolved_at=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	incidents := make(map[scope]incident)
	for rows.Next() {
		var k scope
		var i incident
		if err := rows.Scan(&i.id, &k.node, &k.target, &k.kind, &i.notifiedAt, &i.channels); err != nil {
			return nil, err
		}
		incidents[k] = i
	}
	return incidents, rows.Err()
}

// Evaluate reads the current snapshot, transitions each incident once, and
// queues notifications in the same transaction. No network I/O happens here.
func (e *Engine) Evaluate(ctx context.Context, now int64) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rules, err := loadRules(ctx, tx)
	if err != nil {
		return err
	}
	d := detector{now: now, rules: rules}
	if err := d.nodes(ctx, tx); err != nil {
		return err
	}
	if err := d.services(ctx, tx); err != nil {
		return err
	}
	active, err := activeIncidents(ctx, tx)
	if err != nil {
		return err
	}
	var channels int
	if !e.demo {
		if _, err := tx.ExecContext(ctx, "DELETE FROM alert_cooldowns WHERE notified_at<=?", now-604800); err != nil {
			return err
		}
		channels, err = available(ctx, tx)
		if err != nil {
			return err
		}
	}
	for _, v := range d.values {
		current, open := active[v.scope]
		delete(active, v.scope)
		switch {
		case !v.known:
			continue
		case v.alarm:
			if err := fire(ctx, tx, v, current, now, channels, rules[v.kind].CooldownSec); err != nil {
				return err
			}
		case open:
			if _, err := tx.ExecContext(ctx, "UPDATE events SET resolved_at=? WHERE id=?", now, current.id); err != nil {
				return err
			}
			if err := enqueue(ctx, tx, current.id, now, current.channels&channels, "resolved"); err != nil {
				return err
			}
		}
	}
	// No observation means monitoring was disabled or the assignment was
	// removed. Archive the incident without claiming recovery.
	for _, i := range active {
		if _, err := tx.ExecContext(ctx, `UPDATE events SET resolved_at=?,message=message||'（监控已停用，未确认恢复）'
            WHERE id=?`, now, i.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM alert_outbox WHERE event_id=?", i.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func fire(ctx context.Context, tx *sql.Tx, v observation, i incident, now int64, channels, cooldown int) error {
	if i.id == 0 {
		result, err := tx.ExecContext(ctx, `INSERT INTO events(node_id,target_id,kind,message,started_at)
            VALUES (?,?,?,?,?)`, v.node, v.target, v.kind, v.message, now)
		if err != nil {
			return err
		}
		i.id, err = result.LastInsertId()
		if err != nil {
			return err
		}
	}
	// Service failures are timeline events only. A sustained threshold breach
	// emits at most one notification even after the cooldown has elapsed.
	if v.kind == "failure" || channels == 0 || i.notifiedAt > 0 {
		return nil
	}
	// Claim the next notification slot. Even a zero-cooldown notification
	// records its time so a later rule change has a well-defined baseline.
	res, err := tx.ExecContext(ctx, `INSERT INTO alert_cooldowns(node_id,target_id,kind,notified_at)
        VALUES(?,?,?,?) ON CONFLICT(node_id,target_id,kind) DO UPDATE SET notified_at=excluded.notified_at
        WHERE notified_at<=?`, v.node, v.target, v.kind, now, now-int64(cooldown))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// Keep recording flaps. Reevaluate a persistent breach after cooldown.
		return nil
	}
	if err := enqueue(ctx, tx, i.id, now, channels, "firing"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE events SET notified_at=?,notified_channels=? WHERE id=?", now, channels, i.id)
	return err
}

func enqueue(ctx context.Context, tx *sql.Tx, id, now int64, channels int, phase string) error {
	for _, channel := range allChannels {
		if channels&channelBit(channel) == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO alert_outbox(event_id,channel,phase,due_at)
           VALUES(?,?,?,?)`, id, channel, phase, now); err != nil {
			return err
		}
		// Keep only the newest entries. If the oldest firing is evicted,
		// discard its recovery as well, without deleting the incident itself.
		var oldest int64
		err := tx.QueryRowContext(ctx, "SELECT event_id FROM alert_outbox WHERE channel=? ORDER BY id DESC LIMIT 1 OFFSET ?", channel, maxPending).Scan(&oldest)
		if err == nil {
			if err := discard(ctx, tx, oldest, channel); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}
