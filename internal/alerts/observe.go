package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

type scope struct {
	node, target int64
	kind         string
}

// Unknown observations preserve the previous incident. A missed sample must
// never cause a false recovery, and is not itself a failed service test.
type observation struct {
	scope
	known, alarm bool
	message      string
}

type detector struct {
	now    int64
	rules  map[string]model.Rule
	values []observation
}

func (d *detector) measure(k scope, name, label, unit string, value float64, known bool) {
	rule := d.rules[k.kind]
	if !rule.Enabled {
		return
	}
	v := observation{scope: k, known: known, alarm: value >= rule.Threshold}
	if v.known && v.alarm {
		v.message = fmt.Sprintf("%s · %s %.2f%s ≥ %g%s", name, label, value, unit, rule.Threshold, unit)
	}
	d.values = append(d.values, v)
}

var beijing = time.FixedZone("Asia/Shanghai", 8*60*60)

func (d *detector) expiry(id int64, name, expires string) {
	rule := d.rules["expiry"]
	if !rule.Enabled || expires == "" {
		return
	}
	date, err := time.ParseInLocation(time.DateOnly, expires, beijing)
	if err != nil {
		return
	}
	y, m, day := time.Unix(d.now, 0).In(beijing).Date()
	midnight := time.Date(y, m, day, 0, 0, 0, 0, beijing)
	days := int(date.Sub(midnight) / (24 * time.Hour))
	v := observation{scope: scope{id, 0, "expiry"}, known: true, alarm: days <= int(rule.Threshold)}
	if v.alarm {
		switch {
		case days < 0:
			v.message = fmt.Sprintf("%s · 已于 %s 到期", name, expires)
		case days == 0:
			v.message = fmt.Sprintf("%s · 今日到期（%s）", name, expires)
		default:
			v.message = fmt.Sprintf("%s · 将于 %s 到期，剩余 %d 天", name, expires, days)
		}
	}
	d.values = append(d.values, v)
}

func (d *detector) nodes(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,name,expires,max(created_at,key_changed_at),last_seen,revoked,system_json
        FROM nodes ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, created, seen int64
		var name, expires string
		var revoked bool
		var raw []byte
		if err := rows.Scan(&id, &name, &expires, &created, &seen, &revoked, &raw); err != nil {
			return err
		}
		// Billing is independent of the probe's credentials.
		d.expiry(id, name, expires)
		if revoked {
			continue
		}

		age := d.now - max(created, seen)
		// Resetting credentials starts a grace period, not a successful heartbeat.
		known := seen > 0 || float64(age) >= d.rules["offline"].Threshold
		d.measure(scope{id, 0, "offline"}, name, "心跳中断", " 秒", float64(age), known)

		var sys model.System
		fresh := seen > 0 && d.now-seen < model.OfflineSec && json.Unmarshal(raw, &sys) == nil
		d.measure(scope{id, 0, "cpu"}, name, "CPU 使用率", "%", sys.CPUPercent, fresh && sys.Cores > 0)
		d.measure(scope{id, 0, "memory"}, name, "内存使用率", "%", sys.MemoryPercent, fresh && sys.MemoryMB > 0)
		d.measure(scope{id, 0, "disk"}, name, "磁盘使用率", "%", sys.DiskPercent, fresh && sys.DiskGB > 0)
	}
	return rows.Err()
}

// Only render known reason codes. Raw agent-provided strings are never
// interpolated into the timeline or an outbound notification.
func failureMessage(name, reason string) string {
	switch reason {
	case "dns":
		return name + " · DNS 解析失败"
	case "timeout":
		return name + " · 服务响应超时"
	case "connect":
		return name + " · 连接失败"
	case "tls":
		return name + " · TLS 握手失败"
	case "http":
		return name + " · HTTP 响应异常"
	case "redirect":
		return name + " · 服务要求重定向"
	case "payload":
		return name + " · 下载数据量异常"
	case "unreachable":
		return name + " · 目标不可达"
	default:
		return name + " · 服务测试失败"
	}
}

func (d *detector) services(ctx context.Context, tx *sql.Tx) error {
	// The correlated lookup seeks into (node_id,target_id,at) once per
	// assignment. No scan of the historical sample table is needed.
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.name,n.last_seen,t.id,t.name,t.interval_sec,
            s.at,s.status,s.reason,s.latency_ms,s.loss_pct
        FROM target_nodes AS a JOIN nodes AS n ON n.id=a.node_id JOIN targets AS t ON t.id=a.target_id
        LEFT JOIN schedules AS w ON w.node_id=n.id AND w.target_id=t.id AND w.ended_at=0
        LEFT JOIN samples AS s ON s.id=(
            SELECT id FROM samples WHERE node_id=a.node_id AND target_id=a.target_id
            AND at>=max(n.key_changed_at,coalesce(w.started_at,t.created_at))
            ORDER BY at DESC LIMIT 1
        )
        WHERE t.enabled=1 AND n.revoked=0 AND t.authorized=1 ORDER BY n.id,t.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var node, target, seen, interval int64
		var nodeName, targetName string
		var at sql.NullInt64
		var status, reason sql.NullString
		var latency, loss sql.NullFloat64
		if err := rows.Scan(&node, &nodeName, &seen, &target, &targetName, &interval, &at, &status, &reason, &latency, &loss); err != nil {
			return err
		}
		name := nodeName + " → " + targetName
		fresh := seen > 0 && d.now-seen < model.OfflineSec && at.Valid && d.now-at.Int64 <= 2*interval+model.OfflineSec
		ok, failed := status.String == "ok", status.String == "failed"
		service := observation{scope: scope{node, target, "failure"}, known: fresh && (ok || failed), alarm: failed}
		if failed {
			service.message = failureMessage(name, reason.String)
		}
		d.values = append(d.values, service)
		d.measure(scope{node, target, "latency"}, name, "延迟", " ms", latency.Float64, fresh && ok && latency.Valid)
		// A failed ICMP probe can have a measured loss of 100%.
		d.measure(scope{node, target, "loss"}, name, "丢包率", "%", loss.Float64, fresh && (ok || failed) && loss.Valid)
	}
	return rows.Err()
}
