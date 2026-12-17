// nexxo-fp: c9fd6b63
import { defineConfig } from '@playwright/test'

const baseURL = 'http://localhost:8082'
export default defineConfig({
  testDir: './tests/browser',
  workers: 1,
  reporter: 'list',
  use: {
    baseURL,
    browserName: 'chromium',
    channel: process.env.WALLET_BROWSER_CHANNEL,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
  globalSetup: './tests/browser/preview.ts',
})
