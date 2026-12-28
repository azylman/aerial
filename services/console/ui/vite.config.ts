import { existsSync, readFileSync, realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { type Plugin, searchForWorkspaceRoot } from 'vite';
import { defineConfig } from 'vitest/config';

// The shared dual-theme source (tokens CSS + the framework-free theme script) lives at the repo
// root in web/theme so Docs and Gatus can use the same files. The Docker ui stage copies
// it to the same relative location.
const THEME_DIR = fileURLToPath(new URL('../../../web/theme', import.meta.url));
const UI_DIR = fileURLToPath(new URL('../../../web/ui', import.meta.url));
const IN_BAZEL = Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR);

const SHARED_REACT_PKGS = new Set(['react', 'react-dom', 'scheduler']);
const splitPackage = (id: string): readonly [string, string] => {
  const parts = id.split('/');
  if (id.startsWith('@')) {
    const pkg = parts.slice(0, 2).join('/');
    const sub = parts.length > 2 ? `./${parts.slice(2).join('/')}` : '.';
    return [pkg, sub];
  }
  const pkg = parts[0] ?? id;
  const sub = parts.length > 1 ? `./${parts.slice(1).join('/')}` : '.';
  return [pkg, sub];
};
const isSharedReact = (id: string): boolean => SHARED_REACT_PKGS.has(splitPackage(id)[0]);

function pickExportEntry(entry: unknown): string | null {
  if (typeof entry === 'string') return entry;
  if (entry !== null && typeof entry === 'object') {
    const rec = entry as Record<string, unknown>;
    for (const key of ['browser', 'import', 'module', 'default', 'require']) {
      const picked = pickExportEntry(rec[key]);
      if (picked) return picked;
    }
  }
  return null;
}

function resolveFromPackageJson(pkgDir: string, subpath: string): string | null {
  const pkgJsonPath = path.join(pkgDir, 'package.json');
  if (!existsSync(pkgJsonPath)) return null;
  let pkg: Record<string, unknown>;
  try {
    pkg = JSON.parse(readFileSync(pkgJsonPath, 'utf8')) as Record<string, unknown>;
  } catch {
    return null;
  }
  const exportsField = pkg.exports;
  if (exportsField !== undefined) {
    if (typeof exportsField === 'string' && subpath === '.') {
      return path.resolve(pkgDir, exportsField);
    }
    if (exportsField !== null && typeof exportsField === 'object') {
      const exp = exportsField as Record<string, unknown>;
      const target = subpath in exp ? exp[subpath] : subpath === '.' ? exp : undefined;
      const entry = pickExportEntry(target);
      if (entry) return path.resolve(pkgDir, entry);
    }
  }
  if (subpath === '.') {
    for (const field of ['module', 'main']) {
      if (typeof pkg[field] === 'string') return path.resolve(pkgDir, pkg[field]);
    }
  }
  return null;
}

function resolveFromRealImporter(source: string, realImporter: string): string | null {
  const [pkgName, subpath] = splitPackage(source);
  let dir = path.dirname(realImporter);
  for (;;) {
    const candidateDir = path.join(dir, 'node_modules', pkgName);
    if (existsSync(candidateDir)) {
      const resolved = resolveFromPackageJson(candidateDir, subpath);
      if (resolved && existsSync(resolved)) {
        try {
          return realpathSync(resolved);
        } catch {
          return resolved;
        }
      }
      try {
        return realpathSync(createRequire(realImporter).resolve(source));
      } catch {
        // Keep walking up.
      }
    }
    const parent = path.dirname(dir);
    if (parent === dir) break;
    dir = parent;
  }
  return null;
}

// Under Bazel, preserveSymlinks keeps vite.config.ts and index.html inside the sandbox, but
// prevents Vite from following @aerial/ui into node_modules/.aspect_rules_js where its own
// dependencies (clsx, tailwind-merge, @base-ui/react) live. Follow the realpath only for bare
// imports originating inside symlinked node_modules packages.
function bazelWorkspaceDepsPlugin(): Plugin {
  return {
    name: 'bazel-workspace-deps',
    enforce: 'pre',
    async resolveId(source, importer, options) {
      if (
        !importer ||
        source.startsWith('.') ||
        source.startsWith('/') ||
        source.startsWith('\0') ||
        source.startsWith('node:') ||
        source.startsWith('@aerial-theme/') ||
        isSharedReact(source)
      ) {
        return null;
      }
      if (!importer.includes('/node_modules/')) {
        return null;
      }
      const fallback = await this.resolve(source, importer, { ...options, skipSelf: true });
      if (fallback) return fallback;
      const cleanImporter = importer.split('?')[0] ?? importer;
      let realImporter: string;
      try {
        realImporter = realpathSync(cleanImporter);
      } catch {
        return null;
      }
      return resolveFromRealImporter(source, realImporter);
    },
  };
}

// The React console is the console UI, served at /console/. Vite content-hashes everything
// under assets/, which the Go AssetRegistry serves immutable.
export default defineConfig({
  base: '/console/',
  plugins: [...(IN_BAZEL ? [bazelWorkspaceDepsPlugin()] : []), tailwindcss(), react()],
  resolve: {
    alias: { '@aerial-theme': THEME_DIR },
    dedupe: ['react', 'react-dom'],
    preserveSymlinks: IN_BAZEL,
  },
  server: {
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), THEME_DIR, UI_DIR] },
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
        'src/storybook/**',
        'src/test/**',
      ],
      thresholds: { lines: 95, branches: 95, functions: 95, statements: 95 },
    },
  },
});
