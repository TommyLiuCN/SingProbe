package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

func TestPasswordSources(t *testing.T) {
	t.Setenv("SP_ADMIN_PASSWORD_FILE", "")
	for _, invalid := range []string{"", strings.Repeat("a", 11), strings.Repeat("a", 129), " " + rand.Text()} {
		t.Setenv("SP_ADMIN_PASSWORD", invalid)
		if _, err := password(); err == nil {
			t.Fatal("accepted invalid environment password")
		}
	}
	value := rand.Text()
	t.Setenv("SP_ADMIN_PASSWORD", value)
	if got, err := password(); err != nil || got != value {
		t.Fatal("environment password not loaded")
	}
	path := filepath.Join(t.TempDir(), "password")
	t.Setenv("SP_ADMIN_PASSWORD_FILE", path)
	if err := os.WriteFile(path, []byte(value+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := password(); err == nil {
		t.Fatal("both password sources were accepted")
	}
	t.Setenv("SP_ADMIN_PASSWORD", "")
	if got, err := password(); err != nil || got != value {
		t.Fatal("CRLF-terminated password not loaded")
	}
	// Only a file can contain a NUL byte, environment variables cannot.
	for _, invalid := range []string{value + "\nsecond line", value + "\x00"} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := password(); err == nil {
			t.Fatal("accepted an invalid password file")
		}
	}
}

func TestKeyCreationAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keydir", "notifications.key")
	if _, err := loadKey(path, false); err == nil {
		t.Fatal("created a replacement key for existing encrypted settings")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing key must stay absent until explicitly allowed")
	}
	first, err := loadKey(path, true)
	if err != nil || len(first) != 32 {
		t.Fatalf("initial key: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("key is readable by group or others")
		}
	}
	for _, create := range []bool{false, true} {
		next, err := loadKey(path, create)
		if err != nil || !bytes.Equal(first, next) {
			t.Fatal("existing key changed")
		}
	}
	for _, size := range []int{0, 31, 33} {
		bad := make([]byte, size)
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadKey(path, true); err == nil {
			t.Fatalf("accepted a %d-byte key", size)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, bad) {
			t.Fatal("overwrote a damaged key file")
		}
	}
}

func TestMaintenanceKeepsActiveAndBoundaryEvents(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "maintenance.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const now = 1_800_000_000
	ctx := t.Context()
	cfg := model.DefaultSettings()
	cfg.RawDays, cfg.AggregateDays = 1, 2
	if err := store.SaveSettings(ctx, db, cfg); err != nil {
		t.Fatal(err)
	}
	node, _, err := store.SaveNode(ctx, db, 0, store.NodeInput{Name: "测试节点", BillingMonths: 1}, now-3*86400)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := now - 2*86400
	for _, resolved := range []int{0, cutoff - 1, cutoff} {
		if _, err := db.ExecContext(ctx, "INSERT INTO events(node_id,kind,message,started_at,resolved_at) VALUES(?, 'offline', 'test', ?, ?)",
			node.ID, cutoff-60, resolved); err != nil {
			t.Fatal(err)
		}
	}
	if err := maintain(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	var count, active, boundary int
	if err := db.QueryRowContext(ctx, "SELECT count(*),sum(resolved_at=0),sum(resolved_at=?) FROM events", cutoff).
		Scan(&count, &active, &boundary); err != nil {
		t.Fatal(err)
	}
	if count != 2 || active != 1 || boundary != 1 {
		t.Fatalf("retained %d events, active %d, at cutoff %d", count, active, boundary)
	}
}
