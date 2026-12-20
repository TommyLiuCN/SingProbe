import type { APIRequestContext } from '@playwright/test'
import type { Analysis, Latest, NodeFields, Settings, TargetFields, VPS } from '../../web/src/types.js'
import { expect, test } from './fixtures.js'

const node: NodeFields = {
  name: '验收节点',
  provider: '本地测试',
  region: '测试区',
  config: '1C1G',
  price: 120,
  billing_months: 12,
  line: '普通优化线路',
  expires: '',
}

// The controller only stores these configurations. No real agent runs in this
// suite and no synthetic client here performs any measurement.
const target = (id: number): TargetFields => ({
  name: '授权测试',
  kind: 'tcp',
  host: 'example.org',
  port: 443,
  path: '',
  family: 4,
  interval_sec: 60,
  max_bytes: 0,
  enabled: true,
  authorized: true,
  node_ids: [id],
})

const heartbeat = (request: APIRequestContext, api: string, token: string, results: Partial<Latest>[] = []) =>
  request.post(`${api}/agent/heartbeat`, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      system: {
        os: 'Linux', cpu: 'Virtual CPU', cores: 1, cpu_percent: 10,
        memory_mb: 1024, memory_percent: 25, disk_gb: 20,
        disk_percent: 32, load1: 0.05, version: '0.1.0',
      },
      results,
    },
  })

test('演示模式拒绝真实探针、节点、任务和通知配置', async ({ request, demo }) => {
  const headers = { Origin: demo.url }
  const nodes = await (await request.get(`${demo.api}/nodes`)).json()
  expect(nodes).toHaveLength(3)
  const url = `${demo.api}/nodes/${nodes[0].id}`
  for (const response of [
    await request.post(`${demo.api}/nodes`, { headers, data: node }),
    await request.post(`${url}/rotate`, { headers, data: {} }),
    await request.post(`${demo.api}/targets`, { headers, data: target(nodes[0].id) }),
    await request.put(`${demo.api}/channels`, { headers, data: { webhook_url: '' } }),
    await heartbeat(request, demo.api, 'demo-has-no-real-agent-credentials'),
  ]) expect([401, 403]).toContain(response.status())
  expect(await (await request.get(`${demo.api}/nodes`)).json()).toHaveLength(3)
})

test('保护会话、拒绝越权目标及超限下载、撤销旧密钥', async ({ request, page, production }) => {
  const { url, api, password } = production
  const headers = { Origin: url }
  const admin = page.request // separate cookie jar from the synthetic probe
  expect((await admin.get(`${api}/nodes`)).status()).toBe(401)
  const login = await admin.post(`${api}/login`, { headers, data: { password } })
  expect(login.ok()).toBe(true)
  const cookie = login.headers()['set-cookie']
  expect(/HttpOnly/i.test(cookie) && /SameSite=(Strict|Lax)/i.test(cookie)).toBe(true)
  const csrf = await admin.post(`${api}/nodes`, { headers: { Origin: 'https://untrusted.invalid' }, data: node })
  expect(csrf.status()).toBe(403)
  const text = await admin.post(`${api}/nodes`, {
    headers: { ...headers, 'Content-Type': 'text/plain' }, data: JSON.stringify(node),
  })
  expect([400, 415]).toContain(text.status())
  expect(await (await admin.get(`${api}/nodes`)).json()).toEqual([])

  const created = await admin.post(`${api}/nodes`, { headers, data: node })
  expect(created.ok()).toBe(true)
  const { node: saved, token } = await created.json()
  expect(token?.length).toBeGreaterThanOrEqual(32)
  const config = target(saved.id)
  const download = { ...config, kind: 'throughput', path: '/', interval_sec: 3600, max_bytes: 65536 }
  for (const data of [
    { ...config, authorized: false },
    { ...config, host: '127.0.0.1' },
    { ...config, host: '169.254.169.254' },
    { ...config, host: '2001:db8::1', family: 6 },
    { ...config, host: '::ffff:10.0.0.7', family: 6 },
    { ...config, host: '203.0.113.0/24' },
    { ...config, node_ids: [] },
    { ...config, interval_sec: 1 },
    { ...download, interval_sec: 3599 },
    { ...download, max_bytes: 8 * 1024 * 1024 + 1 },
  ]) {
    const response = await admin.post(`${api}/targets`, { headers, data })
    expect([400, 422]).toContain(response.status())
  }
  const webhook = await admin.put(`${api}/channels`, {
    headers, data: { webhook_url: 'https://127.0.0.1:443/callback' },
  })
  expect([400, 422]).toContain(webhook.status())
  expect(await (await admin.get(`${api}/targets`)).json()).toEqual([])

  const valid = await admin.post(`${api}/targets`, { headers, data: config })
  expect(valid.ok()).toBe(true)
  const plan = await heartbeat(request, api, token)
  expect(plan.ok()).toBe(true)
  expect(await plan.json()).toMatchObject({
    node_id: saved.id, targets: [{ id: (await valid.json()).id, host: config.host }],
  })
  expect((await request.get(`${api}/nodes`, {
    headers: { Authorization: `Bearer ${token}` },
  })).status()).toBe(401)

  const nodeURL = `${api}/nodes/${saved.id}`
  const rotate = await admin.post(`${nodeURL}/rotate`, { headers, data: {} })
  expect(rotate.ok()).toBe(true)
  const fresh = (await rotate.json()).token
  expect(fresh?.length >= 32 && fresh !== token).toBe(true)
  expect((await heartbeat(request, api, token)).status()).toBe(401)
  const nodeText = await (await admin.get(`${api}/nodes`)).text()
  expect(nodeText.includes(token) || nodeText.includes(fresh) || nodeText.includes('token_hash')).toBe(false)
  expect((await admin.post(`${nodeURL}/revoke`, { headers, data: {} })).ok()).toBe(true)
  expect((await heartbeat(request, api, fresh)).status()).toBe(401)
  expect((await admin.post(`${api}/logout`, { headers, data: {} })).ok()).toBe(true)
  expect((await admin.get(`${api}/nodes`)).status()).toBe(401)
})

test('同一探针只写入授权样本，成功、失败与缺测互相独立', async ({ request, page, production }) => {
  const { url, api, password } = production
  const headers = { Origin: url }
  const admin = page.request
  const create = async (path: string, data: object) => {
    const response = await admin.post(api + path, { headers, data })
    expect(response.ok()).toBe(true)
    return response.json()
  }
  expect((await admin.post(`${api}/login`, { headers, data: { password } })).ok()).toBe(true)
  const first = await create('/nodes', node)
  const other = await create('/nodes', { ...node, name: '另一个节点' })
  const config = target(first.node.id)
  const tcp = await create('/targets', config)
  const tls = await create('/targets', { ...config, name: '握手', kind: 'tls' })
  const echo = await create('/targets', { ...config, name: '回显', kind: 'icmp', port: 0 })
  const otherOnly = await create('/targets', { ...target(other.node.id), name: '独立目标', port: 8443 })
  const at = Math.floor(Date.now() / 1000)
  const response = await heartbeat(request, api, first.token, [
    { target_id: tcp.id, at, status: 'ok', latency_ms: 42 },
    { target_id: tls.id, at, status: 'failed', reason: 'timeout' },
    { target_id: echo.id, at, status: 'missing', reason: 'permission' },
    { target_id: tcp.id, at: at + 1, status: 'ok', latency_ms: 77 }, // too frequent
    { target_id: otherOnly.id, at, status: 'ok', latency_ms: 18 }, // assigned elsewhere
    { target_id: tls.id, at: at + 86400, status: 'ok', latency_ms: 15 }, // invalid clock
  ])
  expect(response.ok()).toBe(true)
  const plan = await response.json()
  expect(plan.node_id).toBe(first.node.id)
  expect(plan.targets.map((t: { id: number }) => t.id)).toEqual([tcp.id, tls.id, echo.id])
  const latest: Latest[] = await (await admin.get(`${api}/latest`)).json()
  expect(latest).toHaveLength(3)
  expect(latest).toEqual(expect.arrayContaining([
    expect.objectContaining({ node_id: first.node.id, target_id: tcp.id, status: 'ok', latency_ms: 42 }),
    expect.objectContaining({ node_id: first.node.id, target_id: tls.id, status: 'failed', latency_ms: null, loss_pct: null }),
    expect.objectContaining({ node_id: first.node.id, target_id: echo.id, status: 'missing', latency_ms: null, loss_pct: null }),
  ]))
  expect(await (await admin.get(`${api}/latest?node_id=${other.node.id}`)).json()).toEqual([])

  await test.step('按目标分析同一秒的样本，区分零分与无评分', async () => {
    const settings: Settings = await (await admin.get(`${api}/settings`)).json()
    const beijing = (offset: number) => new Date((at + 8 * 3600 + offset) * 1000).toISOString().slice(11, 16)
    const weights = { latency: 1, jitter: 0, loss: 0, availability: 3, throughput: 100, cost: 0 }
    const configure = async (start: string, end: string, next: Settings['weights']) => {
      const data = { ...settings, peak_start: start, peak_end: end, weights: next }
      expect((await admin.put(`${api}/settings`, { headers, data })).ok()).toBe(true)
    }
    const analyze = async (id: number) => {
      const res = await admin.get(`${api}/analysis?target_id=${id}&from=${at}&to=${at + 1}`)
      expect(res.ok()).toBe(true)
      const report: Analysis = await res.json()
      expect(report.nodes).toHaveLength(1)
      const [row] = report.nodes
      expect(row.node.id).toBe(first.node.id)
      expect(row.series).toEqual([{ at, ...row.summary }])
      return row
    }

    await configure(beijing(0), beijing(60), weights)
    const success = await analyze(tcp.id)
    expect(success.peak).toEqual(success.summary)
    expect(success.summary).toMatchObject({ ok: 1, failed: 0, missing: 0, latency_ms: 42, availability: 100 })
    expect(success.components).toMatchObject({ latency: 86, availability: 100, cost: 95, throughput: null })
    // Exclude unavailable throughput and zero-weight cost from the denominator.
    expect(success.score).toBeCloseTo((86 + 3 * 100) / 4, 6)
    const failure = await analyze(tls.id)
    expect(failure.summary).toMatchObject({ ok: 0, failed: 1, missing: 0, latency_ms: null, availability: 0 })
    expect(failure.score).toBe(0)
    const missing = await analyze(echo.id)
    expect(missing.summary).toMatchObject({ ok: 0, failed: 0, missing: 1, latency_ms: null, availability: null })
    expect(missing.score).toBeNull()

    await configure(beijing(-60), beijing(0), { ...weights, latency: 0, availability: 0 })
    const reweighted = await analyze(tcp.id)
    expect(reweighted.off_peak).toEqual(success.summary)
    expect(reweighted.peak.ok).toBe(0)
    expect(reweighted.score).toBeNull()
  })
})

test('独立 Linux 探针不停机换钥，吊销后须重新发放密钥才能接入', async ({ request, production }) => {
  // Two credential changes each take up to one 15-second heartbeat interval.
  test.setTimeout(65_000)
  const { api, password, url } = production
  const headers = { Origin: url }
  expect((await request.post(`${api}/login`, { headers, data: { password } })).ok()).toBe(true)
  const created = await request.post(`${api}/nodes`, { headers, data: node })
  expect(created.status()).toBe(201)
  const { node: saved, token: first } = await created.json()
  const endpoint = `${api}/nodes/${saved.id}`
  const machine = async (): Promise<VPS> => {
    const response = await request.get(`${api}/nodes`)
    expect(response.ok()).toBe(true)
    const [current] = await response.json()
    expect(current.id).toBe(saved.id)
    return current
  }
  const waitOnline = async () => {
    await expect.poll(async () => (await machine()).online, { timeout: 22_000 }).toBe(true)
    const current = await machine()
    expect(current.revoked).toBe(false)
    expect(current.system.cores).toBeGreaterThan(0)
    return current.last_seen
  }
  const rotate = async () => {
    const response = await request.post(`${endpoint}/rotate`, { headers, data: {} })
    expect(response.ok()).toBe(true)
    const { token } = await response.json()
    expect(/^sp_[\w-]{43}$/.test(token)).toBe(true)
    expect(await machine()).toMatchObject({ online: false, revoked: false, last_seen: 0 })
    return token as string
  }

  expect(saved).toMatchObject({ online: false, revoked: false, last_seen: 0 })
  const replaceToken = await production.startAgent(first)
  const registered = await waitOnline()
  expect(registered).toBeGreaterThan(0)

  const second = await rotate()
  expect((await heartbeat(request, api, first)).status()).toBe(401)
  await replaceToken(second)
  const reconnected = await waitOnline()
  expect(reconnected).toBeGreaterThan(registered)

  expect((await request.post(`${endpoint}/revoke`, { headers, data: {} })).status()).toBe(204)
  expect((await heartbeat(request, api, second)).status()).toBe(401)
  expect(await machine()).toMatchObject({ online: false, revoked: true, last_seen: 0 })

  const third = await rotate()
  expect((await heartbeat(request, api, second)).status()).toBe(401)
  await replaceToken(third)
  expect(await waitOnline()).toBeGreaterThan(reconnected)
  expect((await request.delete(endpoint, { headers })).status()).toBe(204)
  expect((await heartbeat(request, api, third)).status()).toBe(401)
  expect(await (await request.get(`${api}/nodes`)).json()).toEqual([])
})

test('独立 Linux 探针完成心跳，本地授权为空时明确缺测', async ({ request, production }) => {
  const { api, password, url } = production
  const headers = { Origin: url }
  expect((await request.post(`${api}/login`, { headers, data: { password } })).ok()).toBe(true)
  const created = await request.post(`${api}/nodes`, { headers, data: node })
  expect(created.ok()).toBe(true)
  const { node: saved, token } = await created.json()
  // The reserved .test namespace is never an operational endpoint. The probe
  // must stop before resolving the name when its local allowlist is empty.
  const assigned = await request.post(`${api}/targets`, {
    headers, data: { ...target(saved.id), host: 'denied.example.test' },
  })
  expect(assigned.ok()).toBe(true)
  const { id } = await assigned.json()
  await production.startAgent(token)
  await expect.poll(async () => {
    const [machine] = await (await request.get(`${api}/nodes`)).json()
    return machine.online && machine.system.cores > 0 && machine.system.memory_mb > 0 &&
      machine.system.disk_gb > 0 && machine.system.cpu.length > 0 && machine.system.os.length > 0
  }).toBe(true)
  await expect.poll(async () => (await request.get(`${api}/latest`)).json(), {
    timeout: 32_000, intervals: [500, 1000, 1500],
  }).toEqual([expect.objectContaining({
    node_id: saved.id, target_id: id, status: 'missing', reason: 'not_allowed',
    latency_ms: null, loss_pct: null, mbps: null, bytes: 0,
  })])
  const report = await (await request.get(`${api}/analysis?target_id=${id}`)).json()
  expect(report.demo).toBe(false)
  expect(report.nodes[0].summary).toMatchObject({
    ok: 0, failed: 0, missing: 1, latency_ms: null, availability: null,
  })
  expect(report.nodes[0].score).toBeNull()
})
