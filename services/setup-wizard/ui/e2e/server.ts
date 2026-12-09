// Playwright webServer: runs the real setup-wizard Go binary serving the Vite dist bundle
// with SETUP_TOKEN enabled so guard.go 401 and CSRF checks run against the real server.
// Run `npm run build` first for local dev.

import { type ChildProcess, execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { E2E_PORT, E2E_SETUP_TOKEN } from './constants.ts';

const UI_DIR = resolve(import.meta.dirname, '..');
const SERVICE_DIR = resolve(UI_DIR, '..');
const DIST = join(UI_DIR, 'dist');

if (!existsSync(join(DIST, 'index.html'))) {
  console.error('[e2e] services/setup-wizard/ui/dist is missing: run `npm run build` first.');
  process.exit(1);
}

const work = mkdtempSync(join(tmpdir(), 'setup-wizard-e2e-'));

function resolveServerBin(raw: string): string {
  const candidates = [raw, resolve(UI_DIR, '..', '..', '..', raw)];
  for (const envKey of ['TEST_SRCDIR', 'RUNFILES_DIR'] as const) {
    const base = process.env[envKey];
    if (base) {
      candidates.push(resolve(base, raw), resolve(base, '_main', raw));
    }
  }
  for (const candidate of candidates) {
    if (existsSync(candidate)) {
      return resolve(candidate);
    }
  }
  return resolve(raw);
}

let bin = process.env['SETUP_WIZARD_E2E_BIN'] ?? '';
if (bin === '') {
  bin = join(work, 'setup-wizard');
  execFileSync('go', ['build', '-o', bin, './cmd/setup-wizard'], {
    cwd: SERVICE_DIR,
    stdio: 'inherit',
  });
} else {
  bin = resolveServerBin(bin);
}

const DEAD = 'http://127.0.0.1:9';

const child: ChildProcess = spawn(resolve(bin), [], {
  cwd: work,
  stdio: 'inherit',
  env: {
    PATH: process.env['PATH'] ?? '',
    PORT: String(E2E_PORT),
    STATIC_DIR: DIST,
    SETUP_TOKEN: E2E_SETUP_TOKEN,
    HTTP_PROXY: DEAD,
    HTTPS_PROXY: DEAD,
    NO_PROXY: '127.0.0.1,localhost',
  },
});

function shutdown(code: number): void {
  child.kill('SIGTERM');
  rmSync(work, { recursive: true, force: true });
  process.exit(code);
}

child.on('exit', (code) => {
  rmSync(work, { recursive: true, force: true });
  process.exit(code ?? 1);
});
process.on('SIGINT', () => shutdown(0));
process.on('SIGTERM', () => shutdown(0));
