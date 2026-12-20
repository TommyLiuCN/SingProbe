package agent

import (
	"encoding/binary"
	"errors"
	"math"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

// Round-trip a real ICMP packet through a scripted peer. The transport never
// needs a raw socket and exercises the same nonce, sequence and peer checks.
type echoPeer struct {
	net.PacketConn
	seq    int
	source *net.UDPAddr
	reply  icmp.Type
	body   *icmp.Echo
	drop   map[int]bool
	forged bool
}

func (*echoPeer) SetDeadline(time.Time) error { return nil }
func (p *echoPeer) WriteTo(b []byte, to net.Addr) (int, error) {
	p.source = to.(*net.UDPAddr)
	p.reply = ipv4.ICMPTypeEchoReply
	if p.source.AddrPort().Addr().Is6() {
		p.reply = ipv6.ICMPTypeEchoReply
	}
	msg, err := icmp.ParseMessage(p.reply.Protocol(), b)
	if err != nil {
		return 0, err
	}
	p.body = msg.Body.(*icmp.Echo)
	p.seq++
	return len(b), nil
}
func (p *echoPeer) ReadFrom(b []byte) (int, net.Addr, error) {
	if p.drop[p.seq] {
		return 0, nil, os.ErrDeadlineExceeded
	}
	e := *p.body
	// Kernel ping sockets can rewrite the ID. A replayed nonce must still fail.
	e.ID = 6789
	if p.forged {
		e.Data = []byte("wrong nonce")
	}
	msg := icmp.Message{Type: p.reply, Body: &e}
	raw, err := msg.Marshal(nil)
	return copy(b, raw), p.source, err
}

func TestICMPBurst(t *testing.T) {
	for _, address := range []string{"192.0.2.10", "2001:db8::10"} {
		for _, tc := range []struct {
			drop   int
			forged bool
			loss   int
		}{
			{0, false, 0}, {1, false, 1}, {2, false, 2}, {3, false, 3}, {0, true, 3},
		} {
			peer := &echoPeer{drop: make(map[int]bool), forged: tc.forged}
			for i := 1; i <= tc.drop; i++ {
				peer.drop[i] = true
			}
			var r model.Result
			runBurst(t.Context(), &r, peer, netip.MustParseAddr(address))
			if peer.seq != 3 || r.LossPct == nil || math.Abs(*r.LossPct-100*float64(tc.loss)/3) > 0.001 {
				t.Fatalf("%s lost %d: %+v", address, tc.loss, r)
			}
			if tc.loss == 3 {
				if r.Status != "failed" || r.Reason != "timeout" || r.LatencyMS != nil || r.JitterMS != nil {
					t.Errorf("total loss: %+v", r)
				}
			} else if r.Status != "ok" || r.LatencyMS == nil || (r.JitterMS != nil) != (tc.loss < 2) {
				t.Errorf("partial loss: %+v", r)
			}
		}
	}
}

// Only loopback is exercised. On restricted hosts the permission branch is a
// valid, observable outcome. The simulated burst test above still runs in full.
func TestLinuxPingLoopback(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		var r model.Result
		ping(t.Context(), &r, netip.MustParseAddr(host))
		if r.Status == "missing" && (r.Reason == "permission" || r.Reason == "unsupported") {
			if r.LossPct != nil || r.LatencyMS != nil {
				t.Error("permission issue became a measured loss")
			}
			t.Logf("echo on %s unavailable, verified missing/%s", host, r.Reason)
			continue
		}
		if r.Status != "ok" || r.LatencyMS == nil || r.LossPct == nil || *r.LossPct != 0 {
			t.Errorf("loopback %s: %+v", host, r)
		}
	}
}

func TestLinuxTraceLoopback(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		ip := netip.MustParseAddr(host)
		// Confirm this local port is unoccupied before exercising the kernel's
		// ICMP port-unreachable response. No existing service is sent a packet.
		guard, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, tracePort)))
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) {
				t.Logf("local UDP check unavailable on %s: %v", host, err)
				continue
			}
			t.Fatal(err)
		}
		if err := guard.Close(); err != nil {
			t.Fatal(err)
		}
		addr, state, err := probeHop(ip, 1)
		if err != nil || addr != ip || state != reached {
			t.Errorf("loopback %s: returned %s state %d err %v", host, addr, state, err)
		}
	}
}

func TestDecodeLinuxErrorQueue(t *testing.T) {
	ip4 := netip.MustParseAddr("192.0.2.10")
	ip6 := netip.MustParseAddr("2001:db8::10")
	for _, ip := range []netip.Addr{ip4, ip6} {
		b := make([]byte, 48)
		if ip.Is4() {
			b[4], b[5] = unix.SO_EE_ORIGIN_ICMP, 11
			binary.NativeEndian.PutUint16(b[16:18], unix.AF_INET)
			copy(b[20:24], ip.AsSlice())
		} else {
			b[4], b[5] = unix.SO_EE_ORIGIN_ICMP6, 3
			binary.NativeEndian.PutUint16(b[16:18], unix.AF_INET6)
			copy(b[24:40], ip.AsSlice())
		}
		if got, state := decodeHop(b, ip); got != ip || state != onward {
			t.Errorf("TTL expiry: %s %d", got, state)
		}
		if ip.Is4() {
			b[5], b[6] = 3, 3
		} else {
			b[5], b[6] = 1, 4
		}
		if got, state := decodeHop(b, ip); got != ip || state != reached {
			t.Errorf("terminal: %s %d", got, state)
		}
		b[6] = 1
		if _, state := decodeHop(b, ip); state != blocked {
			t.Error("unexpected terminal code accepted")
		}
		for n := range 20 {
			if _, state := decodeHop(b[:n], ip); state != silent {
				t.Errorf("truncated control message length %d", n)
			}
		}
	}
}

func TestTracePrivacyAndPartialFailures(t *testing.T) {
	dst := netip.MustParseAddr("1.1.1.1")
	fake := func(ip netip.Addr, ttl int) (netip.Addr, hopState, error) {
		switch ttl {
		case 1:
			return netip.MustParseAddr("192.168.1.1"), onward, nil
		case 2:
			return netip.Addr{}, silent, nil
		default:
			return ip, reached, nil
		}
	}
	var r model.Result
	traceWith(t.Context(), &r, dst, fake)
	if r.Status != "ok" || len(r.Hops) != 3 || r.Hops[0].IP != "" || r.Hops[0].LatencyMS == nil ||
		r.Hops[1].IP != "" || r.Hops[1].LatencyMS != nil || r.Hops[2].IP != dst.String() || r.LatencyMS == nil {
		t.Fatalf("route redaction/RTT: %+v", r)
	}
	r = model.Result{TargetID: 3, At: 456}
	traceWith(t.Context(), &r, dst, func(ip netip.Addr, ttl int) (netip.Addr, hopState, error) {
		if ttl == 2 {
			return netip.Addr{}, silent, syscall.EPERM
		}
		return fake(ip, ttl)
	})
	if r.Status != "missing" || r.Reason != "permission" || len(r.Hops) != 0 || r.TargetID != 3 || r.At != 456 {
		t.Errorf("missing results retained partial data: %+v", r)
	}
	r = model.Result{}
	traceWith(t.Context(), &r, dst, func(netip.Addr, int) (netip.Addr, hopState, error) { return netip.Addr{}, silent, nil })
	if len(r.Hops) != traceHops || r.Status != "failed" || r.Reason != "timeout" || r.LatencyMS != nil {
		t.Errorf("unbounded route: %+v", r)
	}
}
