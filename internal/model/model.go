// Package model contains the shared v1 wire types. All instants are Unix seconds.
package model

const (
	Version      = "0.1.0"
	HeartbeatSec = 15
	OfflineSec   = 60
)

type Node struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Provider      string  `json:"provider"`
	Region        string  `json:"region"`
	Config        string  `json:"config"`
	Price         float64 `json:"price"` // CNY per billing period
	BillingMonths int     `json:"billing_months"`
	Line          string  `json:"line"`
	Expires       string  `json:"expires"` // YYYY-MM-DD in Asia/Shanghai, or empty
	LastSeen      int64   `json:"last_seen"`
	Online        bool    `json:"online"`
	Revoked       bool    `json:"revoked"`
	System        System  `json:"system"`
}

type System struct {
	OS            string  `json:"os"`
	CPU           string  `json:"cpu"`
	Cores         int     `json:"cores"`
	CPUPercent    float64 `json:"cpu_percent"`
	MemoryMB      int64   `json:"memory_mb"`
	MemoryPercent float64 `json:"memory_percent"`
	DiskGB        float64 `json:"disk_gb"`
	DiskPercent   float64 `json:"disk_percent"`
	Load1         float64 `json:"load1"`
	Version       string  `json:"version"`
}

type Target struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`   // icmp,tcp,dns,http,https,tls,throughput,trace
	Host        string  `json:"host"`   // bare hostname or unbracketed IP
	Port        int     `json:"port"`   // zero for icmp,dns,trace
	Path        string  `json:"path"`   // http,https,throughput only
	Family      int     `json:"family"` // 4 or 6
	IntervalSec int     `json:"interval_sec"`
	MaxBytes    int64   `json:"max_bytes"` // only for throughput, HTTPS download
	Enabled     bool    `json:"enabled"`
	Authorized  bool    `json:"authorized"`
	NodeIDs     []int64 `json:"node_ids"` // blank when distributed to an agent
}

type Hop struct {
	TTL       int      `json:"ttl"`
	IP        string   `json:"ip"`
	LatencyMS *float64 `json:"latency_ms"`
}

// Result is bound to the authenticated node and immutable target by the server.
type Result struct {
	TargetID  int64    `json:"target_id"`
	At        int64    `json:"at"`
	Status    string   `json:"status"` // ok,failed,missing
	Reason    string   `json:"reason"` // safe short code
	LatencyMS *float64 `json:"latency_ms"`
	JitterMS  *float64 `json:"jitter_ms"`
	LossPct   *float64 `json:"loss_pct"`
	Mbps      *float64 `json:"mbps"`
	Bytes     int64    `json:"bytes"`
	Hops      []Hop    `json:"hops,omitempty"`
}

type Heartbeat struct {
	System  System   `json:"system"`
	Results []Result `json:"results"`
}
type Plan struct {
	NodeID     int64    `json:"node_id"`
	ServerTime int64    `json:"server_time"`
	Targets    []Target `json:"targets"`
}
type Weights struct {
	Latency      float64 `json:"latency"`
	Jitter       float64 `json:"jitter"`
	Loss         float64 `json:"loss"`
	Availability float64 `json:"availability"`
	Throughput   float64 `json:"throughput"`
	Cost         float64 `json:"cost"`
}
type Settings struct {
	PeakStart     string  `json:"peak_start"`
	PeakEnd       string  `json:"peak_end"`
	Weights       Weights `json:"weights"`
	RawDays       int     `json:"raw_days"`
	AggregateDays int     `json:"aggregate_days"`
}

func DefaultSettings() Settings {
	return Settings{"19:00", "23:00", Weights{25, 10, 20, 25, 10, 10}, 30, 365}
}

type Rule struct {
	Kind        string  `json:"kind"` // latency,loss,offline,cpu,memory,disk,expiry
	Enabled     bool    `json:"enabled"`
	Threshold   float64 `json:"threshold"`
	CooldownSec int     `json:"cooldown_sec"`
}
type Event struct {
	ID         int64  `json:"id"`
	NodeID     int64  `json:"node_id"`
	TargetID   int64  `json:"target_id"` // zero for node events
	Kind       string `json:"kind"`
	Message    string `json:"message"`
	StartedAt  int64  `json:"started_at"`
	ResolvedAt int64  `json:"resolved_at"` // zero when active
}
