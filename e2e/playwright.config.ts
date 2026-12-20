import { existsSync } from 'node:fs'
import { chromium, defineConfig } from '@playwright/test'

// Error snapshots can capture one-time credentials in an open dialog.
process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'

const systemChromium = '/usr/bin/chromium'
const installed = existsSync(chromium.executablePath())
const executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH ||
  (!installed && existsSync(systemChromium) ? systemChromium : undefined)

export default defineConfig({
  testDir: './tests',
  forbidOnly: !!process.env.CI,
  workers: 1,
  preserveOutput: 'never',
  timeout: 45_000,
  expect: { timeout: 8_000 },
  reporter: 'list',
  use: {
    browserName: 'chromium',
    launchOptions: { executablePath },
    locale: 'zh-CN',
    // Deliberately differ from Beijing to catch accidental local-time formatting.
    timezoneId: 'UTC',
    viewport: { width: 1440, height: 960 },
    colorScheme: 'light',
    reducedMotion: 'reduce',
    serviceWorkers: 'block',
    // Never persist a trace, screenshot or video of a one-time probe token.
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
})
