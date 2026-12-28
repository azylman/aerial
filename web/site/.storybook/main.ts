import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import type { StorybookConfig } from '@storybook/react-vite';

const IS_BAZEL = Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR);
const SOURCE_FAVICON = fileURLToPath(new URL('../public/favicon.svg', import.meta.url));

const config: StorybookConfig & { favicon: (prev?: string) => string } = {
  stories: ['../src/**/*.stories.@(ts|tsx)'],
  addons: ['@storybook/addon-docs'],
  framework: {
    name: '@storybook/react-vite',
    options: {},
  },
  core: {
    disableTelemetry: true,
  },
  // Storybook 11's favicon copy calls fs.cp without dereference: true, which fails with EEXIST
  // when Bazel's execroot symlink overwrites the dereferenced copy from staticDirs.
  favicon: (prev) => {
    const src = prev ?? SOURCE_FAVICON;
    if (!IS_BAZEL) {
      return src;
    }
    const dir = path.join(os.tmpdir(), 'aerial-site-favicon');
    fs.mkdirSync(dir, { recursive: true });
    const dst = path.join(dir, path.basename(src));
    fs.copyFileSync(src, dst);
    fs.chmodSync(dst, 0o644);
    return dst;
  },
  viteFinal: (viteConfig) => ({
    ...viteConfig,
    base: './',
  }),
};

export default config;
