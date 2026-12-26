import { defineConfig } from '@playwright/test';

// Needs a running API, worker, web server and "seed -demo" data.
export default defineConfig({
  testDir: './e2e',
  timeout: 30_000,
  use: {
    baseURL: process.env.E2E_BASE_URL ?? 'http://localhost:5173',
    channel: process.env.E2E_CHANNEL, // For example "msedge" or "chrome" to use an installed browser.
    screenshot: 'only-on-failure',
  },
});
