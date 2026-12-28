import { existsSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { StorybookConfig } from '@storybook/react-vite';

const PUBLIC_FAVICON = fileURLToPath(new URL('../public/favicon.svg', import.meta.url));
let cachedFaviconPath: string | undefined;

function materializeRegularFile(src: string): string {
  if (cachedFaviconPath && existsSync(cachedFaviconPath)) {
    return cachedFaviconPath;
  }
  const dir = mkdtempSync(join(tmpdir(), 'aerial-sb-favicon-'));
  const dest = join(dir, 'favicon.svg');
  // Write a fresh regular file (0644) rather than returning the Bazel input symlink:
  // Storybook 11.1.0 calls fs.cp(favicon, out, { force: true }) without dereference: true,
  // which fails with EEXIST after staticDirs has already copied public/favicon.svg.
  writeFileSync(dest, readFileSync(src));
  cachedFaviconPath = dest;
  return dest;
}

const config: StorybookConfig & {
  favicon?: (value: string | undefined) => string | undefined;
} = {
  stories: ['../src/**/*.stories.@(ts|tsx)'],
  addons: ['@storybook/addon-docs'],
  framework: {
    name: '@storybook/react-vite',
    options: {},
  },
  core: {
    disableTelemetry: true,
  },
  favicon: (value) => {
    const candidate = value ?? (existsSync(PUBLIC_FAVICON) ? PUBLIC_FAVICON : undefined);
    return candidate ? materializeRegularFile(candidate) : undefined;
  },
  viteFinal(viteConfig) {
    return {
      ...viteConfig,
      base: './',
    };
  },
};

export default config;
