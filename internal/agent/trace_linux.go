package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
	"golang.org/x/sys/unix"
)

const (
	tracePort  = 33434
	traceHops  = 24
	hopTimeout = 400 * time.Millisecond
)

type hopState int

const (
	silent hopState = iota
	onward
	reached
	blocked
)

// A single fixed UDP destination port and Linux's per-socket ICMP error queue
// give a path trace without CAP_NET_RAW, subprocesses, or scanning other ports.
func trace(ctx context.Context, r *model.Result, ip netip.Addr) {
	traceWith(ctx, r, ip, probeHop)
}

func traceWith(ctx context.Context, r *model.Result, ip netip.Addr,
	probe func(netip.Addr, int) (netip.Addr, hopState, error)) {
	for ttl := 1; ttl <= traceHops; ttl++ {
		if ctx.Err() != nil {
			problem(r, "timeout", ctx.Err())
			return
		}
		start := time.Now()
		addr, state, err := probe(ip, ttl)
		if err != nil {
			problem(r, "unreachable", err)
			return
		}
		h := model.Hop{TTL: ttl}
		if state != silent {
			if policy.IsPublic(addr) {
				h.IP = addr.String()
			}
			duration := ms(time.Since(start))
			h.LatencyMS = &duration
		}
		r.Hops = append(r.Hops, h)
		switch state {
		case reached:
			r.Status, r.LatencyMS = "ok", h.LatencyMS
			return
		case blocked:
			problem(r, "unreachable", nil)
			return
		}
	}
	problem(r, "timeout", nil)
}

func probeHop(ip netip.Addr, ttl int) (netip.Addr, hopState, error) {
	var none netip.Addr
	var dst unix.Sockaddr
	family, level, recvErr, hops := unix.AF_INET, unix.IPPROTO_IP, unix.IP_RECVERR, unix.IP_TTL
	if ip.Is4() {
		dst = &unix.SockaddrInet4{Port: tracePort, Addr: ip.As4()}
	} else {
		dst = &unix.SockaddrInet6{Port: tracePort, Addr: ip.As16()}
		family, level, recvErr, hops = unix.AF_INET6, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, unix.IPV6_UNICAST_HOPS
	}
	// A fresh connected socket isolates delayed ICMP replies from earlier hops.
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.IPPROTO_UDP)
	if err != nil {
		return none, silent, err
	}
	defer unix.Close(fd)
	if err = unix.SetsockoptInt(fd, level, recvErr, 1); err != nil {
		return none, silent, err
	}
	if err = unix.SetsockoptInt(fd, level, hops, ttl); err != nil {
		return none, silent, err
	}
	if err = unix.Connect(fd, dst); err != nil {
		return none, silent, err
	}
	if _, err = unix.Write(fd, []byte("SingProbe")); err != nil {
		return none, silent, err
	}
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLERR | unix.POLLIN}}
	deadline := time.Now().Add(hopTimeout)
	for time.Now().Before(deadline) {
		n, err := unix.Poll(poll, max(0, int(time.Until(deadline).Milliseconds())))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n == 0 {
			return none, silent, err
		}
		if poll[0].Revents&unix.POLLERR == 0 {
			if poll[0].Revents&unix.POLLIN != 0 {
				// The destination replied to the datagram rather than sending ICMP.
				return ip, reached, nil
			}
			break
		}
		var payload [32]byte
		var control [512]byte
		_, size, _, _, err := unix.Recvmsg(fd, payload[:], control[:], unix.MSG_ERRQUEUE)
		if err != nil {
			return none, silent, err
		}
		messages, err := unix.ParseSocketControlMessage(control[:size])
		if err != nil {
			return none, silent, err
		}
		for _, msg := range messages {
			if int(msg.Header.Level) == level && int(msg.Header.Type) == recvErr {
				addr, state := decodeHop(msg.Data, ip)
				return addr, state, nil
			}
		}
		break
	}
	return none, silent, nil
}

// Linux uapi/linux/errqueue.h: a 16-byte sock_extended_err immediately
// followed by SO_EE_OFFENDER, a native sockaddr_in or sockaddr_in6.
func decodeHop(data []byte, ip netip.Addr) (netip.Addr, hopState) {
	var addr netip.Addr
	if len(data) < 18 {
		return addr, silent
	}
	origin, typ, code := data[4], data[5], data[6]
	family := binary.NativeEndian.Uint16(data[16:18])
	var expired, closed bool
	switch {
	case ip.Is4() && origin == unix.SO_EE_ORIGIN_ICMP && family == unix.AF_INET && len(data) >= 24:
		addr = netip.AddrFrom4([4]byte(data[20:24]))
		expired, closed = typ == 11 && code == 0, typ == 3 && code == 3
	case ip.Is6() && origin == unix.SO_EE_ORIGIN_ICMP6 && family == unix.AF_INET6 && len(data) >= 40:
		addr = netip.AddrFrom16([16]byte(data[24:40]))
		expired, closed = typ == 3 && code == 0, typ == 1 && code == 4
	default:
		return addr, silent
	}
	switch {
	case expired:
		return addr, onward
	case closed && addr == ip:
		return addr, reached
	default:
		return addr, blocked
	}
}
