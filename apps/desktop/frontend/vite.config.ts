import { fileURLToPath } from 'node:url';
import babel from '@rolldown/plugin-babel';
import tailwindcss from '@tailwindcss/vite';
import react, { reactCompilerPreset } from '@vitejs/plugin-react';
import { searchForWorkspaceRoot } from 'vite';
import { defineConfig } from 'vitest/config';

const THEME_DIR = fileURLToPath(new URL('../../../web/theme', import.meta.url));
const UI_DIR = fileURLToPath(new URL('../../../web/ui', import.meta.url));

export default defineConfig({
  base: './',
  plugins: [
    tailwindcss(),
    react(),
    babel({
      presets: [reactCompilerPreset()],
    }),
  ],
  resolve: {
    alias: {
      '@aerial-theme': THEME_DIR,
    },
  },
  server: {
    fs: {
      allow: [searchForWorkspaceRoot(process.cwd()), THEME_DIR, UI_DIR],
    },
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
        'src/types.ts',
        'src/**/*.test.{ts,tsx}',
        'src/**/*.stories.{ts,tsx}',
        'src/storybook/**',
      ],
      thresholds: { lines: 65, branches: 55, functions: 60, statements: 65 },
    },
  },
});
