package agent

import (
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/singprobe/singprobe/internal/model"
	"golang.org/x/sys/unix"
)

// Linux exposes all these counters without shell commands or elevated rights.
// Keep the static fields and only sample small, changing counters per beat.
type collector struct {
	system model.System
	last   cpuTicks
}

func newCollector() *collector {
	return &collector{
		system: model.System{
			OS: osName(readPrefix("/etc/os-release")), CPU: cpuName(readPrefix("/proc/cpuinfo")),
			Cores: runtime.NumCPU(), Version: model.Version,
		},
		last: cpuCounter(readPrefix("/proc/stat")),
	}
}

func (c *collector) sample() model.System {
	now := cpuCounter(readPrefix("/proc/stat"))
	s := c.system
	s.CPUPercent = cpuPercent(c.last, now)
	c.last = now
	s.MemoryMB, s.MemoryPercent = memory(readPrefix("/proc/meminfo"))
	s.DiskGB, s.DiskPercent = disk()
	fields := strings.Fields(readPrefix("/proc/loadavg"))
	if len(fields) != 0 {
		if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v >= 0 && !math.IsInf(v, 0) {
			s.Load1 = v
		}
	}
	return s
}

func readPrefix(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 16<<10))
	return string(b)
}

func shortLabel(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > 96 {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func osName(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		if name, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			if name = shortLabel(strings.Trim(name, `"'`)); name != "" {
				return name
			}
		}
	}
	return "Linux " + runtime.GOARCH
}

func cpuName(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "model name", "Hardware", "Processor", "cpu model":
			if name := shortLabel(value); name != "" {
				return name
			}
		}
	}
	return runtime.GOARCH
}

type cpuTicks struct {
	total uint64
	idle  uint64
}

func cpuCounter(data string) cpuTicks {
	first, _, _ := strings.Cut(data, "\n")
	fields := strings.Fields(first)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTicks{}
	}
	var ticks cpuTicks
	// guest and guest_nice are already counted in user and nice.
	for i, field := range fields[1:min(9, len(fields))] {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuTicks{}
		}
		ticks.total += n
		if i == 3 || i == 4 {
			ticks.idle += n
		}
	}
	return ticks
}

func cpuPercent(before, after cpuTicks) float64 {
	if before.total == 0 || after.total <= before.total || after.idle < before.idle {
		return 0
	}
	total, idle := after.total-before.total, after.idle-before.idle
	if idle >= total {
		return 0
	}
	return 100 * float64(total-idle) / float64(total)
}

func memory(data string) (int64, float64) {
	var total, available, fallback int64
	haveAvailable := false
	for line := range strings.SplitSeq(data, "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[2] != "kB" {
			continue
		}
		n, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch parts[0] {
		case "MemTotal:":
			total = n
		case "MemAvailable:":
			available, haveAvailable = n, true
		case "MemFree:", "Buffers:", "Cached:":
			fallback += n
		}
	}
	if total <= 0 {
		return 0, 0
	}
	if !haveAvailable {
		available = fallback
	}
	return total / 1024, 100 * float64(total-min(available, total)) / float64(total)
}

func disk() (float64, float64) {
	var s unix.Statfs_t
	if unix.Statfs("/", &s) != nil || s.Blocks == 0 {
		return 0, 0
	}
	used := float64(s.Blocks - s.Bfree)
	// Like df, omit blocks reserved for root from ordinary users' capacity.
	total := used + float64(s.Bavail)
	size := float64(s.Blocks) * float64(s.Bsize) / (1 << 30)
	return size, 100 * used / max(1, total)
}
