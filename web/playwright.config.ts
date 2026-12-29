// nexxo-fp: c9fd6b63
import { defineConfig } from '@playwright/test'

const baseURL = 'http://localhost:8082'
export default defineConfig({
  testDir: './tests/browser',
  workers: 1,
  reporter: 'list',
  // A CI machine has two processors and no graphics card. It may take longer, but must reach the same result.
  timeout: process.env.CI ? 90_000 : 30_000,
  expect: { timeout: process.env.CI ? 15_000 : 5_000 },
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
