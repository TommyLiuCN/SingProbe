package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

type meter struct {
	downloads sync.Mutex
	allow     allowList
	state     string

	// Dependency injection keeps tests local. Production always uses the shared
	// resolver, OS trust roots and direct socket dialer.
	resolve func(context.Context, string, int) ([]netip.Addr, error)
	dial    func(context.Context, string, string) (net.Conn, error)
	roots   *x509.CertPool
}

func newMeter(allow allowList, state string) *meter {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &meter{allow: allow, state: state, resolve: policy.Resolve, dial: dialer.DialContext}
}

func (m *meter) measure(ctx context.Context, t model.Target, start time.Time) (model.Result, time.Duration) {
	result := model.Result{TargetID: t.ID, At: start.Unix(), Status: "missing"}
	if t.ID <= 0 || !t.Enabled || policy.ValidateTarget(t) != nil {
		result.Reason = "unsafe_target"
		return result, 0
	}
	if !m.allow.permits(t) {
		result.Reason = "not_allowed"
		return result, 0
	}
	timeout := 6 * time.Second
	switch t.Kind {
	case "trace":
		timeout = 12 * time.Second
	case "throughput":
		m.downloads.Lock()
		wait, err := reserveDownload(m.state, t, time.Now())
		m.downloads.Unlock()
		if err != nil {
			result.Reason = "state_error"
			return result, 0
		}
		if wait > 0 {
			result.Reason = "rate_limit"
			return result, wait
		}
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Reject the whole DNS response if any record is unsafe. No transport
	// below can resolve the hostname again, even when the DNS TTL is zero.
	dnsCtx, dnsCancel := context.WithTimeout(ctx, 2*time.Second)
	dnsStart := time.Now()
	addresses, err := m.resolve(dnsCtx, t.Host, t.Family)
	dnsElapsed := time.Since(dnsStart)
	dnsCancel()
	if errors.Is(err, policy.ErrUnsafe) {
		result.Reason = "unsafe_target"
		return result, 0
	}
	if err != nil || len(addresses) == 0 {
		problem(&result, "dns", err)
		return result, 0
	}
	ip := addresses[0]
	switch t.Kind {
	case "dns":
		success(&result, dnsElapsed)
	case "tcp", "tls":
		m.connect(ctx, &result, t, ip)
	case "http", "https", "throughput":
		m.web(ctx, &result, t, ip)
	case "icmp":
		ping(ctx, &result, ip)
	case "trace":
		trace(ctx, &result, ip)
	}
	return result, 0
}

// Network errors use a closed reason vocabulary, never raw errors containing
// a URL, local name, route, credential, or remote response.
func problem(r *model.Result, kind string, err error) {
	r.Status, r.Reason = "failed", kind
	var ne net.Error
	switch {
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		r.Status, r.Reason = "missing", "permission"
	case errors.Is(err, syscall.EPROTONOSUPPORT), errors.Is(err, syscall.EAFNOSUPPORT):
		r.Status, r.Reason = "missing", "unsupported"
	case errors.Is(err, syscall.ENFILE), errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENOBUFS):
		r.Status, r.Reason = "missing", "busy"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		r.Reason = "timeout"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		r.Reason = "unreachable"
	}
	if r.Status == "missing" {
		// A local failure halfway through a path or payload remains missing.
		*r = model.Result{At: r.At, TargetID: r.TargetID, Status: r.Status, Reason: r.Reason}
	}
}

func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func success(r *model.Result, d time.Duration) {
	elapsed := ms(d)
	r.Status = "ok"
	r.LatencyMS = &elapsed
}

// ICMP measures a burst within the round. For single-shot protocols a gap or
// failure breaks the chain. Packet loss is never inferred from TCP errors.
func addJitter(previous model.Result, current *model.Result, intervalSec int) {
	if previous.TargetID == current.TargetID && previous.Status == "ok" && current.Status == "ok" &&
		previous.LatencyMS != nil && current.LatencyMS != nil &&
		current.At > previous.At && current.At-previous.At <= int64(intervalSec+intervalSec/2) {
		j := math.Abs(*current.LatencyMS - *previous.LatencyMS)
		current.JitterMS = &j
	}
}

func (m *meter) pinned(ctx context.Context, ip netip.Addr, port int) (net.Conn, error) {
	network := "tcp4"
	if ip.Is6() {
		network = "tcp6"
	}
	return m.dial(ctx, network, netip.AddrPortFrom(ip, uint16(port)).String())
}

func (m *meter) tlsConfig(host string) *tls.Config {
	return &tls.Config{ServerName: host, RootCAs: m.roots, MinVersion: tls.VersionTLS12}
}

func (m *meter) connect(ctx context.Context, r *model.Result, t model.Target, ip netip.Addr) {
	start := time.Now()
	conn, err := m.pinned(ctx, ip, t.Port)
	if err != nil {
		problem(r, "connect", err)
		return
	}
	defer conn.Close()
	if t.Kind == "tls" {
		tlsConn := tls.Client(conn, m.tlsConfig(t.Host))
		start = time.Now()
		if err = tlsConn.HandshakeContext(ctx); err != nil {
			problem(r, "tls", err)
			return
		}
	}
	success(r, time.Since(start))
}

func (m *meter) web(ctx context.Context, r *model.Result, t model.Target, ip netip.Addr) {
	method, scheme := http.MethodHead, t.Kind
	download := t.Kind == "throughput"
	if download {
		method, scheme = http.MethodGet, "https"
	}
	endpoint := url.URL{Scheme: scheme, Host: net.JoinHostPort(t.Host, strconv.Itoa(t.Port)), Path: t.Path}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), nil)
	if err != nil {
		r.Reason = "unsafe_target"
		return
	}
	req.Header.Set("User-Agent", "SingProbe/"+model.Version)
	req.Header.Set("Accept-Encoding", "identity")
	if download {
		req.Header.Set("Range", "bytes=0-"+strconv.FormatInt(t.MaxBytes-1, 10))
	}
	tr := &http.Transport{
		Proxy: nil, DisableCompression: true, DisableKeepAlives: true,
		MaxResponseHeaderBytes: 16 << 10, TLSHandshakeTimeout: 3 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second, TLSClientConfig: m.tlsConfig(t.Host),
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return m.pinned(ctx, ip, t.Port)
		},
	}
	start := time.Now()
	// RoundTrip handles one request only. It cannot follow Location headers.
	resp, err := tr.RoundTrip(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			problem(r, "tls", err)
		} else {
			problem(r, "http", err)
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		problem(r, "redirect", nil)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		problem(r, "http", nil)
		return
	}
	if !download {
		success(r, time.Since(start))
		return
	}
	if !validPayload(resp, t.MaxBytes) {
		problem(r, "payload", nil)
		return
	}
	r.Bytes, err = io.CopyN(io.Discard, resp.Body, t.MaxBytes)
	if err != nil {
		problem(r, "payload", err)
		return
	}
	seconds := time.Since(start).Seconds()
	mbps := float64(r.Bytes) * 8 / (max(seconds, 1e-9) * 1e6)
	r.Status = "ok"
	r.Mbps = &mbps
}

// A 200 must be an object of exactly the requested size. A 206 must cover
// exactly the requested prefix. Never drain an unknown-length response.
func validPayload(resp *http.Response, limit int64) bool {
	enc := resp.Header.Get("Content-Encoding")
	if resp.ContentLength != limit || (enc != "" && !strings.EqualFold(enc, "identity")) {
		return false
	}
	if resp.StatusCode == http.StatusOK {
		return true
	}
	if resp.StatusCode != http.StatusPartialContent {
		return false
	}
	total, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-"+strconv.FormatInt(limit-1, 10)+"/")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(total, 10, 64)
	return total == "*" || (err == nil && n >= limit)
}
