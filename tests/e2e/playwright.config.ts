import fs from 'node:fs'
import { defineConfig } from '@playwright/test'

function resolveChannel(): 'chrome' | undefined {
  if (process.env.PW_CHANNEL === 'chrome') return 'chrome'
  if (process.env.PW_CHANNEL === 'none' || process.env.CI) return undefined
  if (fs.existsSync('/Applications/Google Chrome.app')) return 'chrome'
  return undefined
}

const channel = resolveChannel()

export default defineConfig({
  testDir: './specs',
  workers: 1,
  fullyParallel: false,
  timeout: 60_000,
  expect: {
    timeout: 15_000,
  },
  retries: process.env.CI ? 1 : 0,
  reporter: [['list'], ['html', { open: 'never' }]],
  globalSetup: './fixtures/globalSetup.ts',
  use: {
    ...(channel ? { channel } : {}),
    headless: true,
    viewport: { width: 1280, height: 800 },
    actionTimeout: 15_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
})
