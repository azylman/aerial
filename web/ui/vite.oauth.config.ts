import { existsSync, realpathSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';

const IN_BAZEL = Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR);
const THEME_DIR = IN_BAZEL
  ? resolve(process.cwd(), '../theme')
  : fileURLToPath(new URL('../theme', import.meta.url));
const OAUTH_ROOT = IN_BAZEL
  ? resolve(process.cwd(), 'oauth')
  : fileURLToPath(new URL('./oauth', import.meta.url));
const OAUTH_OUT_DIR = IN_BAZEL
  ? resolve(process.cwd(), 'oauth-dist')
  : fileURLToPath(new URL('./oauth-dist', import.meta.url));

// Under aspect_rules_js, preserveSymlinks must stay true so app source symlinks
// stay inside the Bazel sandbox. That blocks Vite/Rolldown from following pnpm
// store symlinks for transitive deps (@base-ui/react -> @base-ui/utils).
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

export default defineConfig({
  root: OAUTH_ROOT,
  plugins: [
    ...(IN_BAZEL ? [bazelNodeModulesRealpathPlugin()] : []),
    tailwindcss(),
    react(),
  ],
  resolve: {
    alias: { '@aerial-theme': THEME_DIR },
    preserveSymlinks: IN_BAZEL,
  },
  build: {
    target: 'es2023',
    outDir: OAUTH_OUT_DIR,
    emptyOutDir: true,
    sourcemap: false,
    cssCodeSplit: false,
    assetsInlineLimit: 100000000,
    modulePreload: { polyfill: false },
    rolldownOptions: {
      output: {
        entryFileNames: 'oauth.js',
        chunkFileNames: 'oauth-[name].js',
        assetFileNames: (assetInfo) => {
          const name = assetInfo.names?.[0] ?? '';
          if (name.endsWith('.css')) return 'oauth.css';
          return 'assets/[name][extname]';
        },
        codeSplitting: false,
      },
    },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/main.tsx', 'src/**/*.test.{ts,tsx}'],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
