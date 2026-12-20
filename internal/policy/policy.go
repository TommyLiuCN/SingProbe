// Package policy is shared by the scheduler and the probe. Validating a task at
// creation time is never sufficient. Resolve again on each run and dial only a
// vetted literal IP, preserving the original hostname for HTTP and TLS.
package policy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

var ErrUnsafe = errors.New("目标不是允许的公网地址")

// IsGlobalUnicast alone admits private, documentation, benchmarking, transition
// and other reserved ranges. Reject non-public destinations conservatively.
var blocked = func() []netip.Prefix {
	ranges := []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16",
		"192.175.48.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "168.63.129.16/32", // Azure virtual platform IP
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	}
	ps := make([]netip.Prefix, len(ranges))
	for i, s := range ranges {
		ps[i] = netip.MustParsePrefix(s)
	}
	return ps
}()

var globalIPv6 = netip.MustParsePrefix("2000::/3")

func IsPublic(a netip.Addr) bool {
	if !a.IsValid() || a.Zone() != "" || !a.IsGlobalUnicast() {
		return false
	}
	a = a.Unmap()
	if a.Is6() && !globalIPv6.Contains(a) {
		return false
	}
	for _, p := range blocked {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var tld = regexp.MustCompile(`^([a-zA-Z]{2,63}|xn--[a-z0-9-]+)$`)

// ValidateHost accepts canonical IP literals or a fully qualified ASCII name.
// A trailing dot is intentionally disallowed so the allowlist has one spelling.
func ValidateHost(host string) error {
	if addr, err := netip.ParseAddr(host); err == nil {
		if !IsPublic(addr) || addr.Is4In6() {
			return ErrUnsafe
		}
		return nil
	}
	if len(host) > 253 {
		return ErrUnsafe
	}
	host = strings.ToLower(host)
	labels := strings.Split(host, ".")
	if len(labels) < 2 || !tld.MatchString(labels[len(labels)-1]) {
		return ErrUnsafe
	}
	for _, s := range labels {
		if !label.MatchString(s) {
			return ErrUnsafe
		}
	}
	for _, suffix := range []string{".localhost", ".local", ".localdomain", ".lan", ".internal", ".home.arpa", ".onion", ".invalid", ".corp"} {
		if strings.HasSuffix("."+host, suffix) {
			return ErrUnsafe
		}
	}
	return nil
}

type resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

// Resolve rejects the entire answer if any record is unsafe, before filtering
// address family. A family of 0 is reserved for outbound notification delivery.
func Resolve(ctx context.Context, host string, family int) ([]netip.Addr, error) {
	return resolve(ctx, net.DefaultResolver, host, family)
}

func resolve(ctx context.Context, r resolver, host string, family int) ([]netip.Addr, error) {
	if err := ValidateHost(host); err != nil {
		return nil, err
	}
	if family != 0 && family != 4 && family != 6 {
		return nil, ErrUnsafe
	}
	var addresses []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{addr}
	} else {
		// Absolute name avoids leaking names into search domains on a VPS.
		var err error
		addresses, err = r.LookupNetIP(ctx, "ip", host+".")
		if err != nil {
			return nil, err
		}
	}
	result := make([]netip.Addr, 0, len(addresses))
	for _, a := range addresses {
		if !IsPublic(a) {
			return nil, ErrUnsafe
		}
		a = a.Unmap()
		if family == 0 || (family == 4) == a.Is4() {
			result = append(result, a)
		}
	}
	if len(result) == 0 {
		return nil, &net.DNSError{Err: "no address of requested family", Name: host, IsNotFound: true}
	}
	return result, nil
}

// DialContext is used by notification transports only. No proxy or redirect.
func DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || (port != "443" && port != "8443") || network != "tcp" {
		return nil, ErrUnsafe
	}
	addrs, err := Resolve(ctx, host, 0)
	if err != nil {
		return nil, err
	}
	var dialer = net.Dialer{Timeout: 2 * time.Second}
	for _, ip := range addrs[:min(3, len(addrs))] {
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

func ValidateWebhook(raw string) error {
	u, err := url.Parse(raw)
	if len(raw) > 2048 || err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil ||
		u.Fragment != "" || strings.HasSuffix(u.Host, ":") || (u.Port() != "" && u.Port() != "443" && u.Port() != "8443") || ValidateHost(u.Hostname()) != nil {
		return errors.New("Webhook 需使用公网 HTTPS 地址，仅允许 443 或 8443 端口，不接受用户信息和片段")
	}
	return nil
}

var plainPath = regexp.MustCompile(`^/[a-zA-Z0-9/_.~-]*$`)

// ValidateTarget checks the untrusted wire fields common to server and agent.
// The server separately verifies and persists node assignments.
func ValidateTarget(t model.Target) error {
	if !t.Authorized {
		return errors.New("请确认你已获准测试此目标")
	}
	if t.Family != 4 && t.Family != 6 {
		return errors.New("地址族只能为 IPv4 或 IPv6")
	}
	if err := ValidateHost(t.Host); err != nil {
		return err
	}
	ip, ipErr := netip.ParseAddr(t.Host)
	if ipErr == nil && (t.Family == 4) != ip.Is4() {
		return errors.New("地址族与目标 IP 不匹配")
	}
	minInterval := 15
	isHTTP := false
	switch t.Kind {
	case "icmp", "dns", "trace":
		if t.Port != 0 {
			return errors.New("此协议无可配置端口")
		}
		if t.Kind == "dns" && ipErr == nil {
			return errors.New("DNS 需要域名")
		}
		if t.Kind == "trace" {
			minInterval = 300
		}
	case "tcp":
		if t.Port < 1 || t.Port > 65535 {
			return errors.New("TCP 端口必须为 1 至 65535")
		}
	case "tls", "http", "https", "throughput":
		if !StandardPort(t.Port) {
			return errors.New("Web 服务仅允许 80、443、8080 或 8443 端口")
		}
		isHTTP = t.Kind != "tls"
		if t.Kind == "throughput" {
			minInterval = 3600
		}
	default:
		return errors.New("未知测量类型")
	}
	if t.IntervalSec < minInterval || t.IntervalSec > 86400 {
		return fmt.Errorf("采样间隔须为 %d 至 86400 秒", minInterval)
	}
	if isHTTP {
		if len(t.Path) > 256 || !plainPath.MatchString(t.Path) || strings.Contains(t.Path, "//") || strings.Contains("/"+t.Path+"/", "/../") || strings.Contains("/"+t.Path+"/", "/./") {
			return errors.New("路径需以 / 开头，仅允许字母、数字和 / _ . ~ -，禁止跳级及参数")
		}
	} else if t.Path != "" {
		return errors.New("此协议不接受路径")
	}
	if t.Kind == "throughput" {
		if t.MaxBytes < 65536 || t.MaxBytes > 8388608 {
			return errors.New("单次下载量须为 64 KiB 至 8 MiB")
		}
	} else if t.MaxBytes != 0 {
		return errors.New("此协议不接受下载量")
	}
	return nil
}

// StandardPort identifies the only general-purpose web ports.
func StandardPort(port int) bool {
	return port == 80 || port == 443 || port == 8080 || port == 8443
}
