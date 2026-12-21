import { readFile } from 'node:fs/promises'
import type { Page } from '@playwright/test'
import type { Analysis, Criterion, Measure, Target } from '../../web/src/types.js'
import { expect, test, openConsole, painted } from './fixtures.js'

async function analysisAfter(
  page: Page, change: () => Promise<unknown>, match: (params: URLSearchParams) => boolean,
): Promise<Analysis> {
  const received = page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.pathname === '/api/v1/analysis' && match(url.searchParams)
  })
  await change()
  const response = await received
  expect(response.ok()).toBe(true)
  return response.json()
}

async function exportReport(page: Page, kind: 'json' | 'html' | 'csv', report: Analysis) {
  await page.getByRole('button', { name: '导出', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '导出评测数据' })
  await expect(dialog).toContainText('模拟数据')
  const incoming = page.waitForEvent('download')
  const exported = page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.pathname === '/api/v1/export' && url.searchParams.get('format') === kind
  })
  await dialog.getByRole('button', { name: new RegExp(kind, 'i') }).click()
  const [download, response] = await Promise.all([incoming, exported])
  try {
    const media = { json: 'application/json', csv: 'text/csv', html: 'text/html' }
    expect(response.status()).toBe(200)
    expect(response.headers()['content-type']).toBe(media[kind] + '; charset=utf-8')
    expect(response.headers()['content-disposition']).toBe(
      `attachment; filename="singprobe-demo-${report.from}-${report.to}.${kind}"`)
    const day = new Date((report.to + 8 * 3600) * 1000).toISOString().slice(0, 10)
    expect(download.suggestedFilename()).toBe(`SingProbe-demo-${day}.${kind}`)
    const body = await readFile(await download.path())
    // Chromium can strip the UTF-8 BOM from the DevTools response body.
    // The actual CSV download must retain it.
    const raw = await response.body()
    const expected = kind === 'csv' && raw.toString('utf8', 0, 3) !== '\ufeff'
      ? Buffer.concat([Buffer.from('\ufeff'), raw]) : raw
    expect(body.equals(expected), `${kind} 下载文件与接口响应逐字节一致`).toBe(true)
    return body.toString('utf8')
  } finally {
    await download.delete()
  }
}

test('切换图例、抖动指标与 IPv6 服务时重新取得独立序列', async ({ page, demo }) => {
  await openConsole(page, demo)
  await painted(page.getByRole('img', { name: '网络延迟趋势' }))
  const nodes = await (await page.request.get(`${demo.api}/nodes`)).json()
  const first = page.getByRole('button', { name: nodes[0].name, exact: true })
  await first.click()
  await expect(first).toHaveAttribute('aria-pressed', 'false')
  await first.click()
  await expect(first).toHaveAttribute('aria-pressed', 'true')
  const metrics = page.getByRole('group', { name: '图表指标' })
  await metrics.getByRole('button', { name: '抖动', exact: true }).click()
  await painted(page.getByRole('img', { name: '网络抖动趋势' }))

  const targets: Target[] = await (await page.request.get(`${demo.api}/targets`)).json()
  const ipv6 = targets.find(t => t.kind === 'tcp' && t.family === 6)!
  const report = await analysisAfter(page,
    () => page.getByLabel('监测目标').selectOption(String(ipv6.id)),
    p => p.get('target_id') === String(ipv6.id))
  expect(report.target.family).toBe(6)
  expect(report.target.kind).toBe('tcp')
  expect(report.nodes).toHaveLength(3)
  for (const n of report.nodes) {
    expect(n.summary.latency_ms).toBeGreaterThan(0)
    expect(n.summary.loss_pct).toBeNull()
  }
  await expect(metrics.getByRole('button', { name: '丢包率' })).toHaveCount(0)
})

test('历史预设、北京时间自定义窗口、热力图和三种真实下载', async ({ page, demo }) => {
  await openConsole(page, demo, '/history')
  const time = page.getByLabel('时间范围', { exact: true })
  const heat = page.getByRole('img', { name: /延迟热力图/ }).first()
  await painted(heat)
  for (const [value, days] of [['30d', 30], ['7d', 7], ['24h', 1]] as const) {
    if (await time.inputValue() === value) continue
    const report = await analysisAfter(page, () => time.selectOption(value),
      p => Number(p.get('to')) - Number(p.get('from')) === days * 86400)
    expect(report.to - report.from).toBe(days * 86400)
    expect(report.demo).toBe(true)
    expect(report.nodes[0].summary.ok).toBeGreaterThan(0)
    await painted(heat)
  }

  const yesterday = new Date(Date.now() - 16 * 3600_000).toISOString().slice(0, 10)
  const start = yesterday + 'T18:30'
  const end = yesterday + 'T23:30'
  const from = Date.parse(start + ':00+08:00') / 1000
  const to = Date.parse(end + ':00+08:00') / 1000
  await time.selectOption('custom')
  const dialog = page.getByRole('dialog', { name: '自定义时间范围' })
  await dialog.getByLabel('开始时间').fill(start)
  await dialog.getByLabel('结束时间').fill(start)
  const apply = dialog.getByRole('button', { name: '应用范围' })
  await apply.click()
  await expect(dialog.getByRole('alert')).toContainText('结束时间应晚于开始时间')
  await dialog.getByLabel('结束时间').fill(end)
  const report = await analysisAfter(page, () => apply.click(),
    p => Number(p.get('from')) === from && Number(p.get('to')) === to)
  await painted(heat)
  for (const row of report.nodes) {
    expect(row.peak.ok).toBeGreaterThan(0)
    expect(row.off_peak.ok).toBeGreaterThan(0)
    expect(row.summary.ok).toBe(row.peak.ok + row.off_peak.ok)
  }

  // Heartbeats can refresh node status and system metrics between requests.
  const snapshot = ({ nodes, ...query }: Analysis) => ({
    ...query, nodes: nodes.map(({ node, ...data }) => ({ id: node.id, name: node.name, ...data })),
  })
  const json: Analysis = JSON.parse(await exportReport(page, 'json', report))
  expect(snapshot(json)).toEqual(snapshot(report))
  const csv = await exportReport(page, 'csv', report)
  expect(csv.startsWith('\ufeffsource,')).toBe(true)
  const rows = csv.trimEnd().split('\r\n').slice(1)
  expect(rows).toHaveLength(report.nodes.reduce((n, row) => n + 3 + row.series.length, 0))
  expect(rows.every(row => row.startsWith('模拟数据,'))).toBe(true)
  for (const period of ['summary', 'peak', 'off_peak']) {
    expect(rows.filter(row => row.includes(`,${period},${from},${to},`))).toHaveLength(report.nodes.length)
  }
  const html = await exportReport(page, 'html', report)
  expect(html).toContain('模拟数据')
  expect(html).toContain('网络质量评测报告')
  expect(html).toContain(`${start.replace('T', ' ')}:00 至 ${end.replace('T', ' ')}:00`)
  expect(html).not.toMatch(/<script\b|<iframe\b/i)
  const comparison = await page.evaluate(source => {
    const doc = new DOMParser().parseFromString(source, 'text/html')
    return Array.from(doc.querySelectorAll('table')[0].tBodies[0].rows, row =>
      [row.cells[0].textContent, row.cells[1].textContent, row.cells[row.cells.length - 1].textContent])
  }, html)
  expect(comparison).toEqual(report.nodes.map(({ node, score, summary }) => [
    node.name, score?.toFixed(2) ?? '—', `${summary.ok} / ${summary.failed} / ${summary.missing}`,
  ]))
})

async function verifyScores(page: Page, report: Analysis) {
  const decreasing = (value: Measure, limit: number) =>
    value === null ? null : Math.max(0, 100 - 100 * value / limit)
  for (const row of report.nodes) {
    const { node, summary, components } = row
    const monthly = node.price / node.billing_months
    const attempts = summary.ok + summary.failed
    const expected: Record<Criterion, Measure> = {
      latency: decreasing(summary.latency_ms, 300),
      jitter: decreasing(summary.jitter_ms, 50),
      loss: decreasing(summary.loss_pct, 10),
      availability: attempts ? 100 * summary.ok / attempts : null,
      throughput: summary.avg_mbps === null ? null : Math.min(100, summary.avg_mbps),
      cost: decreasing(monthly, 200),
    }
    expect(row.monthly_cost).toBeCloseTo(monthly)
    let weighted = 0, total = 0
    for (const key of Object.keys(expected) as Criterion[]) {
      const component = expected[key]
      if (component === null) {
        expect(components[key]).toBeNull()
        continue
      }
      expect(components[key]).toBeCloseTo(component, 5)
      const weight = report.settings.weights[key]
      weighted += component * weight
      total += weight
    }
    if (attempts && total) expect(row.score).toBeCloseTo(weighted / total, 5)
    else expect(row.score).toBeNull()
  }
  const table = page.getByRole('table', { name: '网络表现与性价比' })
  const cells = table.getByRole('row').filter({ hasText: '综合性价比' }).getByRole('cell')
  await expect(cells).toHaveText(report.nodes.map(row => row.score?.toFixed(2) ?? '—'))
}

test('对比可排除某个节点，月均成本与有效权重评分可复算', async ({ page, demo }) => {
  await openConsole(page, demo, '/compare')
  const boxes = page.getByRole('checkbox')
  await expect(boxes).toHaveCount(3)
  const report = await analysisAfter(page, () => boxes.first().uncheck(),
    p => p.get('node_ids')?.split(',').length === 2)
  expect(report.nodes).toHaveLength(2)
  expect(report.bandwidth_target?.kind).toBe('throughput')
  for (const { summary } of report.nodes) {
    expect(summary.peak_mbps).toBeGreaterThanOrEqual(summary.avg_mbps!)
    expect(summary.p99).toBeGreaterThanOrEqual(summary.p95!)
    expect(summary.p95).toBeGreaterThanOrEqual(summary.p50!)
  }
  await verifyScores(page, report)
  const without = await analysisAfter(page, () => page.getByLabel('下载目标').selectOption('0'),
    p => !p.has('bandwidth_target_id') && p.get('node_ids')?.split(',').length === 2)
  expect(without.nodes.every(row => row.components.throughput === null)).toBe(true)
  await verifyScores(page, without)
})
