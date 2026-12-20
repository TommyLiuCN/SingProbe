package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"math"
	"net"
	"net/netip"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const echoCount = 3

// Linux ping sockets are limited to echo datagrams and do not require a raw
// socket capability. A host whose ping_group_range forbids this GID records a
// missing sample, not a failed service or fake 100% packet loss.
func ping(ctx context.Context, r *model.Result, ip netip.Addr) {
	network, bind := "udp4", "0.0.0.0"
	if ip.Is6() {
		network, bind = "udp6", "::"
	}
	conn, err := icmp.ListenPacket(network, bind)
	if err != nil {
		problem(r, "unreachable", err)
		return
	}
	defer conn.Close()
	runBurst(ctx, r, conn, ip)
}

func runBurst(ctx context.Context, r *model.Result, c net.PacketConn, ip netip.Addr) {
	var rtts []float64
	for seq := 1; seq <= echoCount; seq++ {
		if ctx.Err() != nil {
			problem(r, "timeout", ctx.Err())
			return
		}
		elapsed, err := echo(c, ip, seq)
		if err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				continue
			}
			problem(r, "unreachable", err)
			return
		}
		rtts = append(rtts, ms(elapsed))
	}
	loss := 100 * float64(echoCount-len(rtts)) / echoCount
	r.LossPct = &loss
	if len(rtts) == 0 {
		problem(r, "timeout", nil)
		return
	}
	var sum, diff float64
	for i, v := range rtts {
		sum += v
		if i > 0 {
			diff += math.Abs(v - rtts[i-1])
		}
	}
	avg := sum / float64(len(rtts))
	r.Status = "ok"
	r.LatencyMS = &avg
	if len(rtts) > 1 {
		j := diff / float64(len(rtts)-1)
		r.JitterMS = &j
	}
}

func echo(c net.PacketConn, ip netip.Addr, seq int) (time.Duration, error) {
	var request, reply icmp.Type = ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply
	if ip.Is6() {
		request, reply = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply
	}
	// The kernel chooses the ping socket's ID. Bind replies to the exact peer,
	// a sequence number and a fresh nonce, not the user-space ID field.
	nonce := make([]byte, 16)
	rand.Read(nonce)
	msg := icmp.Message{Type: request, Body: &icmp.Echo{Seq: seq, Data: nonce}}
	packet, err := msg.Marshal(nil)
	if err != nil {
		return 0, err
	}
	dst := net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0))
	start := time.Now()
	if err = c.SetDeadline(start.Add(time.Second)); err != nil {
		return 0, err
	}
	if _, err = c.WriteTo(packet, dst); err != nil {
		return 0, err
	}
	var buf [512]byte
	for i := 0; i < 16; i++ {
		n, from, err := c.ReadFrom(buf[:])
		if err != nil {
			return 0, err
		}
		peer, ok := from.(*net.UDPAddr)
		if !ok || peer.AddrPort().Addr().Unmap() != ip {
			continue
		}
		response, err := icmp.ParseMessage(reply.Protocol(), buf[:n])
		if err != nil || response.Type != reply || response.Code != 0 {
			continue
		}
		body, ok := response.Body.(*icmp.Echo)
		if ok && body.Seq == seq && bytes.Equal(body.Data, nonce) {
			return time.Since(start), nil
		}
	}
	return 0, context.DeadlineExceeded
}
