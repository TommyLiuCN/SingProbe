package agent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"golang.org/x/sys/unix"
)

// Neither rotating an ID nor changing a display name creates a new service.
type serviceKey [sha256.Size]byte

func service(t model.Target) serviceKey {
	return sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%s|%d", t.Kind,
		canonicalHost(t.Host), t.Port, t.Path, t.Family)))
}

type reservation struct {
	Key      serviceKey `json:"key"`
	At       int64      `json:"at_ms"`
	Interval int        `json:"interval_sec"`
}

var errState = errors.New("吞吐限频状态不可用")

// reserveDownload caps the entire installation at two attempts per rolling
// hour, and each service at its own interval, including after agent restarts.
// Charge attempts BEFORE DNS or any network access. A corrupt, locked or
// read-only ledger fails closed. Never store hostnames, paths or credentials.
func reserveDownload(path string, t model.Target, now time.Time) (time.Duration, error) {
	if path == "" {
		return 0, errState
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, errState
	}
	defer lock.Close()
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return 0, errState
	}
	records, err := loadReservations(path)
	if err != nil {
		return 0, errState
	}
	key := service(t)
	active := records[:0]
	var next time.Time
	var recent int
	for _, r := range records {
		at := time.UnixMilli(r.At)
		if at.After(now) {
			// A backward wall-clock step must not reorder the ledger.
			return 0, errState
		}
		if !at.Add(24 * time.Hour).After(now) {
			continue
		}
		active = append(active, r)
		if at.Add(time.Hour).After(now) {
			recent++
		}
		if key == r.Key {
			until := at.Add(time.Duration(max(t.IntervalSec, r.Interval)) * time.Second)
			if until.After(next) {
				next = until
			}
		}
	}
	if recent >= 2 {
		// A valid file has at most two records per hour in chronological order.
		oldest := time.UnixMilli(active[len(active)-2].At).Add(time.Hour)
		if oldest.After(next) {
			next = oldest
		}
	}
	if next.After(now) {
		return next.Sub(now), nil
	}
	active = append(active, reservation{key, now.UnixMilli(), t.IntervalSec})
	if err := saveReservations(path, active); err != nil {
		return 0, errState
	}
	return 0, nil
}

func loadReservations(path string) ([]reservation, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(b) > 16384 {
		return nil, errState
	}
	var records []reservation
	if json.Unmarshal(b, &records) != nil || len(records) == 0 || len(records) > 48 {
		return nil, errState
	}
	for i, r := range records {
		if r.At <= 0 || (i > 0 && records[i-1].At > r.At) || r.Interval < 3600 || r.Interval > 86400 || r.Key == (serviceKey{}) {
			return nil, errState
		}
	}
	return records, nil
}

func saveReservations(path string, records []reservation) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".singprobe-agent-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(records); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
