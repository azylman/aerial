import { existsSync, realpathSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import babel from '@rolldown/plugin-babel';
import tailwindcss from '@tailwindcss/vite';
import react, { reactCompilerPreset } from '@vitejs/plugin-react';
import { searchForWorkspaceRoot, type Plugin } from 'vite';
import { defineConfig } from 'vitest/config';

const THEME_DIR = fileURLToPath(new URL('../../../web/theme', import.meta.url));
const UI_DIR = fileURLToPath(new URL('../../../web/ui', import.meta.url));
const IN_BAZEL = Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR);

// Under aspect_rules_js, preserveSymlinks must stay true so index.html and app
// source symlinks stay inside the Bazel sandbox. That blocks Vite/Rolldown from
// following pnpm store symlinks for workspace packages (@aerial/ui) and their
// transitive deps (@base-ui/react -> @base-ui/utils).
function resolveAerialUiEntry(): string | null {
  const candidates = [
    resolve(process.cwd(), 'node_modules/@aerial/ui'),
    fileURLToPath(new URL('./node_modules/@aerial/ui', import.meta.url)),
  ];
  for (const candidate of candidates) {
    if (existsSync(candidate)) {
      return join(realpathSync(candidate), 'src/index.ts');
    }
  }
  return null;
}

function bazelNodeModulesRealpathPlugin(): Plugin {
  return {
    name: 'aerial-bazel-node-modules-realpath',
    enforce: 'pre',
    async resolveId(source, importer, options) {
      if (
        !importer ||
        source.startsWith('\0') ||
        source.startsWith('.') ||
        source.startsWith('/') ||
        !importer.includes('/node_modules/')
      ) {
        return null;
      }
      const cleanImporter = importer.split('?')[0] ?? importer;
      if (!existsSync(cleanImporter)) {
        return null;
      }
      const realImporter = realpathSync(cleanImporter);
      if (realImporter === cleanImporter) {
        return null;
      }
      return this.resolve(source, realImporter, { ...options, skipSelf: true });
    },
  };
}

const AERIAL_UI_ENTRY = IN_BAZEL ? resolveAerialUiEntry() : null;

export default defineConfig({
  base: '/preview/',
  plugins: [
    ...(IN_BAZEL ? [bazelNodeModulesRealpathPlugin()] : []),
    tailwindcss(),
    react(),
    babel({ presets: [reactCompilerPreset()] }),
  ],
  resolve: {
    alias: [
      { find: '@aerial-theme', replacement: THEME_DIR },
      ...(AERIAL_UI_ENTRY ? [{ find: /^@aerial\/ui$/, replacement: AERIAL_UI_ENTRY }] : []),
    ],
    dedupe: ['react', 'react-dom'],
    preserveSymlinks: IN_BAZEL,
  },
  server: {
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), THEME_DIR, UI_DIR] },
  },
  build: {
    target: 'es2023',
    outDir: 'dist',
    assetsDir: '_assets',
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
      exclude: ['src/main.tsx', 'src/**/*.test.{ts,tsx}', 'src/**/*.stories.{ts,tsx}', 'src/storybook/**', 'src/test/**'],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
