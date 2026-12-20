package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/singprobe/singprobe/internal/model"
)

func TestControllerURL(t *testing.T) {
	for _, origin := range []string{"https://ops.example.org", "http://127.0.0.1:9000", "http://[::1]:9900", "https://10.1.2.3:443"} {
		if got, err := controllerURL(origin + "/"); err != nil || got != origin+"/api/v1/agent/heartbeat" {
			t.Errorf("controllerURL(%s): got %q and %v", origin, got, err)
		}
	}
	for _, bad := range []string{"", "ops.example.org", "ftp://ops.example.org", "http://localhost", "http://10.0.0.2", "http://127.1", "http://127.0.0.1.evil.example", "http://127.0.0.1@ops.example.org", "https://user:secret@ops.example.org", "https://ops.example.org/path", "https://ops.example.org?token=test", "https://ops.example.org#", "https://ops.example.org/%2e", "https://ops.example.org:", "https://ops.example.org:0", "https://ops.example.org:65536"} {
		if got, err := controllerURL(bad); err == nil {
			t.Errorf("accepted unsafe controller %q as %q", bad, got)
		}
	}
}

func TestLocalAllowList(t *testing.T) {
	a, err := parseAllow("Example.Org, file.example.org:443,example.org:9100,[2606:4700:4700::1111]:1234")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		host    string
		port    int
		allowed bool
	}{
		{"example.org", 0, true}, {"EXAMPLE.ORG", 80, true}, {"example.org", 8443, true},
		{"example.org", 9100, true}, {"example.org", 22, false}, {"other.example.org", 443, false},
		{"file.example.org", 443, true}, {"file.example.org", 0, false}, {"file.example.org", 80, false},
		{"2606:4700:4700:0:0:0:0:1111", 1234, true}, {"2606:4700:4700::1111", 443, false},
	} {
		if got := a.permits(model.Target{Host: v.host, Port: v.port}); got != v.allowed {
			t.Errorf("allow %s port %d = %t", v.host, v.port, got)
		}
	}
	if a, err = parseAllow(""); err != nil || len(a) != 0 || a.permits(model.Target{Host: "example.org", Port: 80}) {
		t.Fatal("empty list must deny all")
	}
	for _, bad := range []string{"*.example.org", "localhost", "169.254.169.254", "127.0.0.1:443", "[::1]:80", "example.org:0", "example.org:65536", "example.org:80-90", "https://example.org", "example.org,", "example.org/path", "10.0.0.0/8", strings.Repeat("example.org,", 128) + "example.org"} {
		if _, err := parseAllow(bad); err == nil {
			t.Errorf("accepted allow entry %q", bad)
		}
	}
}

func testToken(ch string) string { return "sp_" + strings.Repeat(ch, 43) }

func TestCredentialRotation(t *testing.T) {
	cfg := Config{TokenFile: filepath.Join(t.TempDir(), "token"), Token: testToken("a")}
	if _, err := cfg.credential(); err == nil {
		t.Fatal("missing file must not fall back to environment")
	}
	for _, token := range []string{testToken("b"), testToken("c")} {
		if err := os.WriteFile(cfg.TokenFile, []byte(token+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := cfg.credential(); err != nil || got != token {
			t.Fatalf("credential reload failed: %v", err)
		}
	}
	for _, invalid := range []string{"", testToken("z") + "\r\nHeader: attack", testToken("x") + strings.Repeat(" ", 257)} {
		if err := os.WriteFile(cfg.TokenFile, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.credential(); err == nil || strings.Contains(err.Error(), "sp_") {
			t.Fatal("invalid credential accepted or logged")
		}
	}
}

func TestHostCounterParsing(t *testing.T) {
	if got := cpuCounter("cpu  100 0 50 100 10 1 2 3 7 8\ncpu0 1 2 3 4\n"); got != (cpuTicks{266, 110}) {
		t.Fatalf("guest or iowait accounting: %+v", got)
	}
	if cpuCounter("other 1 2 3 4") != (cpuTicks{}) || cpuCounter("cpu 1 2 broken 4") != (cpuTicks{}) {
		t.Fatal("bad cpu counter accepted")
	}
	if cpuPercent(cpuTicks{100, 30}, cpuTicks{200, 90}) != 40 || cpuPercent(cpuTicks{100, 30}, cpuTicks{}) != 0 {
		t.Fatal("incorrect CPU delta")
	}
	if mb, pct := memory("MemTotal:  1024000 kB\nMemFree: 100 kB\nMemAvailable: 256000 kB\nCached: 123 kB"); mb != 1000 || pct != 75 {
		t.Errorf("MemAvailable: %d MB, %f%%", mb, pct)
	}
	if mb, pct := memory("MemTotal: 1024 kB\nMemFree: 128 kB\nCached: 64 kB\nBuffers: 64 kB"); mb != 1 || pct != 75 {
		t.Errorf("legacy memory: %d MB, %f%%", mb, pct)
	}
	if cpuName("processor : 0\nmodel name : Example CPU") != "Example CPU" || osName("ID=test\nPRETTY_NAME=\"Example OS\"") != "Example OS" {
		t.Fatal("static host labels")
	}
	got := shortLabel("甲\n\u200b" + strings.Repeat("乙", 60))
	if len(got) > 96 || !utf8.ValidString(got) || strings.ContainsAny(got, "\u200b\n") {
		t.Errorf("unsafe label %q", got)
	}
}

func TestLinuxCollector(t *testing.T) {
	s := newCollector().sample()
	if s.Version != model.Version || s.Cores < 1 || s.CPU == "" || s.OS == "" || s.MemoryMB == 0 || s.DiskGB <= 0 || s.Load1 < 0 {
		t.Fatalf("incomplete system sample: %+v", s)
	}
	for _, v := range []float64{s.CPUPercent, s.MemoryPercent, s.DiskPercent} {
		if !(v >= 0 && v <= 100) {
			t.Errorf("bad percentage %g", v)
		}
	}
}

func BenchmarkCollector(b *testing.B) {
	c := newCollector()
	b.ReportAllocs()
	for b.Loop() {
		c.sample()
	}
}
