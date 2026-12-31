import { defineConfig, devices } from '@playwright/test'

// Started by scripts/frontend_e2e.py, which provides a disposable database and server.
export default defineConfig({
  testDir: 'e2e',
  workers: 1,
  fullyParallel: false,
  timeout: 90_000,
  expect: { timeout: 10_000 },
  reporter: 'list',
  use: { ...devices['Desktop Chrome'], baseURL: process.env.E2E_BASE_URL, ignoreHTTPSErrors: process.env.E2E_SELF_SIGNED === '1', trace: 'off', screenshot: 'off' },
})
