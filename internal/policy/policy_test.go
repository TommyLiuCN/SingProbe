package policy

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/singprobe/singprobe/internal/model"
)

func TestPublicPolicy(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "10.1.0.1", "100.100.100.200", "127.12.0.1", "169.254.169.254",
		"172.16.0.1", "192.168.0.1", "0.1.2.3", "192.0.0.42", "192.0.2.1", "198.18.1.1", "198.51.100.3", "203.0.113.9",
		"224.0.0.1", "255.255.255.255", "168.63.129.16", "::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "fd00::1", "fe80::1%lo", "ff02::1", "2001:db8::3", "2001::a", "2002:7f00:1::", "64:ff9b::a00:1", "3fff::1"} {
		if IsPublic(netip.MustParseAddr(s)) || ValidateHost(s) == nil {
			t.Errorf("permitted %s", s)
		}
	}
	for _, s := range []string{"localhost", "localhost.", "sub.localhost", "foo.local", "router.home.arpa", "test.internal", "a.corp",
		"0177.0.0.1", "0x7f000001", "127.1", "2130706433", "www.example.com:443", "bad\n.io", "x@bad.com", "/etc/passwd", "*", "*.example.com", "https://example.com", "www..com", "::ffff:1.1.1.1", "1.2.3.4/8"} {
		if ValidateHost(s) == nil {
			t.Errorf("accepted malformed or reserved %s", s)
		}
	}
	for _, s := range []string{"Example.COM", "one.example.net", "1.1.1.1", "2606:4700:4700::1111"} {
		if err := ValidateHost(s); err != nil {
			t.Errorf("rejected %s", s)
		}
	}
}

type fakeResolver []netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, _ string) ([]netip.Addr, error) {
	return f, nil
}

func TestMixedDNSAnswers(t *testing.T) {
	ctx := context.Background()
	public := netip.MustParseAddr("1.1.1.1")
	private := netip.MustParseAddr("fd00::4")
	if _, err := resolve(ctx, fakeResolver{public, private}, "test.example.com", 4); !errors.Is(err, ErrUnsafe) {
		t.Fatal("mixed family should fail closed")
	}
	if _, err := resolve(ctx, fakeResolver{public}, "test.example.com", 6); err == nil {
		t.Fatal("family fallback is forbidden")
	}
	out, err := resolve(ctx, fakeResolver{public}, "test.example.com", 4)
	if err != nil || len(out) != 1 || out[0] != public {
		t.Fatal(out, err)
	}
	if _, err = resolve(ctx, fakeResolver{private}, "test.example.com", 4); !errors.Is(err, ErrUnsafe) {
		t.Fatal("rebound address must fail")
	}
}

func TestTaskLimits(t *testing.T) {
	base := model.Target{Kind: "throughput", Host: "download.example.com", Path: "/1m.bin", Family: 4, Port: 443, MaxBytes: 1 << 20, IntervalSec: 3600, Authorized: true}
	if err := ValidateTarget(base); err != nil {
		t.Fatal(err)
	}
	for _, modify := range []func(*model.Target){
		func(t *model.Target) { t.IntervalSec-- }, func(t *model.Target) { t.MaxBytes = 8<<20 + 1 }, func(t *model.Target) { t.MaxBytes = 0 },
		func(t *model.Target) { t.Port = 22 }, func(t *model.Target) { t.Authorized = false }, func(t *model.Target) { t.Family = 5 },
		func(t *model.Target) { t.Host = "127.0.0.1" }, func(t *model.Target) { t.Host = "2606:4700::1" }, func(t *model.Target) { t.Kind = "tcp" },
		func(t *model.Target) { t.Path = "//evil.test/path" }, func(t *model.Target) { t.Path = "/abc/.." }, func(t *model.Target) { t.Path = "/%20" },
		func(t *model.Target) { t.Path = "/file?token=secret" },
	} {
		bad := base
		modify(&bad)
		if ValidateTarget(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestWebhookRestrictions(t *testing.T) {
	for _, s := range []string{"http://example.com", "https://127.0.0.1/hook", "https://[::ffff:127.0.0.1]", "https://user@example.com", "https://example.com:22", "https://u:p@example.com:443#frag", "file:///etc/passwd"} {
		if ValidateWebhook(s) == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if err := ValidateWebhook("https://api.example.net:8443/notify?key=abc"); err != nil {
		t.Fatal(err)
	}
}
