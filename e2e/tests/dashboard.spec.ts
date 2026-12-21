import type { Page } from '@playwright/test'
import type { VPS } from '../../web/src/types.js'
import { expect, test, openConsole, painted } from './fixtures.js'

async function heading(page: Page, name: string) {
  await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible()
}

async function navigate(page: Page, name: string, touch = false) {
  if (touch) {
    await page.getByRole('button', { name: '打开导航' }).tap()
    const menu = page.getByRole('dialog', { name: '移动导航' })
    await menu.getByRole('link', { name, exact: true }).tap()
    await expect(menu).toBeHidden()
  } else {
    await page.getByRole('link', { name, exact: true }).first().click()
  }
  await heading(page, name)
  await expect(page.getByText('加载中', { exact: true })).toHaveCount(0)
}

async function checkLayout(page: Page, width: number, name: string) {
  await expect(page.getByText(/演示模式.*模拟数据/).first()).toBeVisible()
  await page.evaluate(() => document.fonts.ready.then(() => undefined))
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth), name)
    .toBeLessThanOrEqual(width + 1)
}

const chart = (page: Page) => page.getByRole('img', { name: '网络延迟趋势' }).first()

test('概览接收实时刷新，三条模拟线路均可访问，详情展示硬件', async ({ page, demo }) => {
  const updates: number[] = []
  page.on('websocket', socket => {
    if (!socket.url().endsWith('/api/v1/ws')) return
    socket.on('framereceived', ({ payload }) => {
      const data = JSON.parse(String(payload))
      if (data.type === 'refresh') updates.push(data.at)
    })
  })
  await openConsole(page, demo)
  await heading(page, '全局概览')
  await expect(page.getByText(/演示模式.*模拟数据/).first()).toBeVisible()
  await painted(chart(page))

  const nodes: VPS[] = await (await page.request.get(`${demo.api}/nodes`)).json()
  expect(nodes.map(n => n.line).sort()).toEqual(['精品优化线路', '普通优化线路', '国际普通线路'].sort())
  for (const node of nodes) {
    await expect(page.getByText(node.name, { exact: true }).first()).toBeVisible()
  }

  await navigate(page, 'VPS 列表')
  await page.getByText(nodes[0].name, { exact: true }).first().click()
  await heading(page, nodes[0].name)
  await expect(page).toHaveURL(`${demo.url}/#/nodes/${nodes[0].id}`)
  await expect(page.getByText('模拟节点，无探针密钥', { exact: true })).toBeVisible()
  await expect(page.getByText(nodes[0].system.cpu, { exact: false }).first()).toBeVisible()
  await expect(page.getByText(nodes[0].system.os, { exact: false }).first()).toBeVisible()
  await page.getByRole('button', { name: '查看路径' }).first().click()
  const hops = page.getByRole('dialog', { name: '网络路径' })
  await expect(hops).toContainText('IPv4')
  await expect(hops.getByRole('row')).toHaveCount(8)
  await expect(hops).toContainText('未返回公网地址')
  await hops.getByRole('button', { name: '关闭' }).click()
  await expect.poll(() => updates.some(ts => Number.isInteger(ts) && ts > 0), { timeout: 25_000 }).toBe(true)
})

for (const [device, width, height, touch] of [
  ['桌面', 1440, 960, false],
  ['窄屏手机', 320, 568, true],
  ['手机', 375, 812, true],
  ['平板', 820, 1180, true],
] as const) {
  test.describe(device, () => {
    test.use({ isMobile: touch, hasTouch: touch, viewport: { width, height } })
    test('八个页面可导航且主体无横向溢出', async ({ page, demo }) => {
      const follow = (name: string) => {
        const link = page.getByRole('link', { name, exact: true }).first()
        return touch ? link.tap() : link.click()
      }
      await openConsole(page, demo)
      await heading(page, '全局概览')
      await painted(chart(page))
      for (const name of ['全局概览', 'VPS 列表', '实时网络监测', '多节点对比', '历史趋势', '事件与告警', '系统设置']) {
        if (name !== '全局概览') await navigate(page, name, touch)
        await checkLayout(page, width, name)
        if (name === 'VPS 列表') {
          await follow('详情')
          await expect(page).toHaveURL(/#\/nodes\/\d+$/)
          await expect(page.getByText('模拟节点，无探针密钥', { exact: true })).toBeVisible()
          await checkLayout(page, width, '节点详情')
          await follow('返回列表')
          await heading(page, name)
        }
      }
    })
  })
}

test('快照失败可重试，暗色主题跨刷新保留', async ({ page, demo }) => {
  let unavailable = true
  await page.route('**/api/v1/nodes', route => unavailable
    ? route.fulfill({ status: 503, json: { error: '验收测试：控制端暂不可用' } })
    : route.fallback())
  await openConsole(page, demo)
  await expect(page.getByRole('alert')).toContainText('控制端暂不可用')
  await expect(chart(page)).toHaveCount(0)
  unavailable = false
  await page.getByRole('button', { name: '重试' }).click()
  await painted(chart(page))
  await expect(page.getByRole('alert')).toHaveCount(0)

  const root = page.locator('html')
  await expect(root).toHaveAttribute('data-theme', 'light')
  await page.getByRole('button', { name: '切换暗色主题' }).click()
  await expect(root).toHaveAttribute('data-theme', 'dark')
  await page.reload()
  await heading(page, '全局概览')
  await expect(root).toHaveAttribute('data-theme', 'dark')
  await painted(chart(page))
  await page.getByRole('button', { name: '切换亮色主题' }).click()
  await expect(root).toHaveAttribute('data-theme', 'light')
})
