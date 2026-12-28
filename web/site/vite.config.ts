import fs from 'node:fs';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { searchForWorkspaceRoot, type Plugin } from 'vite';
import { defineConfig } from 'vitest/config';

const WORKSPACE_ROOT = fileURLToPath(new URL('../..', import.meta.url));
const THEME_DIR = fileURLToPath(new URL('../../web/theme', import.meta.url));
const CHANGELOG_FILE = fileURLToPath(new URL('../../CHANGELOG.md', import.meta.url));
const IS_BAZEL = Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR);

// Bazel runfiles symlink app sources back to the checkout, so preserveSymlinks must stay true
// for web/site/src to see web/site/node_modules. However, that also stops Vite/Rolldown from
// following pnpm symlinks inside node_modules/.aspect_rules_js (breaking @aerial/ui -> clsx,
// @base-ui/react -> @base-ui/utils -> reselect). Re-resolve bare imports from the realpath'd
// node_modules importer while leaving React resolution to Vite dedupe.
function bazelNodeModulesResolvePlugin(): Plugin | null {
  if (!IS_BAZEL) {
    return null;
  }
  return {
    name: 'aerial-bazel-node-modules-resolve',
    enforce: 'pre',
    async resolveId(source, importer, options) {
      if (
        !importer ||
        !importer.includes('node_modules') ||
        source.startsWith('.') ||
        source.startsWith('/') ||
        source.startsWith('\0') ||
        source.startsWith('node:') ||
        source === 'react' ||
        source === 'react-dom' ||
        source.startsWith('react/') ||
        source.startsWith('react-dom/')
      ) {
        return null;
      }
      const cleanImporter = importer.split('?', 1)[0] ?? importer;
      let realImporter: string;
      try {
        realImporter = fs.realpathSync(cleanImporter);
      } catch {
        return null;
      }
      if (realImporter === cleanImporter) {
        return null;
      }
      return this.resolve(source, realImporter, { ...options, skipSelf: true });
    },
  };
}

export default defineConfig({
  base: './',
  plugins: [bazelNodeModulesResolvePlugin(), tailwindcss(), react()],
  resolve: {
    alias: [
      { find: '@aerial-theme', replacement: THEME_DIR },
      { find: /^@changelog(\?.*)?$/, replacement: `${CHANGELOG_FILE}$1` },
    ],
    dedupe: ['react', 'react-dom'],
    preserveSymlinks: IS_BAZEL,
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
      exclude: [
        'src/main.tsx',
        'src/**/*.test.{ts,tsx}',
        'src/**/*.stories.{ts,tsx}',
        'src/test/**',
        'src/**/*.d.ts',
      ],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
