import assert from 'node:assert/strict'
import { test } from 'node:test'
import { combined, fmt, mean, metricText, monthly, sparkValues } from '../src/domain.ts'
import type { Metrics, NodeAnalysis } from '../src/types.ts'

const empty: Metrics = {
  ok: 0, failed: 0, missing: 0, latency_ms: null, jitter_ms: null, loss_pct: null,
  availability: null, p50: null, p95: null, p99: null, avg_mbps: null, peak_mbps: null,
}

function row(values: Partial<Metrics>[]): NodeAnalysis {
  return {
    node: {
      id: 1, name: '测试节点', region: '', line: '', config: '', expires: '', provider: '',
      price: 0, billing_months: 1, last_seen: 0, online: false, revoked: false,
      system: {
        os: '', cpu: '', cores: 0, cpu_percent: 0, memory_mb: 0, memory_percent: 0,
        disk_gb: 0, disk_percent: 0, load1: 0, version: '',
      },
    },
    summary: empty, peak: empty, off_peak: empty, monthly_cost: 0, score: null,
    components: { latency: null, jitter: null, loss: null, availability: null, throughput: null, cost: null },
    series: values.map((sample, i) => ({ ...empty, ...sample, at: i * 60 })),
  }
}

test('无值和无效数值显示破折号，实测零值保留单位及精度', () => {
  for (const value of [null, undefined, NaN, Infinity, -Infinity]) assert.equal(fmt(value, 2, ' ms'), '—')
  assert.equal(metricText('availability', null), '—')
  assert.equal(metricText('loss_pct', 0), '0.00%')
  assert.equal(metricText('latency_ms', 0), '0.0 ms')
  assert.equal(metricText('jitter_ms', 3.5), '3.50 ms')
  assert.equal(metricText('avg_mbps', 12.34), '12.3 Mbps')
})

test('普通指标按有值节点求平均，缺测不补零', () => {
  assert.equal(mean([]), null)
  assert.equal(mean([null, null]), null)
  assert.equal(mean([0, null, 8]), 4)
  assert.equal(combined([
    { ...empty, ok: 100, latency_ms: 10 }, { ...empty, ok: 1, latency_ms: 30 }, empty,
  ], 'latency_ms'), 20)
})

test('整体可用率合并成功和失败次数，排除缺测，不能平均各节点百分比', () => {
  const missing = { ...empty, missing: 100 }
  assert.equal(combined([missing], 'availability'), null)
  assert.equal(combined([{ ...empty, failed: 3 }], 'availability'), 0)
  assert.equal(combined([
    { ...empty, ok: 1, availability: 100 },
    { ...empty, ok: 2, failed: 7, availability: 100 * 2 / 9 },
    missing,
  ], 'availability'), 30)
})

test('迷你趋势保留空白区段、有效零值及不足一组的尾部', () => {
  assert.deepEqual(sparkValues([], 'latency_ms'), [])
  const a = row([{ latency_ms: 0 }, {}, {}, {}, { latency_ms: 9 }])
  const b = row([{ latency_ms: 6 }, { latency_ms: 12 }])
  assert.deepEqual(sparkValues([a], 'latency_ms'), [0, null, null, null, 9])
  assert.deepEqual(sparkValues([a, b], 'latency_ms', 3), [6, null, 9])
})

test('可用率趋势按每个压缩窗口内的实际尝试次数计算', () => {
  const data = row([{ ok: 1 }, { ok: 1, failed: 6 }, { missing: 10 }, {}])
  assert.deepEqual(sparkValues([data], 'availability', 2), [25, null])
})

test('月均成本按付费周期折算，免费与无效周期分开处理', () => {
  assert.equal(monthly({ price: 150, billing_months: 12 }), 12.5)
  assert.equal(monthly({ price: 0, billing_months: 1 }), 0)
  assert.equal(monthly({ price: 150, billing_months: 0 }), null)
})
