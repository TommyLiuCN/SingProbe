// Package agent implements the independently authorized Linux measurement client.
package agent

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

type Config struct {
	Server    string
	TokenFile string
	Token     string
	Allow     string
	State     string
}

// The controller is operator-provided, never derived from a remote task. Do
// not accept a path, query, fragment or userinfo in the credential endpoint.
func controllerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" ||
		strings.ContainsAny(raw, "?#\\%") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("请提供完整的控制端源，不包含路径、凭据、参数或片段")
	}
	if p := u.Port(); p != "" {
		if port, err := strconv.ParseUint(p, 10, 16); err != nil || port == 0 {
			return "", errors.New("控制端端口无效")
		}
	}
	if u.Scheme != "https" {
		addr, err := netip.ParseAddr(u.Hostname())
		if u.Scheme != "http" || err != nil || !addr.IsLoopback() {
			return "", errors.New("控制端须使用 HTTPS，仅字面量环回 IP 可使用 HTTP")
		}
	}
	u.Path = "/api/v1/agent/heartbeat"
	return u.String(), nil
}

var tokenPattern = regexp.MustCompile(`^sp_[A-Za-z0-9_-]{43}$`)

func (cfg Config) credential() (string, error) {
	token := cfg.Token
	if cfg.TokenFile != "" {
		f, err := os.OpenFile(cfg.TokenFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", errors.New("无法打开探针密钥文件")
		}
		defer f.Close()
		if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() {
			return "", errors.New("探针密钥需存入普通文件")
		}
		data, err := io.ReadAll(io.LimitReader(f, 257))
		if err != nil || len(data) > 256 {
			return "", errors.New("探针密钥文件不可读或过大")
		}
		token = strings.TrimSpace(string(data))
	}
	if !tokenPattern.MatchString(token) {
		return "", errors.New("请设置有效的 SP_AGENT_TOKEN_FILE 或 SP_AGENT_TOKEN")
	}
	return token, nil
}

// Port zero represents a bare host entry, never a wildcard port. An operator
// can restrict a host to a single TCP port by allowing only its host:port.
type destination struct {
	host string
	port int
}
type allowList map[destination]bool

func canonicalHost(host string) string {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.String()
	}
	return strings.ToLower(host)
}

func parseAllow(raw string) (allowList, error) {
	allowed := allowList{}
	if strings.TrimSpace(raw) == "" {
		return allowed, nil
	}
	entries := strings.Split(raw, ",")
	if len(entries) > 128 {
		return nil, errors.New("本地授权列表最多 128 项")
	}
	for _, entry := range entries {
		host := strings.TrimSpace(entry)
		port := 0
		// Unbracketed IPv6 is always a bare host. For an explicit port require
		// [ipv6]:port, following Go's net.JoinHostPort convention.
		if _, err := netip.ParseAddr(host); err != nil && strings.Contains(host, ":") {
			h, p, err := net.SplitHostPort(host)
			n, parseErr := strconv.ParseUint(p, 10, 16)
			if err != nil || parseErr != nil || n == 0 {
				return nil, errors.New("本地授权列表中的端口无效")
			}
			host, port = h, int(n)
		}
		if policy.ValidateHost(host) != nil {
			return nil, errors.New("请仅授权精确的公网域名、IP 或 host:port")
		}
		allowed[destination{canonicalHost(host), port}] = true
	}
	return allowed, nil
}

func (a allowList) permits(t model.Target) bool {
	host := canonicalHost(t.Host)
	return a[destination{host, t.Port}] ||
		(policy.StandardPort(t.Port) && a[destination{host, 0}])
}
