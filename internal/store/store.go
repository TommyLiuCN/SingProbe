// Package store owns the SQLite schema and transactional state changes.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/model"
)

//go:embed migrations/001_monitoring.sql
var monitoringSQL string

var (
	ErrMode     = errors.New("数据库模式不匹配，请为生产和演示使用独立文件")
	ErrNotFound = errors.New("记录不存在")
	ErrAuth     = errors.New("探针凭据无效或已吊销")
	ErrRate     = errors.New("上报过于频繁")
	ErrInvalid  = errors.New("参数无效")
)

func invalid(msg string) error { return fmt.Errorf("%w，%s", ErrInvalid, msg) }

// Open uses a single local file. Escape DSN metacharacters in user paths.
// _txlock=immediate serializes check-then-write transactions before their first
// read. Plain readers can still use independent connections under WAL.
func Open(path string, demo bool) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("缺少数据库路径")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	// SQLite file URIs need file:///C:/... on Windows, with the drive in the path.
	uriPath := filepath.ToSlash(abs)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	dsn := (&url.URL{Scheme: "file", Path: uriPath}).String() + "?_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_txlock=immediate"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(6)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = migrate(ctx, db, demo, []string{monitoringSQL, alerts.Schema, alerts.CooldownSchema}); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Each array position is a permanent schema version. Schema and mode changes
// are atomic, including first initialization and all outstanding migrations.
func migrate(ctx context.Context, db *sql.DB, demo bool, migrations []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)"); err != nil {
		return err
	}
	var version int
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(migrations) {
		return errors.New("数据库版本过新，请升级控制端")
	}
	mode := "live"
	if demo {
		mode = "demo"
	}
	if version > 0 {
		var stored string
		if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='mode'").Scan(&stored); err != nil {
			return err
		}
		if stored != mode {
			return ErrMode
		}
	}
	for i := version; i < len(migrations); i++ {
		if _, err = tx.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("迁移 %d 失败: %w", i+1, err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations VALUES(?,unixepoch())", i+1); err != nil {
			return err
		}
	}
	if version == 0 {
		settings, _ := json.Marshal(model.DefaultSettings())
		if _, err = tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES('mode',?),('settings',?)", mode, string(settings)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func Settings(ctx context.Context, db *sql.DB) (model.Settings, error) {
	var s model.Settings
	var buf []byte
	if err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='settings'").Scan(&buf); err != nil {
		return s, err
	}
	err := json.Unmarshal(buf, &s)
	return s, err
}

func SaveSettings(ctx context.Context, db *sql.DB, s model.Settings) error {
	for _, v := range []string{s.PeakStart, s.PeakEnd} {
		if _, err := time.Parse("15:04", v); err != nil || len(v) != 5 {
			return invalid("高峰时间格式应为 HH:mm")
		}
	}
	if s.PeakStart == s.PeakEnd {
		return invalid("高峰起止时间不能相同")
	}
	if s.RawDays < 1 || s.RawDays > 90 || s.AggregateDays < s.RawDays || s.AggregateDays > 730 {
		return invalid("原始数据保留 1–90 天，汇总数据 1–730 天且不能短于原始数据")
	}
	w := s.Weights
	sum := 0.0
	for _, v := range []float64{w.Latency, w.Jitter, w.Loss, w.Availability, w.Throughput, w.Cost} {
		if !(v >= 0 && v <= 100) {
			return invalid("权重应为 0–100")
		}
		sum += v
	}
	if sum <= 0 {
		return invalid("权重总和必须大于 0")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "UPDATE metadata SET value=? WHERE key='settings'", string(b))
	return err
}
