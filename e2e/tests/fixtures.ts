import { test as base, expect, type Page, type Locator } from '@playwright/test'
import { spawn, type ChildProcess } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, rename, rm, writeFile } from 'node:fs/promises'
import { createServer } from 'node:net'
import { join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

type Server = {
  url: string
  api: string
  password: string
  startAgent(token: string): Promise<(nextToken: string) => Promise<void>>
}
const project = resolve(import.meta.dirname, '..', '..')
const bin = resolve(project, 'bin', 'singprobe')

async function choosePort() {
  const socket = createServer()
  socket.listen(0, '127.0.0.1')
  await once(socket, 'listening')
  const { port } = socket.address() as { port: number }
  socket.close()
  await once(socket, 'close')
  return port
}

function stopOnTeardown(child: ChildProcess) {
  const done = new Promise<void>(resolve => child.once('close', () => resolve()))
  return async () => {
    child.kill('SIGTERM')
    const guard = setTimeout(() => child.kill('SIGKILL'), 8_000)
    await done
    clearTimeout(guard)
  }
}

// Bind only to the loopback interface. Never reuse a development server, its
// credentials or its data, even when the developer already has one running.
async function runServer(demo: boolean, use: (server: Server) => Promise<void>) {
  const address = `127.0.0.1:${await choosePort()}`
  const url = `http://${address}`
  const output = join(project, 'e2e', 'test-results')
  await mkdir(output, { recursive: true })
  const dir = await mkdtemp(join(output, 'isolated-'))
  const args = ['-addr', address, '-db', join(dir, 'test.db')]
  if (demo) args.push('-demo')

  const password = randomBytes(24).toString('base64url')
  // SQLite can spill the initial demo transaction to temporary files.
  // Keep them inside the same private directory as the test database.
  const env = {
    ...Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SP_'))),
    TMPDIR: dir, TMP: dir, TEMP: dir,
  }
  const controlEnv = demo ? env : { ...env, SP_ADMIN_PASSWORD: password }
  const child = spawn(bin, args, { cwd: dir, env: controlEnv, stdio: ['ignore', 'ignore', 'pipe'] })
  let log = ''
  child.stderr.on('data', chunk => { log = (log + chunk).slice(-4096) })
  const stopServer = stopOnTeardown(child)
  let stopAgent: (() => Promise<void>) | undefined
  async function startAgent(token: string) {
    if (demo || stopAgent) throw new Error('Agent test requires an unused production fixture')
    const tokenPath = join(dir, 'agent.token')
    await writeFile(tokenPath, token, { mode: 0o600, flag: 'wx' })
    const probe = spawn(resolve(project, 'bin', 'singprobe-agent'), [], {
      cwd: dir,
      env: { ...env, SP_AGENT_SERVER: url, SP_AGENT_TOKEN_FILE: tokenPath, SP_AGENT_ALLOW: '' },
      stdio: 'ignore',
    })
    stopAgent = stopOnTeardown(probe)
    await once(probe, 'spawn')
    return async function replaceToken(nextToken: string) {
      // Keep the same process running and never expose a partial credential.
      const staged = join(dir, 'agent.token.next')
      await writeFile(staged, nextToken, { mode: 0o600, flag: 'wx' })
      await rename(staged, tokenPath)
    }
  }
  let error: Error | undefined
  child.on('error', cause => { error = cause })
  try {
    const deadline = Date.now() + 90_000
    for (;;) {
      if (error) throw error
      if (child.exitCode !== null || child.signalCode || Date.now() >= deadline)
        throw new Error(`SingProbe startup failed: ${log}`)
      const response = await fetch(`${url}/healthz`, { signal: AbortSignal.timeout(1500) }).catch(() => null)
      if (response?.ok && (await response.json()).status === 'ok') break
      await delay(150)
    }
    await use({ url, api: `${url}/api/v1`, password, startAgent })
  } finally {
    await stopAgent?.()
    await stopServer()
    await rm(dir, { recursive: true, force: true })
  }
}

// The demo database is shared across read-only UI checks. Production tests
// receive a clean controller and secret for every test case.
export const test = base.extend<{ production: Server }, { demo: Server }>({
  demo: [async ({}, use) => runServer(true, use), { scope: 'worker', timeout: 100_000 }],
  production: [async ({}, use) => runServer(false, use), { timeout: 100_000 }],
  page: async ({ page }, use) => {
    const faults: string[] = []
    page.on('pageerror', err => faults.push(err.message))
    await page.route('**/*', async route => {
      const { protocol, hostname } = new URL(route.request().url())
      if (hostname === '127.0.0.1' || ['blob:', 'data:'].includes(protocol)) return route.continue()
      faults.push(`Unexpected external request to ${hostname}`)
      await route.abort()
    })
    await use(page)
    expect(faults).toEqual([])
  },
})

export { expect }

export async function openConsole(page: Page, server: Server, route = '/') {
  const response = await page.goto(`${server.url}/#${route}`)
  expect(response?.headers()['content-type'], '请先构建含前端的 bin/singprobe').toContain('text/html')
}

// A mounted ECharts div or a canvas with only gray axes is not proof that
// samples rendered. Count opaque, chromatic pixels inside the chart itself.
export async function painted(chart: Locator) {
  await expect(chart).toBeVisible()
  await expect.poll(async () => chart.evaluate(el => {
    const canvases = el.querySelectorAll('canvas')
    let colored = 0
    for (const canvas of canvases) {
      const { width, height } = canvas
      if (width < 200 || height < 100) continue
      const ctx = canvas.getContext('2d')
      if (!ctx) continue
      const pixels = ctx.getImageData(0, 0, width, height).data
      for (let k = 0; k < pixels.length; k += 4) {
        if (pixels[k + 3] < 128) continue
        const [r, g, b] = [pixels[k], pixels[k + 1], pixels[k + 2]]
        if (Math.max(r, g, b) - Math.min(r, g, b) > 75) colored++
      }
    }
    return colored
  })).toBeGreaterThan(250)
}
