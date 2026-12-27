import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { searchForWorkspaceRoot } from 'vite';
import { defineConfig } from 'vitest/config';

const THEME_DIR = fileURLToPath(new URL('../theme', import.meta.url));

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { '@aerial-theme': THEME_DIR },
    preserveSymlinks: Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR),
  },
  server: {
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), THEME_DIR] },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/index.ts', 'src/**/*.test.{ts,tsx}', 'src/**/*.stories.{ts,tsx}'],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
