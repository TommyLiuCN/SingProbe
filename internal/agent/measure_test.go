package agent

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

func task(kind string) model.Target {
	t := model.Target{ID: 1, Name: "test", Kind: kind, Host: "example.com", Family: 4, Authorized: true, Enabled: true, IntervalSec: 15}
	switch kind {
	case "http":
		t.Port, t.Path = 80, "/health"
	case "https":
		t.Port, t.Path = 443, "/health"
	case "throughput":
		t.Port, t.Path, t.MaxBytes, t.IntervalSec = 443, "/sample", 65536, 3600
	case "tcp", "tls":
		t.Port = 443
	case "trace":
		t.IntervalSec = 300
	}
	return t
}

func fakeMeter(t *testing.T) *meter {
	t.Helper()
	list, err := parseAllow("example.com")
	if err != nil {
		t.Fatal(err)
	}
	m := newMeter(list, filepath.Join(t.TempDir(), "budget.json"))
	// No name lookup or outgoing socket is ever sent to a real service.
	m.resolve = func(_ context.Context, _ string, family int) ([]netip.Addr, error) {
		if family == 6 {
			return []netip.Addr{netip.MustParseAddr("2001:db8::10")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	m.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("unexpected dial")
		return nil, syscall.EACCES
	}
	return m
}

func TestValidateBeforeNetwork(t *testing.T) {
	m := fakeMeter(t)
	m.resolve = func(context.Context, string, int) ([]netip.Addr, error) {
		t.Error("unauthorized name was resolved")
		return nil, syscall.EACCES
	}
	for _, tc := range []struct {
		modify func(*model.Target)
		reason string
	}{
		{func(job *model.Target) { job.Host = "other.example.com" }, "not_allowed"},
		{func(job *model.Target) { job.Port = 9100 }, "not_allowed"},
		{func(job *model.Target) { job.Host = "169.254.169.254" }, "unsafe_target"},
		{func(job *model.Target) { job.ID = 0 }, "unsafe_target"},
		{func(job *model.Target) { job.Authorized = false }, "unsafe_target"},
		{func(job *model.Target) { job.Enabled = false }, "unsafe_target"},
		{func(job *model.Target) { job.IntervalSec = 1 }, "unsafe_target"},
		{func(job *model.Target) { job.Kind = "exec" }, "unsafe_target"},
	} {
		job := task("tcp")
		tc.modify(&job)
		r, _ := m.measure(t.Context(), job, time.Now())
		if r.Status != "missing" || r.Reason != tc.reason {
			t.Errorf("expected missing/%s, got %+v", tc.reason, r)
		}
	}
	m.state = ""
	r, _ := m.measure(t.Context(), task("throughput"), time.Now())
	if r.Status != "missing" || r.Reason != "state_error" {
		t.Errorf("unwritable ledger: %+v", r)
	}
}

func TestDNSAndNetworkErrors(t *testing.T) {
	m := fakeMeter(t)
	for _, family := range []int{4, 6} {
		job := task("dns")
		job.Family = family
		r, _ := m.measure(t.Context(), job, time.Now())
		if r.Status != "ok" || r.LatencyMS == nil || r.LossPct != nil {
			t.Errorf("DNS family %d: %+v", family, r)
		}
	}
	for _, tc := range []struct {
		err            error
		status, reason string
	}{
		{policy.ErrUnsafe, "missing", "unsafe_target"},
		{syscall.EPERM, "missing", "permission"},
		{syscall.EAFNOSUPPORT, "missing", "unsupported"},
		{syscall.ENOBUFS, "missing", "busy"},
		{context.DeadlineExceeded, "failed", "timeout"},
		{syscall.EHOSTUNREACH, "failed", "unreachable"},
		{errors.New("secret hostname"), "failed", "dns"},
	} {
		m.resolve = func(context.Context, string, int) ([]netip.Addr, error) { return nil, tc.err }
		r, _ := m.measure(t.Context(), task("https"), time.Now())
		if r.Status != tc.status || r.Reason != tc.reason || r.LatencyMS != nil || r.LossPct != nil {
			t.Errorf("classification of %v: %+v", tc.err, r)
		}
	}
}

// Replace only the final socket destination. Requests retain the public Host,
// SNI, certificate validation, body handling and timing used by the real probe.
func localEndpoint(t *testing.T, secure bool, h http.Handler) *meter {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	m := fakeMeter(t)
	if secure {
		s.StartTLS()
		m.roots = x509.NewCertPool()
		m.roots.AddCert(s.Certificate())
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	m.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !(network == "tcp4" && (address == "192.0.2.10:80" || address == "192.0.2.10:443") || network == "tcp6" && address == "[2001:db8::10]:443") {
			t.Errorf("IP was not pinned: %s %s", network, address)
			return nil, syscall.EACCES
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	return m
}

func TestTCPWebAndTLSLoopback(t *testing.T) {
	for _, kind := range []string{"tcp", "tls", "http", "https"} {
		t.Run(kind, func(t *testing.T) {
			secure := kind == "tls" || kind == "https"
			m := localEndpoint(t, secure, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/health" || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if secure && (r.Host != "example.com:443" || r.TLS == nil || r.TLS.ServerName != "example.com") {
					t.Errorf("wrong SNI or host: %s", r.Host)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			job := task(kind)
			if kind == "https" {
				job.Family = 6
			}
			r, _ := m.measure(t.Context(), job, time.Now())
			if r.Status != "ok" || r.Reason != "" || r.LatencyMS == nil || *r.LatencyMS < 0 || r.LossPct != nil {
				t.Errorf("measurement: %+v", r)
			}
		})
	}
}

func TestRejectInvalidTLSAndRedirect(t *testing.T) {
	var requests atomic.Int32
	m := localEndpoint(t, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "https://private.example.com/secret", http.StatusFound)
	}))
	r, _ := m.measure(t.Context(), task("https"), time.Now())
	if r.Status != "failed" || r.Reason != "redirect" || requests.Load() != 1 {
		t.Fatalf("redirect: %+v, requests=%d", r, requests.Load())
	}
	m.roots = x509.NewCertPool()
	for _, kind := range []string{"https", "tls"} {
		r, _ = m.measure(t.Context(), task(kind), time.Now())
		if r.Status != "failed" || r.Reason != "tls" || requests.Load() != 1 {
			t.Errorf("untrusted certificate accepted for %s: %+v", kind, r)
		}
	}
}

func TestBoundedThroughputLoopback(t *testing.T) {
	var requests atomic.Int32
	m := localEndpoint(t, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Range") != "bytes=0-65535" || r.Header.Get("Accept-Encoding") != "identity" || r.TLS == nil {
			t.Errorf("invalid workload request: %s %s", r.Method, r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", "bytes 0-65535/1000000")
		w.Header().Set("Content-Length", "65536")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(make([]byte, 65536))
	}))
	job := task("throughput")
	result, wait := m.measure(t.Context(), job, time.Now())
	if result.Status != "ok" || wait != 0 || result.Mbps == nil || *result.Mbps <= 0 || result.Bytes != job.MaxBytes || result.LatencyMS != nil {
		t.Errorf("invalid throughput result: %+v", result)
	}
	job.ID++
	blocked, retry := m.measure(t.Context(), job, time.Now())
	if blocked.Status != "missing" || blocked.Reason != "rate_limit" || retry <= 0 || requests.Load() != 1 {
		t.Errorf("second attempt bypassed limit: %+v, requests=%d", blocked, requests.Load())
	}
}

func TestPayloadLimits(t *testing.T) {
	for _, tc := range []struct {
		status                 int
		size                   int64
		encoding, contentRange string
		ok                     bool
	}{
		{200, 65536, "", "", true}, {200, 65537, "", "", false}, {200, 65535, "", "", false},
		{200, -1, "", "", false}, {200, 65536, "gzip", "", false}, {204, 65536, "", "", false},
		{206, 65536, "", "", false}, {206, 65536, "", "bytes 0-65534/65536", false},
		{206, 65536, "", "bytes 0-65535/0", false}, {206, 65536, "identity", "bytes 0-65535/*", true},
	} {
		resp := http.Response{StatusCode: tc.status, ContentLength: tc.size, Header: make(http.Header)}
		resp.Header.Set("Content-Encoding", tc.encoding)
		resp.Header.Set("Content-Range", tc.contentRange)
		if validPayload(&resp, 65536) != tc.ok {
			t.Errorf("invalid Content-Range or length: %+v", tc)
		}
	}
}

func TestJitterOnlyForConsecutiveSamples(t *testing.T) {
	a, b := 23.5, 20.0
	prev := model.Result{TargetID: 4, At: 100, Status: "ok", LatencyMS: &a}
	next := model.Result{TargetID: 4, At: 115, Status: "ok", LatencyMS: &b}
	addJitter(prev, &next, 15)
	if next.JitterMS == nil || *next.JitterMS != 3.5 {
		t.Fatalf("jitter: %+v", next)
	}
	next.JitterMS = nil
	next.At = 130
	addJitter(prev, &next, 15)
	if next.JitterMS != nil {
		t.Error("jitter crossed an absent sample")
	}
	next.At = 115
	prev.Status = "failed"
	addJitter(prev, &next, 15)
	if next.JitterMS != nil {
		t.Error("jitter crossed a failed sample")
	}
}
