import assert from 'node:assert/strict'
import { test } from 'node:test'
import { analysisQuery, defaultTarget, endpoint, metricOptions, targetLabel } from '../src/domain.ts'
import type { Target } from '../src/types.ts'

const icmp: Target = {
  id: 1, name: '示例 ICMP', kind: 'icmp', host: 'probe.invalid', port: 0, family: 4,
  path: '', enabled: true, authorized: true, node_ids: [2, 8], interval_sec: 60, max_bytes: 0,
}
const https: Target = { ...icmp, id: 2, kind: 'https', name: '示例站点', port: 443, path: '/health' }
const download: Target = {
  ...https, id: 3, kind: 'throughput', name: '下载', interval_sec: 3600, max_bytes: 65536, path: '/sample',
}

test('默认优先选择启用的 ICMP，再选择普通服务，最后回退到其他目标', () => {
  const stopped = { ...icmp, enabled: false }
  const trace: Target = { ...icmp, kind: 'trace', id: 4, interval_sec: 300 }
  assert.equal(defaultTarget([download, https, icmp]), icmp)
  assert.equal(defaultTarget([stopped, trace, download, https]), https)
  assert.equal(defaultTarget([stopped, download]), download)
  assert.equal(defaultTarget([stopped]), stopped)
  assert.equal(defaultTarget([]), undefined)
})

test('端点正确显示 IPv6、端口和路径，目标标签区分协议、地址族与状态', () => {
  assert.equal(endpoint(icmp), 'probe.invalid')
  assert.equal(endpoint(https), 'probe.invalid:443/health')
  const v6: Target = { ...https, host: '2001:db8::1', port: 8443, family: 6, enabled: false }
  assert.equal(endpoint(v6), '[2001:db8::1]:8443/health')
  assert.equal(targetLabel(v6), '示例站点 · HTTPS · IPv6（停用）')
  assert.equal(targetLabel(icmp), '示例 ICMP · IPv4')
})

test('仅 ICMP 显示丢包率，吞吐量指标依赖下载服务', () => {
  assert.deepEqual(metricOptions(icmp), ['latency_ms', 'jitter_ms', 'loss_pct', 'availability'])
  assert.deepEqual(metricOptions(https), ['latency_ms', 'jitter_ms', 'availability'])
  assert.deepEqual(metricOptions(https, true), ['latency_ms', 'jitter_ms', 'availability', 'avg_mbps', 'peak_mbps'])
  assert.deepEqual(metricOptions(download), ['avg_mbps', 'peak_mbps', 'availability'])
})

test('预设查询只提交主目标与时间范围，省略空节点列表及未选择的下载服务', () => {
  const query = analysisQuery({ targetId: 2, nodeIds: [] }, { period: '1h' }, 7200)
  assert.deepEqual(Object.fromEntries(new URLSearchParams(query)), {
    target_id: '2', from: '3600', to: '7200',
  })
})

test('自定义查询保留端点、节点顺序、独立下载目标和采样步长', () => {
  const query = analysisQuery({
    targetId: https.id, nodeIds: [8, 2], bandwidthTargetId: download.id, step: 600,
  }, { period: 'custom', from: 0, to: 3600 }, 7200)
  assert.deepEqual(Object.fromEntries(new URLSearchParams(query)), {
    target_id: '2', from: '0', to: '3600', node_ids: '8,2', bandwidth_target_id: '3', step: '600',
  })
})
