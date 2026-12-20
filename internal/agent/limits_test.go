package agent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRollingDownloadBudgetAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget")
	now := time.Unix(1700000000, 0)
	target := task("throughput")
	target.IntervalSec = 7200
	reserve := func(elapsed time.Duration, want time.Duration) {
		t.Helper()
		wait, err := reserveDownload(path, target, now.Add(elapsed))
		if err != nil || wait != want {
			t.Fatalf("t+%v path=%q got delay=%v err=%v, wanted %v", elapsed, target.Path, wait, err, want)
		}
	}
	reserve(0, 0)
	target.IntervalSec = 3600
	target.ID = 2
	target.MaxBytes *= 2
	reserve(time.Minute, 119*time.Minute)
	target.Path = "/second"
	reserve(4*time.Minute, 0)
	target.Path = "/third"
	reserve(5*time.Minute, 55*time.Minute)
	reserve(time.Hour, 0)
	target.Path = "/sample"
	reserve(65*time.Minute, 55*time.Minute)
	reserve(2*time.Hour, 0)
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(target.Host)) || bytes.Contains(data, []byte(target.Path)) {
		t.Fatal("ledger contains target metadata or could not be read")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe ledger mode")
	}
	if _, err := reserveDownload(path, target, now); !errors.Is(err, errState) {
		t.Error("backward clock was accepted")
	}
	reserve(30*time.Hour, 0)
	records, err := loadReservations(path)
	if err != nil || len(records) != 1 {
		t.Errorf("old reservations not pruned: %d entries, %v", len(records), err)
	}
}

func TestDownloadLedgerFailsClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "budget")
	target := task("throughput")
	assertDenied := func(name string) {
		t.Helper()
		if _, err := reserveDownload(name, target, time.Now()); !errors.Is(err, errState) {
			t.Error("unsafe ledger accepted")
		}
	}
	assertDenied(filepath.Join(dir, "absent", "budget"))
	for _, data := range [][]byte{nil, []byte("["), []byte("[{}]"), []byte("null"), make([]byte, 16385)} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		assertDenied(path)
	}
	link := filepath.Join(dir, "symlink")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	assertDenied(link)
	locked := filepath.Join(dir, "other")
	f, err := os.OpenFile(locked+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	assertDenied(locked)
}

func TestLedgerMaximumSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget")
	now := time.Unix(1700000000, 0)
	target := task("throughput")
	for hour := range 26 {
		for _, p := range []string{"/one", "/two"} {
			target.Path = p
			wait, err := reserveDownload(path, target, now.Add(time.Duration(hour)*time.Hour))
			if err != nil || wait != 0 {
				t.Fatalf("blocked at hour %d: wait=%v, %v", hour, wait, err)
			}
		}
	}
	records, err := loadReservations(path)
	if err != nil || len(records) != 48 {
		t.Errorf("bound mismatch: len=%d err=%v", len(records), err)
	}
}
