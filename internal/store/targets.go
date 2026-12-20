package store

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

const targetCols = `t.id,t.name,t.kind,t.host,t.port,t.path,t.family,t.interval_sec,t.max_bytes,t.enabled,t.authorized`

func targetFields(t *model.Target) []any {
	return []any{&t.ID, &t.Name, &t.Kind, &t.Host, &t.Port, &t.Path, &t.Family, &t.IntervalSec, &t.MaxBytes, &t.Enabled, &t.Authorized}
}

// Targets returns every target including those left unassigned by node deletion.
func Targets(ctx context.Context, q queryer) ([]model.Target, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+targetCols+`,coalesce(a.node_id,0)
 FROM targets t LEFT JOIN target_nodes a ON a.target_id=t.id ORDER BY t.id,a.node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.Target{}
	for rows.Next() {
		var t model.Target
		var id int64
		if err := rows.Scan(append(targetFields(&t), &id)...); err != nil {
			return nil, err
		}
		if len(list) == 0 || list[len(list)-1].ID != t.ID {
			t.NodeIDs = []int64{}
			list = append(list, t)
		}
		if id > 0 {
			last := &list[len(list)-1]
			last.NodeIDs = append(last.NodeIDs, id)
		}
	}
	return list, rows.Err()
}

func assigned(ctx context.Context, q queryer, id int64) ([]model.Target, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+targetCols+`
 FROM target_nodes a JOIN targets t ON t.id=a.target_id
 WHERE a.node_id=? AND t.enabled AND t.authorized ORDER BY t.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.Target{}
	for rows.Next() {
		var t model.Target
		if err = rows.Scan(targetFields(&t)...); err != nil {
			return nil, err
		}
		t.NodeIDs = []int64{}
		list = append(list, t)
	}
	return list, rows.Err()
}

func sameEndpoint(a, b model.Target) bool {
	return a.Kind == b.Kind && a.Host == b.Host && a.Port == b.Port && a.Path == b.Path &&
		a.Family == b.Family && a.MaxBytes == b.MaxBytes
}

func SaveTarget(ctx context.Context, db *sql.DB, id int64, t model.Target, now int64) (model.Target, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || !safeString(t.Name, 64) {
		return t, invalid("请输入不超过 64 字的目标名")
	}
	if t.ID != 0 && t.ID != id {
		return t, invalid("目标编号不匹配")
	}
	t.Host = strings.ToLower(t.Host)
	if ip, err := netip.ParseAddr(t.Host); err == nil {
		t.Host = ip.String()
	}
	if err := policy.ValidateTarget(t); err != nil {
		return t, invalid(err.Error())
	}
	if len(t.NodeIDs) < 1 || len(t.NodeIDs) > 16 {
		return t, invalid("每个目标应指定 1–16 台节点")
	}
	slices.Sort(t.NodeIDs)
	if t.NodeIDs[0] <= 0 || len(slices.Compact(slices.Clone(t.NodeIDs))) != len(t.NodeIDs) {
		return t, invalid("节点编号无效或重复")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return t, err
	}
	defer tx.Rollback()
	if id == 0 {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM targets").Scan(&count); err != nil {
			return t, err
		}
		if count >= 256 {
			return t, invalid("目标上限为 256 个")
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO targets(name,kind,host,port,path,family,interval_sec,max_bytes,enabled,authorized,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?)`, t.Name, t.Kind, t.Host, t.Port, t.Path, t.Family, t.IntervalSec, t.MaxBytes, t.Enabled, t.Authorized, now)
		if err != nil {
			return t, err
		}
		id, err = result.LastInsertId()
		if err != nil {
			return t, err
		}
	} else {
		var current model.Target
		err = tx.QueryRowContext(ctx, "SELECT "+targetCols+" FROM targets t WHERE t.id=?", id).Scan(targetFields(&current)...)
		if errors.Is(err, sql.ErrNoRows) {
			return t, ErrNotFound
		}
		if err != nil {
			return t, err
		}
		if !sameEndpoint(current, t) {
			return t, invalid("变更端点、协议、地址族或下载量请新建目标，以保留测量口径")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE targets SET name=?,interval_sec=?,enabled=? WHERE id=?", t.Name, t.IntervalSec, t.Enabled, id); err != nil {
			return t, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM target_nodes WHERE target_id=?", id); err != nil {
			return t, err
		}
	}
	t.ID = id
	for _, node := range t.NodeIDs {
		if err = assign(ctx, tx, t, node); err != nil {
			return t, err
		}
	}
	if err = recordSchedule(ctx, tx, t, now); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func assign(ctx context.Context, tx *sql.Tx, t model.Target, node int64) error {
	var exists, count, downloads, duplicate int
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?), count(*),
 count(*) FILTER(WHERE t.kind='throughput' AND t.enabled),
 count(*) FILTER(WHERE t.enabled AND t.kind=? AND t.host=? AND t.port=? AND t.path=? AND t.family=?)
 FROM target_nodes a JOIN targets t ON t.id=a.target_id WHERE a.node_id=?`, node, t.Kind, t.Host, t.Port, t.Path, t.Family, node).Scan(&exists, &count, &downloads, &duplicate)
	if err != nil {
		return err
	}
	if exists == 0 {
		return invalid("请求分配的节点不存在")
	}
	if t.Enabled && duplicate > 0 {
		return invalid("该节点已启用同一服务的监测任务")
	}
	if count >= 32 {
		return invalid("单节点最多分配 32 个目标")
	}
	if t.Kind == "throughput" && t.Enabled && downloads >= 2 {
		return invalid("单节点最多同时启用 2 个下载任务")
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO target_nodes(target_id,node_id) VALUES(?,?)", t.ID, node)
	return err
}

// Keep the original schedule windows when changing interval or disabling a
// task. Newly assigned probes have no expected samples before their assignment.
func recordSchedule(ctx context.Context, tx *sql.Tx, t model.Target, now int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET ended_at=? WHERE target_id=? AND ended_at=0
 AND (?=0 OR interval_sec<>? OR node_id NOT IN (SELECT node_id FROM target_nodes WHERE target_id=?))`,
		now, t.ID, t.Enabled, t.IntervalSec, t.ID); err != nil {
		return err
	}
	if !t.Enabled {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO schedules(node_id,target_id,started_at,interval_sec)
 SELECT node_id,target_id,?,? FROM target_nodes WHERE target_id=?`, now, t.IntervalSec, t.ID)
	return err
}

func DeleteTarget(ctx context.Context, db *sql.DB, id int64) error {
	return ensureUpdated(db.ExecContext(ctx, "DELETE FROM targets WHERE id=?", id))
}
