import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

const EXTERNAL_PACKAGES = new Set([
  'react',
  'react-dom',
  'react/jsx-runtime',
  'clsx',
  'tailwind-merge',
]);

function isExternal(id: string): boolean {
  return (
    EXTERNAL_PACKAGES.has(id) ||
    id === '@base-ui/react' ||
    id.startsWith('@base-ui/react/')
  );
}

export default defineConfig({
  plugins: [react()],
  resolve: {
    preserveSymlinks: Boolean(process.env.BAZEL_BINDIR || process.env.TEST_SRCDIR),
  },
  build: {
    outDir: 'dist-pkg/dist',
    emptyOutDir: true,
    minify: false,
    sourcemap: false,
    lib: {
      entry: fileURLToPath(new URL('./src/index.ts', import.meta.url)),
      formats: ['es'],
    },
    rolldownOptions: {
      external: isExternal,
      output: {
        preserveModules: true,
        preserveModulesRoot: 'src',
        entryFileNames: '[name].js',
        chunkFileNames: '[name].js',
      },
    },
  },
});
