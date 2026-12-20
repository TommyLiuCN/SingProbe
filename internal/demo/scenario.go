// Package demo simulates a small, isolated fleet. It never opens a network
// connection or creates working credentials.
package demo

import (
	"fmt"
	"math"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

const (
	minute  = 60
	hour    = 60 * minute
	day     = 24 * hour
	history = 30 * day
)

var beijing = time.FixedZone("UTC+8", 8*hour)

// Windows repeat with an offset relative to the initial launch, including in
// the backfilled history. Different periods avoid synchronized incidents.
type window struct {
	period, ago, duration int64
}

func (w window) active(elapsed int64) bool {
	t := (elapsed + w.ago) % w.period
	if t < 0 {
		t += w.period
	}
	return t < w.duration
}

var (
	cpuSpike = window{2*day + 77*minute, 48 * minute, 4 * minute}
	busy     = window{9*day + 13*minute, 6*hour + 10*minute, 2 * minute}
)

type profile struct {
	model.Node
	expiryDays                             int
	latency, variation, evening, bandwidth float64
	loss, outage                           window
}

var fleet = [...]profile{
	{
		Node: model.Node{
			ID: 1, Name: "香港 HK-01", Provider: "海湾云", Region: "中国香港",
			Config: "2 vCPU · 4 GB · 80 GB", Price: 98, BillingMonths: 1, Line: "精品优化线路",
			System: model.System{OS: "Debian 12", CPU: "AMD EPYC 7543P", Cores: 2, MemoryMB: 4096, DiskGB: 80, Version: model.Version + "-demo"},
		},
		expiryDays: 22, latency: 28, variation: 2.2, evening: 8, bandwidth: 255,
		loss:   window{2*day + 29*minute, 17*hour + 14*minute, minute},
		outage: window{15*day + 51*minute, 7*day + 4*hour, minute},
	},
	{
		Node: model.Node{
			ID: 2, Name: "东京 JP-02", Provider: "樱桥网络", Region: "日本东京",
			Config: "2 vCPU · 2 GB · 50 GB", Price: 174, BillingMonths: 3, Line: "普通优化线路",
			System: model.System{OS: "Ubuntu 24.04 LTS", CPU: "Intel Xeon Gold 6338", Cores: 2, MemoryMB: 2048, DiskGB: 50, Version: model.Version + "-demo"},
		},
		expiryDays: 54, latency: 49, variation: 4.5, evening: 25, bandwidth: 140,
		loss:   window{11*hour + 12*minute, 3*hour + 47*minute, 2 * minute},
		outage: window{3*day + 17*minute, 22 * hour, 2 * minute},
	},
	{
		Node: model.Node{
			ID: 3, Name: "洛杉矶 US-03", Provider: "西岸云", Region: "美国洛杉矶",
			Config: "1 vCPU · 1 GB · 25 GB", Price: 276, BillingMonths: 12, Line: "国际普通线路",
			System: model.System{OS: "Debian 12", CPU: "AMD EPYC 7B13", Cores: 1, MemoryMB: 1024, DiskGB: 25, Version: model.Version + "-demo"},
		},
		expiryDays: 6, latency: 154, variation: 8.5, evening: 64, bandwidth: 78,
		loss:   window{5*hour + 43*minute, 26 * minute, 3 * minute},
		outage: window{12*hour + 56*minute, 84 * minute, 4 * minute},
	},
}

// All names are under the explicitly invalid TLD. HTTP(S) measures a nearby
// edge, while ICMP, TCP, TLS, the download and trace share the long-haul route.
var services = [...]model.Target{
	{ID: 1, Name: "上海 · ICMP", Kind: "icmp", Host: "sh.demo.invalid", Family: 4, IntervalSec: minute},
	{ID: 2, Name: "上海 · 下载", Kind: "throughput", Host: "sh.demo.invalid", Port: 443, Path: "/4MiB", Family: 4, IntervalSec: hour, MaxBytes: 4 << 20},
	{ID: 3, Name: "上海 · TCP", Kind: "tcp", Host: "sh.demo.invalid", Port: 443, Family: 4, IntervalSec: 10 * minute},
	{ID: 4, Name: "上海 · DNS", Kind: "dns", Host: "sh.demo.invalid", Family: 4, IntervalSec: 15 * minute},
	{ID: 5, Name: "边缘 · HTTP", Kind: "http", Host: "edge.demo.invalid", Port: 80, Path: "/health", Family: 4, IntervalSec: 15 * minute},
	{ID: 6, Name: "边缘 · HTTPS", Kind: "https", Host: "edge.demo.invalid", Port: 443, Path: "/health", Family: 4, IntervalSec: 15 * minute},
	{ID: 7, Name: "上海 · TLS", Kind: "tls", Host: "sh.demo.invalid", Port: 443, Family: 4, IntervalSec: 10 * minute},
	{ID: 8, Name: "上海 · 路径", Kind: "trace", Host: "sh.demo.invalid", Family: 4, IntervalSec: 30 * minute},
	{ID: 9, Name: "上海 · TCP v6", Kind: "tcp", Host: "sh.demo.invalid", Port: 443, Family: 6, IntervalSec: 10 * minute},
}

// noise maps a timestamp and channel to [-1, 1). The same observation can
// always be reproduced in isolation, independent of tick order or restarts.
func noise(t, channel int64) float64 {
	x := uint64(t) + uint64(channel)*0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	x ^= x >> 31
	return float64(x>>11)*(2.0/(1<<53)) - 1
}

func smooth(t, span, channel int64) float64 {
	u := float64(t%span) / float64(span)
	u = u * u * (3 - 2*u)
	return noise(t/span, channel)*(1-u) + noise(t/span+1, channel)*u
}

// Peak congestion follows the simulated traffic, independent of what hours
// users choose to analyze. The ramps avoid discontinuities at 19:00 and 23:00.
func peak(at int64) float64 {
	local := (at + 8*hour) % day
	x := max(0, min(1, float64(min(local-18*hour, 24*hour-local))/float64(90*minute)))
	return x * x * (3 - 2*x)
}

func (p profile) machine(at, launch int64) (model.System, string) {
	s := p.System
	s.CPUPercent = round(10 + 4*float64(p.ID) + 7*smooth(at, 5*minute, p.ID) + 3*noise(at, p.ID) + 12*peak(at))
	if p.ID == 2 && cpuSpike.active(at-launch) {
		s.CPUPercent = round(95 + 3*noise(at, p.ID))
	}
	s.Load1 = round(float64(s.Cores) * s.CPUPercent / 100)
	s.MemoryPercent = round(27 + 8*float64(p.ID) + 6*smooth(at, hour, p.ID) + 0.8*noise(at, 10+p.ID))
	s.DiskPercent = round(15 + 9*float64(p.ID) + 0.8*smooth(at, day, p.ID))
	year, month, date := time.Unix(launch, 0).In(beijing).Date()
	expiry := time.Date(year, month, date+p.expiryDays, 0, 0, 0, 0, beijing)
	// Preserve the billing day after a short month. For instance, an
	// initial January 31 expiry becomes February 28 and then March 31.
	billingDay := expiry.Day()
	today := time.Unix(at, 0).In(beijing)
	for !today.Before(expiry.AddDate(0, 0, 1)) {
		y, m, _ := expiry.Date()
		m += time.Month(p.BillingMonths)
		last := time.Date(y, m+1, 0, 0, 0, 0, 0, beijing).Day()
		expiry = time.Date(y, m, min(billingDay, last), 0, 0, 0, 0, beijing)
	}
	return s, expiry.Format(time.DateOnly)
}

// route combines short-lived queueing, small changes in the baseline and an
// occasional local burst, with distinct timing and severity on each link.
func (p profile) route(at int64) (rtt, spread float64) {
	k := p.ID * 100
	load := peak(at) * (1 + .10*noise((at+8*hour)/day, k+1))
	wave := .8*smooth(at, 5*minute, k+2) + .85*smooth(at, 23*minute, k+3) + .75*smooth(at, 82*minute, k+4) + .7*noise(at, k+5)
	block := at / (2 * hour)
	center := float64(hour) + 38*minute*noise(block, k+6)
	width := 9*minute + 5*minute*noise(block, k+7)
	burst := max(0, 1-math.Abs(float64(at%(2*hour))-center)/width) * (3 + 1.5*noise(block, k+8))
	rtt = p.latency + p.evening*load + p.variation*(wave*(1+.45*load)+burst)
	spread = p.variation * (.68 + .52*load + .22*burst)
	return rtt, spread
}

// Short evening bursts vary by local day. The more constrained routes
// lose extra packets under load even outside the recurring fault windows.
func (p profile) eveningLoss(at int64) bool {
	if p.ID == 1 {
		return false
	}
	local := at + 8*hour
	t := local % day
	start := 20*hour + int64(20*minute*noise(local/day, p.ID+300))
	if p.ID == 2 {
		return t >= start && t < start+2*minute
	}
	return (t >= start && t < start+4*minute) || (t >= start+2*hour && t < start+2*hour+4*minute)
}

func round(v float64) float64 { return math.Round(v*100) / 100 }

func value(v float64) *float64 {
	r := round(v)
	return &r
}

func (p profile) observation(t model.Target, at, launch int64) model.Result {
	r := model.Result{At: at, TargetID: t.ID, Status: "ok"}
	elapsed := at - launch
	if t.Kind == "icmp" && p.ID == 3 && busy.active(elapsed) {
		r.Status, r.Reason = "missing", "busy"
		return r
	}
	if t.Host == "sh.demo.invalid" && t.Kind != "dns" && p.outage.active(elapsed) {
		r.Status, r.Reason = "failed", "timeout"
		if t.Kind == "icmp" {
			r.LossPct = value(100)
		}
		return r
	}
	rtt, spread := p.route(at)
	k := p.ID*1000 + t.ID*10
	wiggle := noise(at, k)
	switch t.Kind {
	case "icmp":
		// Sample individual echoes so latency, packet loss and jitter describe
		// the same three-packet attempt. A lone echo has no jitter estimate.
		replies := 3
		if p.loss.active(elapsed) || p.eveningLoss(at) {
			replies = 2
			if noise(at, k+1) > .5 {
				replies = 1
			}
		}
		r.LossPct = value(100 * float64(3-replies) / 3)
		var sum, diff, last float64
		for i := 0; i < replies; i++ {
			echo := rtt + spread*noise(at, k+int64(i)+2)
			sum += echo
			if i > 0 {
				diff += math.Abs(echo - last)
			}
			last = echo
		}
		r.LatencyMS = value(sum / float64(replies))
		if replies > 1 {
			r.JitterMS = value(diff / float64(replies-1))
		}
		return r
	case "throughput":
		r.Bytes = t.MaxBytes
		r.Mbps = value(p.bandwidth * (1 + .12*wiggle - (.09+.13*float64(p.ID))*peak(at)))
		return r
	case "dns":
		rtt = 3 + float64(p.ID)*2 + 2*wiggle + 3*peak(at)
	case "http", "https":
		rtt = 19 + 6*float64(p.ID) + 4*wiggle + 6*peak(at)
		if t.Kind == "https" {
			rtt += 11
		}
	case "tls":
		rtt += 4 + spread*wiggle
	case "tcp":
		rtt += 1 + spread*wiggle
		if t.Family == 6 {
			rtt *= 1.08
		}
	case "trace":
		for i := 1; i <= 7; i++ {
			h := model.Hop{TTL: i}
			if i != 3 {
				h.IP = fmt.Sprintf("192.0.2.%d", int(p.ID)*10+i)
				h.LatencyMS = value(rtt * float64(i*i) / 49)
			}
			r.Hops = append(r.Hops, h)
		}
	}
	r.LatencyMS = value(rtt)
	return r
}
