package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/singprobe/singprobe/internal/model"
)

// NodeInput deliberately excludes identity, token, liveness and telemetry.
type NodeInput struct {
	Name          string  `json:"name"`
	Provider      string  `json:"provider"`
	Region        string  `json:"region"`
	Config        string  `json:"config"`
	Price         float64 `json:"price"`
	BillingMonths int     `json:"billing_months"`
	Line          string  `json:"line"`
	Expires       string  `json:"expires"`
}

func safeString(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) })
}

func (m *NodeInput) validate() error {
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" || !safeString(m.Name, 64) {
		return invalid("节点名需为 1–64 个可见字符")
	}
	if !safeString(m.Provider, 80) || !safeString(m.Region, 80) || !safeString(m.Config, 256) || !safeString(m.Line, 64) {
		return invalid("节点信息过长或含控制字符")
	}
	if m.BillingMonths < 1 || m.BillingMonths > 120 || !(m.Price >= 0 && m.Price <= 1e8) {
		return invalid("价格应为非负数，付费周期 1–120 个月")
	}
	if m.Expires != "" {
		if _, err := time.Parse(time.DateOnly, m.Expires); err != nil {
			return invalid("到期日期格式应为 YYYY-MM-DD")
		}
	}
	return nil
}

func tokenHash(s string) []byte { v := sha256.Sum256([]byte(s)); return v[:] }
func newCredential() (string, []byte) {
	b := make([]byte, 32)
	rand.Read(b)
	raw := "sp_" + base64.RawURLEncoding.EncodeToString(b)
	return raw, tokenHash(raw)
}

type scanner interface{ Scan(...any) error }

const nodeSelect = "SELECT id,name,provider,region,config,price,billing_months,line,expires,last_seen,revoked,system_json FROM nodes"

func scanNode(row scanner, now int64) (model.Node, error) {
	var n model.Node
	var b []byte
	err := row.Scan(&n.ID, &n.Name, &n.Provider, &n.Region, &n.Config, &n.Price, &n.BillingMonths, &n.Line, &n.Expires, &n.LastSeen, &n.Revoked, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	if err != nil {
		return n, err
	}
	n.Online = !n.Revoked && n.LastSeen > 0 && n.LastSeen > now-model.OfflineSec
	err = json.Unmarshal(b, &n.System)
	return n, err
}

func Nodes(ctx context.Context, db *sql.DB, now int64) ([]model.Node, error) {
	rows, err := db.QueryContext(ctx, nodeSelect+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Node{}
	for rows.Next() {
		n, err := scanNode(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func SaveNode(ctx context.Context, db *sql.DB, id int64, m NodeInput, now int64) (n model.Node, token string, err error) {
	if err = m.validate(); err != nil {
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	args := []any{m.Name, m.Provider, m.Region, m.Config, m.Price, m.BillingMonths, m.Line, m.Expires}
	if id == 0 {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM nodes").Scan(&count); err != nil {
			return
		}
		if count >= 256 {
			err = invalid("节点上限为 256 台")
			return
		}
		var hash []byte
		token, hash = newCredential()
		var res sql.Result
		res, err = tx.ExecContext(ctx, `INSERT INTO nodes(name,provider,region,config,price,billing_months,line,expires,created_at,token_hash)
 VALUES(?,?,?,?,?,?,?,?,?,?)`, append(args, now, hash)...)
		if err != nil {
			return
		}
		id, err = res.LastInsertId()
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE nodes SET name=?,provider=?,region=?,config=?,price=?,billing_months=?,line=?,expires=? WHERE id=?`, append(args, id)...)
	}
	if err != nil {
		return
	}
	n, err = scanNode(tx.QueryRowContext(ctx, nodeSelect+" WHERE id=?", id), now)
	if err != nil {
		return
	}
	err = tx.Commit()
	return
}

func ensureUpdated(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func DeleteNode(ctx context.Context, db *sql.DB, id int64) error {
	return ensureUpdated(db.ExecContext(ctx, "DELETE FROM nodes WHERE id=?", id))
}

// ChangeKey invalidates the current credential atomically. A rotated agent
// stays offline until the first heartbeat authenticated by its new key.
func ChangeKey(ctx context.Context, db *sql.DB, id int64, revoke bool) (string, error) {
	var token string
	var hash []byte
	if !revoke {
		token, hash = newCredential()
	}
	err := ensureUpdated(db.ExecContext(ctx, "UPDATE nodes SET token_hash=?,revoked=?,last_seen=0,key_changed_at=unixepoch() WHERE id=?", hash, revoke, id))
	return token, err
}
