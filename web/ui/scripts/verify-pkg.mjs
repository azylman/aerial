import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = dirname(fileURLToPath(import.meta.url));
const UI_DIR = resolve(SCRIPT_DIR, '..');
const DIST_PKG_DIR = join(UI_DIR, 'dist-pkg');
const DIST_DIR = join(DIST_PKG_DIR, 'dist');
const FONTS_DIST_DIR_PATH = join(DIST_DIR, 'fonts');
const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;

if (process.argv.includes('--build')) {
  execFileSync(process.execPath, [join(SCRIPT_DIR, 'build-pkg.mjs')], {
    cwd: UI_DIR,
    stdio: 'inherit',
  });
}

function walkFiles(dir, prefix = '') {
  const results = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...walkFiles(full, rel));
    } else {
      results.push(rel);
    }
  }
  return results;
}

function readNonEmptyFile(path, label) {
  assert.ok(existsSync(path), `Missing ${label}: ${path}`);
  const size = statSync(path).size;
  assert.ok(size > 0, `Empty ${label}: ${path}`);
  return readFileSync(path, 'utf8');
}

// 1. Workspace package.json must remain private @aerial/ui
const workspacePkg = JSON.parse(readFileSync(join(UI_DIR, 'package.json'), 'utf8'));
assert.equal(workspacePkg.name, '@aerial/ui', 'Workspace package name must stay @aerial/ui');
assert.equal(workspacePkg.private, true, 'Workspace package must stay private: true');

// 2. Published package.json contract
const publishedPkg = JSON.parse(
  readNonEmptyFile(join(DIST_PKG_DIR, 'package.json'), 'dist-pkg/package.json'),
);
assert.equal(publishedPkg.name, '@azylman/aerial-ui');
assert.match(publishedPkg.version, SEMVER_RE, `Invalid published version: ${publishedPkg.version}`);
if (process.env.AERIAL_UI_VERSION?.trim()) {
  const expectedVersion = process.env.AERIAL_UI_VERSION.trim().replace(/^(?:ui-v|v)/, '');
  assert.equal(publishedPkg.version, expectedVersion);
}
assert.equal(publishedPkg.license, 'Apache-2.0 AND OFL-1.1');
assert.equal(publishedPkg.type, 'module');
assert.deepEqual(publishedPkg.sideEffects, ['*.css']);
assert.deepEqual(publishedPkg.files, ['dist', 'README.md', 'LICENSE']);
assert.deepEqual(publishedPkg.exports, {
  '.': {
    types: './dist/index.d.ts',
    import: './dist/index.js',
  },
  './styles.css': './dist/styles.css',
  './fonts.css': './dist/fonts.css',
  './tokens.css': './dist/tokens.css',
});
assert.deepEqual(publishedPkg.peerDependencies, {
  react: '^19.0.0',
  'react-dom': '^19.0.0',
});
for (const dep of ['@base-ui/react', 'clsx', 'tailwind-merge']) {
  assert.equal(
    publishedPkg.dependencies?.[dep],
    workspacePkg.dependencies?.[dep],
    `Dependency version mismatch for ${dep}`,
  );
}
assert.deepEqual(publishedPkg.publishConfig, {
  access: 'public',
  provenance: true,
});
assert.deepEqual(publishedPkg.repository, {
  type: 'git',
  url: 'https://github.com/azylman/aerial.git',
  directory: 'web/ui',
});

// 3. Tree-shakeable JS and .d.ts outputs
const indexJs = readNonEmptyFile(join(DIST_DIR, 'index.js'), 'dist/index.js');
const indexDts = readNonEmptyFile(join(DIST_DIR, 'index.d.ts'), 'dist/index.d.ts');
assert.ok(
  indexJs.includes('./components/Button/Button.js'),
  'dist/index.js must re-export preserved component modules',
);
assert.ok(
  indexDts.includes('./components/Button/Button.js'),
  'dist/index.d.ts must re-export declaration modules with explicit .js extensions',
);
const buttonJs = readNonEmptyFile(
  join(DIST_DIR, 'components', 'Button', 'Button.js'),
  'dist/components/Button/Button.js',
);
assert.ok(
  buttonJs.includes('@base-ui/react/button'),
  'Button.js must keep @base-ui/react/button externalized',
);
assert.ok(
  buttonJs.includes('react/jsx-runtime'),
  'Button.js must keep react/jsx-runtime externalized',
);
readNonEmptyFile(
  join(DIST_DIR, 'components', 'Button', 'Button.d.ts'),
  'dist/components/Button/Button.d.ts',
);

const distFiles = walkFiles(DIST_DIR);
const REL_DTS_SPECIFIER_RE =
  /(?:from\s+|import\s*\(\s*|import\s+)(['"])(\.\.?\/[^'"]+)\1/g;
const EXPLICIT_EXT_RE = /\.(?:[cm]?js|json|css)$/;
for (const rel of distFiles) {
  assert.ok(!rel.includes('.test.'), `Test file leaked into dist: ${rel}`);
  assert.ok(!rel.includes('.stories.'), `Story file leaked into dist: ${rel}`);
  assert.ok(!rel.startsWith('node_modules/'), `node_modules leaked into dist: ${rel}`);
  if (rel.endsWith('.d.ts')) {
    const dtsText = readFileSync(join(DIST_DIR, rel), 'utf8');
    for (const match of dtsText.matchAll(REL_DTS_SPECIFIER_RE)) {
      const spec = match[2];
      assert.ok(
        EXPLICIT_EXT_RE.test(spec),
        `Extensionless relative specifier "${spec}" in dist/${rel}`,
      );
    }
  }
}

// Verify licenses exist in dist-pkg
readNonEmptyFile(join(DIST_PKG_DIR, 'LICENSE'), 'dist-pkg/LICENSE');
readNonEmptyFile(join(FONTS_DIST_DIR_PATH, 'OFL.txt'), 'dist/fonts/OFL.txt');

// 4. Three CSS entrypoints
const stylesCss = readNonEmptyFile(join(DIST_DIR, 'styles.css'), 'dist/styles.css');
assert.ok(stylesCss.includes('--ae-canvas'), 'styles.css must include --ae-canvas');
assert.ok(
  !stylesCss.includes('@font-face'),
  'styles.css must not include @font-face declarations',
);
assert.ok(!stylesCss.includes('@source'), 'styles.css must not leave raw @source directives');
assert.ok(
  stylesCss.includes('.inline-flex') && stylesCss.includes('.bg-surface'),
  'styles.css must include compiled Tailwind v4 utilities',
);

const fontsCss = readNonEmptyFile(join(DIST_DIR, 'fonts.css'), 'dist/fonts.css');
assert.ok(fontsCss.includes('@font-face'), 'fonts.css must include @font-face declarations');
const fontRefs = [...fontsCss.matchAll(/url\((['"]?)\.\/fonts\/([^'")]+)\1\)/g)].map(
  (match) => match[2],
);
assert.ok(fontRefs.length > 0, 'fonts.css must reference copied ./fonts/*.woff2 files');
for (const fontFile of fontRefs) {
  const fontPath = join(DIST_DIR, 'fonts', fontFile);
  assert.ok(existsSync(fontPath), `Missing font asset referenced by fonts.css: ${fontFile}`);
  assert.ok(statSync(fontPath).size > 0, `Empty font asset: ${fontFile}`);
}

const tokensCss = readNonEmptyFile(join(DIST_DIR, 'tokens.css'), 'dist/tokens.css');
assert.ok(tokensCss.includes('--ae-canvas'), 'tokens.css must include --ae-canvas');
assert.ok(tokensCss.includes('--ae-dark-canvas'), 'tokens.css must include --ae-dark-canvas');
assert.ok(tokensCss.includes('--ae-light-canvas'), 'tokens.css must include --ae-light-canvas');
assert.ok(!tokensCss.includes('@font-face'), 'tokens.css must not include @font-face declarations');

// 5. Typecheck a consumer importing @azylman/aerial-ui under both bundler and nodenext
function resolveTscEntry() {
  const localBin = join(UI_DIR, 'node_modules', '.bin', 'tsc');
  if (existsSync(localBin)) return { cmd: localBin, args: [] };
  const tsDir = join(UI_DIR, 'node_modules', 'typescript');
  const tsPkg = JSON.parse(readFileSync(join(tsDir, 'package.json'), 'utf8'));
  const relBin = typeof tsPkg.bin === 'string' ? tsPkg.bin : tsPkg.bin?.tsc;
  assert.equal(typeof relBin, 'string', `Could not locate tsc bin in ${tsDir}/package.json`);
  const absBin = resolve(tsDir, relBin);
  assert.ok(existsSync(absBin), `TypeScript binary not found at ${absBin}`);
  if (/\.(?:[cm]?js)$/.test(absBin)) return { cmd: process.execPath, args: [absBin] };
  return { cmd: absBin, args: [] };
}

function verifyConsumerTypeResolution() {
  const { cmd: tscCmd, args: tscArgs } = resolveTscEntry();
  const consumerDir = mkdtempSync(join(tmpdir(), 'aerial-ui-consumer-'));
  try {
    mkdirSync(join(consumerDir, 'node_modules', '@azylman'), { recursive: true });
    symlinkSync(DIST_PKG_DIR, join(consumerDir, 'node_modules', '@azylman', 'aerial-ui'), 'dir');
    for (const pkg of ['react', '@types/react', 'react-dom', '@types/react-dom', '@base-ui/react']) {
      const target = join(UI_DIR, 'node_modules', pkg);
      if (existsSync(target)) {
        const dest = join(consumerDir, 'node_modules', pkg);
        mkdirSync(dirname(dest), { recursive: true });
        symlinkSync(target, dest, 'dir');
      }
    }
    writeFileSync(
      join(consumerDir, 'package.json'),
      JSON.stringify({ name: 'consumer-check', private: true, type: 'module' }, null, 2),
    );
    writeFileSync(
      join(consumerDir, 'index.tsx'),
      [
        "import { Button, Card, Popover, cn } from '@azylman/aerial-ui';",
        'export const el = () => <Card className={cn("p-2")}><Button size="touch">Hi</Button><Popover.Root /></Card>;',
      ].join('\n'),
    );
    for (const config of [
      { name: 'tsconfig.bundler.json', module: 'ESNext', moduleResolution: 'bundler' },
      { name: 'tsconfig.nodenext.json', module: 'NodeNext', moduleResolution: 'nodenext' },
    ]) {
      writeFileSync(
        join(consumerDir, config.name),
        JSON.stringify({
          compilerOptions: {
            target: 'ES2023',
            lib: ['ES2023', 'DOM'],
            module: config.module,
            moduleResolution: config.moduleResolution,
            jsx: 'react-jsx',
            strict: true,
            skipLibCheck: true,
            noEmit: true,
          },
          include: ['index.tsx'],
        }),
      );
      execFileSync(tscCmd, [...tscArgs, '-p', join(consumerDir, config.name)], {
        cwd: consumerDir,
        stdio: 'inherit',
      });
    }
  } finally {
    rmSync(consumerDir, { recursive: true, force: true });
  }
}
verifyConsumerTypeResolution();

// 6. Verify clean tarball via npm pack --dry-run
const npmCacheDir = mkdtempSync(join(tmpdir(), 'aerial-ui-npm-cache-'));
let packRaw;
try {
  packRaw = execFileSync('npm', ['pack', '--dry-run', '--json'], {
    cwd: DIST_PKG_DIR,
    env: { ...process.env, npm_config_cache: npmCacheDir },
    encoding: 'utf8',
  });
} finally {
  rmSync(npmCacheDir, { recursive: true, force: true });
}
const packInfo = JSON.parse(packRaw);
assert.ok(Array.isArray(packInfo) && packInfo.length === 1, 'Expected single tarball entry from npm pack');
const packedPaths = new Set(packInfo[0].files.map((file) => file.path));
for (const required of [
  'package.json',
  'README.md',
  'LICENSE',
  'dist/index.js',
  'dist/index.d.ts',
  'dist/styles.css',
  'dist/fonts.css',
  'dist/tokens.css',
  'dist/fonts/OFL.txt',
  ...fontRefs.map((fontFile) => `dist/fonts/${fontFile}`),
]) {
  assert.ok(packedPaths.has(required), `Missing required file in npm pack output: ${required}`);
}
for (const path of packedPaths) {
  assert.ok(!path.includes('node_modules/'), `Unexpected node_modules entry in tarball: ${path}`);
  assert.ok(!path.includes('.tmp-css'), `Unexpected temp CSS entry in tarball: ${path}`);
}

console.log(
  `Verified ${publishedPkg.name}@${publishedPkg.version} (${packInfo[0].files.length} packed files, styles.css=${Buffer.byteLength(stylesCss, 'utf8')} bytes, fonts=${fontRefs.length})`,
);
