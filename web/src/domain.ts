import type { Criterion, Incident, Kind, Measure, Metrics, NodeAnalysis, Settings, Target, VPS } from './types.ts'

const beijingOffset = 8 * 3600
export const now = () => Math.floor(Date.now() / 1000)

// Fixed UTC+8 is intentional for Beijing time, including custom form inputs.
export function bj(ts: number, format: 'day' | 'clock' | 'time' | 'short' | 'full' | 'input' = 'full') {
  const iso = new Date((ts + beijingOffset) * 1000).toISOString()
  switch (format) {
    case 'input': return iso.slice(0, 16)
    case 'day': return iso.slice(0, 10)
    case 'time': return iso.slice(11, 16)
    case 'clock': return iso.slice(11, 19)
    case 'short': return iso.slice(5, 16).replace('T', ' ')
    case 'full': return iso.slice(0, 19).replace('T', ' ')
  }
}

export function inputTimestamp(value: string): number {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)) return NaN
  const ts = Date.parse(value + ':00+08:00') / 1000
  return Number.isFinite(ts) && bj(ts, 'input') === value ? ts : NaN
}

export function relativeTime(ts: number, current = now()) {
  if (!ts) return '暂无心跳'
  const age = Math.max(0, current - ts)
  if (age < 10) return '刚刚'
  if (age < 60) return `${age} 秒前`
  if (age < 3600) return `${Math.floor(age / 60)} 分钟前`
  if (age < 86400) return `${Math.floor(age / 3600)} 小时前`
  return bj(ts, 'short')
}

export function intervalLabel(interval: number) {
  if (interval > 0 && interval % 86400 === 0) return `${interval / 86400} 天`
  if (interval > 0 && interval % 3600 === 0) return `${interval / 3600} 小时`
  if (interval > 0 && interval % 60 === 0) return `${interval / 60} 分钟`
  return `${interval} 秒`
}

export function peakWindows(from: number, to: number, settings: Pick<Settings, 'peak_start' | 'peak_end'>) {
  const seconds = (s: string) => Number(s.slice(0, 2)) * 3600 + Number(s.slice(3, 5)) * 60
  const start = seconds(settings.peak_start)
  const end = seconds(settings.peak_end)
  const midnight = Math.floor((from + beijingOffset) / 86400) * 86400 - beijingOffset
  const windows: [number, number][] = []
  for (let d = midnight - 86400; d < to; d += 86400) {
    const a = Math.max(d + start, from)
    const b = Math.min(d + end + (end < start ? 86400 : 0), to)
    if (b > a) windows.push([a, b])
  }
  return windows
}

export function fmt(value: Measure | undefined, digits = 1, unit = '') {
  if (value == null || !Number.isFinite(value)) return '—'
  return value.toFixed(digits) + unit
}

export function mean(values: Measure[]): Measure {
  let total = 0
  let count = 0
  for (const n of values) {
    if (n == null) continue
    total += n
    count++
  }
  return count ? total / count : null
}

export const metrics = {
  latency_ms: { label: '延迟', unit: 'ms', digits: 1 },
  jitter_ms: { label: '抖动', unit: 'ms', digits: 2 },
  loss_pct: { label: '丢包率', unit: '%', digits: 2 },
  availability: { label: '可用率', unit: '%', digits: 2 },
  avg_mbps: { label: '平均吞吐量', unit: 'Mbps', digits: 1 },
  peak_mbps: { label: '峰值吞吐量', unit: 'Mbps', digits: 1 },
  p50: { label: 'P50', unit: 'ms', digits: 1 },
  p95: { label: 'P95', unit: 'ms', digits: 1 },
  p99: { label: 'P99', unit: 'ms', digits: 1 },
} as const

export type MetricKey = keyof typeof metrics

export function metricText(key: MetricKey, value: Measure | undefined) {
  const { unit, digits } = metrics[key]
  return fmt(value, digits, unit === '%' ? '%' : ' ' + unit)
}

export function combined(ms: Metrics[], key: MetricKey): Measure {
  if (key !== 'availability') return mean(ms.map(m => m[key]))
  const ok = ms.reduce((n, m) => n + m.ok, 0)
  const attempts = ms.reduce((n, m) => n + m.ok + m.failed, 0)
  return attempts ? ok / attempts * 100 : null
}

export function sparkValues(rows: NodeAnalysis[], key: MetricKey, maxPoints = 42): Measure[] {
  const count = Math.max(0, ...rows.map(r => r.series.length))
  if (!count) return []
  const step = Math.ceil(count / maxPoints)
  const points: Measure[] = []
  for (let i = 0; i < count; i += step) {
    points.push(combined(rows.flatMap(r => r.series.slice(i, i + step)), key))
  }
  return points
}

export const criteria: Record<Criterion, { label: string; formula: string }> = {
  latency: { label: '平均延迟', formula: '100 × (1 − 延迟 / 300 ms)' },
  jitter: { label: '平均抖动', formula: '100 × (1 − 抖动 / 50 ms)' },
  loss: { label: '丢包率', formula: '100 × (1 − 丢包率 / 10%)' },
  availability: { label: '可用率', formula: '可用率百分数（如 99% 得 99）' },
  throughput: { label: '平均吞吐量', formula: '100 × 平均下载速率 / 100 Mbps' },
  cost: { label: '月均成本', formula: '100 × (1 − 成本 / ¥200)' },
}
export const criterionKeys = Object.keys(criteria) as Criterion[]

export const kinds: Record<Kind, string> = {
  icmp: 'ICMP', tcp: 'TCP', dns: 'DNS', http: 'HTTP', https: 'HTTPS', tls: 'TLS',
  throughput: '吞吐量', trace: '网络路径',
}

export function endpoint(t: Target) {
  const host = t.host.includes(':') ? '[' + t.host + ']' : t.host
  const port = t.port > 0 ? ':' + t.port : ''
  return host + port + t.path
}

export function targetLabel(t: Target) {
  const type = kinds[t.kind]
  const suffix = t.name.toUpperCase().includes(type) ? '' : ' · ' + type
  return `${t.name}${suffix} · IPv${t.family}${t.enabled ? '' : '（停用）'}`
}

export function defaultTarget(targets: Target[]) {
  return targets.find(t => t.enabled && t.kind === 'icmp')
    ?? targets.find(t => t.enabled && !['trace', 'throughput'].includes(t.kind))
    ?? targets.find(t => t.enabled)
    ?? targets[0]
}

export function metricOptions(t: Target, throughput = false): MetricKey[] {
  if (t.kind === 'throughput') return ['avg_mbps', 'peak_mbps', 'availability']
  const keys: MetricKey[] = ['latency_ms', 'jitter_ms']
  if (t.kind === 'icmp') keys.push('loss_pct')
  keys.push('availability')
  if (throughput) keys.push('avg_mbps', 'peak_mbps')
  return keys
}

export const incidentLabels: Record<Incident['kind'], string> = {
  latency: '延迟过高',
  loss: '丢包异常',
  offline: '节点离线',
  cpu: 'CPU 使用率过高',
  memory: '内存使用率过高',
  disk: '磁盘使用率过高',
  expiry: 'VPS 到期提醒',
  failure: '目标测试失败',
}

export function monthly(node: Pick<VPS, 'price' | 'billing_months'>) {
  return node.billing_months > 0 ? node.price / node.billing_months : null
}

export function countryFlag(region: string): string {
  const flags: [RegExp, string][] = [
    [/香港|Hong Kong|\bHK\b/i, '🇭🇰'], [/东京|大阪|日本|Japan|Tokyo|\bJP\b/i, '🇯🇵'],
    [/洛杉矶|美国|圣何塞|纽约|西雅图|United States|\bUSA?\b/i, '🇺🇸'],
    [/新加坡|Singapore|\bSG\b/i, '🇸🇬'], [/韩国|首尔|Korea|\bKR\b/i, '🇰🇷'],
    [/英国|伦敦|London|\b(UK|GB)\b/i, '🇬🇧'], [/德国|法兰克福|Germany|\bDE\b/i, '🇩🇪'],
    [/荷兰|阿姆斯特丹|\bNL\b/i, '🇳🇱'], [/法国|巴黎|\bFR\b/i, '🇫🇷'],
    [/加拿大|多伦多|\bCA\b/i, '🇨🇦'], [/澳大利亚|悉尼|\bAU\b/i, '🇦🇺'],
    [/上海|广州|深圳|北京|中国|\bCN\b/i, '🇨🇳'],
  ]
  return flags.find(([expr]) => expr.test(region))?.[1] || ''
}

export type Period = '1h' | '6h' | '24h' | '7d' | '30d' | 'custom'
export const periods: Record<Period, string> = {
  '1h': '1 小时', '6h': '6 小时', '24h': '24 小时', '7d': '7 天', '30d': '30 天', custom: '自定义',
}

export type TimeRange = { period: Exclude<Period, 'custom'> } | { period: 'custom'; from: number; to: number }

export function bounds(range: TimeRange, to = now()) {
  if (range.period === 'custom') return { from: range.from, to: range.to }
  const seconds = { '1h': 3600, '6h': 21600, '24h': 86400, '7d': 604800, '30d': 2592000 }
  return { from: to - seconds[range.period], to }
}

export interface Selection {
  targetId: number
  nodeIds?: number[]
  bandwidthTargetId?: number
  step?: number
}

export function analysisQuery(selection: Selection, range: TimeRange, nowSeconds = now()): string {
  const { from, to } = bounds(range, nowSeconds)
  const p = new URLSearchParams({ target_id: String(selection.targetId), from: String(from), to: String(to) })
  if (selection.nodeIds?.length) p.set('node_ids', selection.nodeIds.join(','))
  if (selection.bandwidthTargetId) p.set('bandwidth_target_id', String(selection.bandwidthTargetId))
  if (selection.step) p.set('step', String(selection.step))
  return p.toString()
}
