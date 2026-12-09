import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { defineConfig } from '@playwright/test';
import { BASE_URL } from './e2e/constants.ts';

const undeclaredOutputsDir = process.env['TEST_UNDECLARED_OUTPUTS_DIR'];
const outputDir = undeclaredOutputsDir
  ? join(undeclaredOutputsDir, 'test-results')
  : './e2e/artifacts/test-results';

const chromePath = process.env['PLAYWRIGHT_CHROME_PATH'];
const launchOptions =
  chromePath && existsSync(chromePath)
    ? { executablePath: chromePath, args: ['--no-sandbox', '--disable-dev-shm-usage'] }
    : undefined;

// Browser e2e suite: the React setup-wizard UI served by the real setup-wizard Go binary
// (e2e/server.ts). Run `npm run build` first for local dev, or `bazel test //services/setup-wizard/ui:e2e_test`.
export default defineConfig({
  testDir: './e2e',
  testMatch: '*.spec.ts',
  outputDir,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: process.env['CI'] !== undefined,
  reporter: [['list']],
  use: {
    baseURL: BASE_URL,
    browserName: 'chromium',
    ...(launchOptions ? { launchOptions } : {}),
  },
  webServer: {
    command: 'node e2e/server.ts',
    url: `${BASE_URL}/healthz`,
    reuseExistingServer: false,
    timeout: 120_000,
    stdout: 'pipe',
    stderr: 'pipe',
  },
});
