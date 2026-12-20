/** Mirrors internal/model and v1 HTTP responses. Instants are Unix seconds. */
export interface Session {
  authenticated: boolean
  demo: boolean
  version: string
}

export interface SystemInfo {
  os: string
  cpu: string
  cores: number
  cpu_percent: number
  memory_mb: number
  memory_percent: number
  disk_gb: number
  disk_percent: number
  load1: number
  version: string
}

export interface NodeFields {
  name: string
  provider: string
  region: string
  config: string
  price: number
  billing_months: number
  line: string
  expires: string
}

export interface VPS extends NodeFields {
  id: number
  last_seen: number
  online: boolean
  revoked: boolean
  system: SystemInfo
}

export type Kind = 'icmp' | 'tcp' | 'dns' | 'http' | 'https' | 'tls' | 'throughput' | 'trace'

export interface TargetFields {
  name: string
  kind: Kind
  host: string
  port: number
  path: string
  family: 4 | 6
  interval_sec: number
  max_bytes: number
  enabled: boolean
  authorized: boolean
  node_ids: number[]
}

export interface Target extends TargetFields {
  id: number
}

export type Measure = number | null

export interface Latest {
  node_id: number
  target_id: number
  at: number
  status: 'ok' | 'failed' | 'missing'
  reason: string
  latency_ms: Measure
  jitter_ms: Measure
  loss_pct: Measure
  mbps: Measure
  bytes: number
  hops?: { ttl: number; ip: string; latency_ms: Measure }[]
}

export type Criterion = 'latency' | 'jitter' | 'loss' | 'availability' | 'throughput' | 'cost'
export type Weights = Record<Criterion, number>

export interface Settings {
  peak_start: string
  peak_end: string
  weights: Weights
  raw_days: number
  aggregate_days: number
}

export type RuleKind = 'latency' | 'loss' | 'offline' | 'cpu' | 'memory' | 'disk' | 'expiry'

export interface Rule {
  kind: RuleKind
  enabled: boolean
  threshold: number
  cooldown_sec: number
}

export interface Incident {
  id: number
  node_id: number
  target_id: number
  kind: RuleKind | 'failure'
  message: string
  started_at: number
  resolved_at: number
}

export interface Channels {
  webhook: boolean
  telegram: boolean
}

export interface Metrics {
  ok: number
  failed: number
  missing: number
  latency_ms: Measure
  jitter_ms: Measure
  loss_pct: Measure
  availability: Measure
  p50: Measure
  p95: Measure
  p99: Measure
  avg_mbps: Measure
  peak_mbps: Measure
}

export interface Point extends Metrics {
  at: number
}

export interface NodeAnalysis {
  node: VPS
  summary: Metrics
  peak: Metrics
  off_peak: Metrics
  series: Point[]
  monthly_cost: number
  score: Measure
  components: Record<Criterion, Measure>
}

export interface Analysis {
  retained_from?: number
  archived: boolean
  demo: boolean
  from: number
  to: number
  step: number
  target: Target
  bandwidth_target?: Target
  settings: Settings
  nodes: NodeAnalysis[]
}
