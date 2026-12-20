package analysis

import (
	"encoding/binary"
	"errors"
	"math"
)

// Each hour contains only occupied minute groups. Unlike a single hourly
// average this supports changing the daily peak window after raw retention
// has expired. Reasons, paths and individual timestamps are discarded.
const archiveVersion byte = 1
const sumPrecision = 10000

var errArchive = errors.New("无法读取小时汇总，请检查归档版本与完整性")

// Format v1: version once, then [minute, ok, failed, missing, counts (4)],
// unsigned varints for the nonempty sums, optional peak Mbps, and one
// 0.1 ms latency bin per vote. UNIQUE(node_id,target_id,at) with second
// timestamps limits each minute to 60 samples even at maximum density.
func appendMinute(dst []byte, minute int64, t *totals, votes []float64) []byte {
	dst = append(dst, byte(minute), byte(t.ok), byte(t.failed), byte(t.missing),
		byte(t.latency.n), byte(t.jitter.n), byte(t.loss.n), byte(t.mbps.n))
	for _, m := range []measure{t.latency, t.jitter, t.loss, t.mbps} {
		if m.n > 0 {
			dst = appendFixed(dst, m.sum)
		}
	}
	if t.mbps.n > 0 {
		dst = appendFixed(dst, t.peakMbps)
	}
	for _, v := range votes {
		dst = binary.AppendUvarint(dst, uint64(latencyBin(v)))
	}
	return dst
}

func appendFixed(dst []byte, v float64) []byte {
	return binary.AppendUvarint(dst, uint64(math.Round(v*sumPrecision)))
}

func readHour(data []byte, consume func(sec int64, t *totals, votes []float64)) error {
	if len(data) < 2 || data[0] != archiveVersion {
		return errArchive
	}
	data = data[1:]
	previous := -1
	var buf [60]float64
	read := func() (uint64, bool) {
		x, n := binary.Uvarint(data)
		if n <= 0 {
			return 0, false
		}
		data = data[n:]
		return x, true
	}
	for len(data) > 0 {
		if len(data) < 8 || data[0] >= 60 || int(data[0]) <= previous {
			return errArchive
		}
		previous = int(data[0])
		t := totals{ok: int64(data[1]), failed: int64(data[2]), missing: int64(data[3])}
		count := t.ok + t.failed + t.missing
		if count == 0 || count > 60 {
			return errArchive
		}
		t.latency.n, t.jitter.n, t.loss.n, t.mbps.n = int64(data[4]), int64(data[5]), int64(data[6]), int64(data[7])
		if t.latency.n > t.ok || t.jitter.n > t.ok || t.loss.n > t.ok+t.failed || t.mbps.n > t.ok {
			return errArchive
		}
		data = data[8:]
		for _, m := range []*measure{&t.latency, &t.jitter, &t.loss, &t.mbps} {
			if m.n == 0 {
				continue
			}
			v, ok := read()
			if !ok {
				return errArchive
			}
			m.sum = float64(v) / sumPrecision
		}
		if t.mbps.n > 0 {
			v, ok := read()
			if !ok {
				return errArchive
			}
			t.peakMbps = float64(v) / sumPrecision
		}
		votes := buf[:t.latency.n]
		for i := range votes {
			v, ok := read()
			if !ok || v > math.MaxInt32 {
				return errArchive
			}
			votes[i] = float64(v) / 10
		}
		consume(int64(previous)*60, &t, votes)
	}
	return nil
}
