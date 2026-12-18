import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { searchForWorkspaceRoot } from 'vite';
import { defineConfig } from 'vitest/config';

const WORKSPACE_ROOT = fileURLToPath(new URL('../..', import.meta.url));
const THEME_DIR = fileURLToPath(new URL('../../web/theme', import.meta.url));
const CHANGELOG_FILE = fileURLToPath(new URL('../../CHANGELOG.md', import.meta.url));

export default defineConfig({
  base: './',
  plugins: [react()],
  resolve: {
    alias: [
      { find: '@aerial-theme', replacement: THEME_DIR },
      { find: /^@changelog(\?.*)?$/, replacement: `${CHANGELOG_FILE}$1` },
    ],
    preserveSymlinks: Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR),
  },
  server: {
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), THEME_DIR, WORKSPACE_ROOT] },
  },
  build: {
    target: 'es2023',
    outDir: 'dist',
    assetsDir: 'assets',
    emptyOutDir: true,
    sourcemap: false,
    modulePreload: { polyfill: false },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/main.tsx', 'src/**/*.test.{ts,tsx}', 'src/test/**', 'src/**/*.d.ts'],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
