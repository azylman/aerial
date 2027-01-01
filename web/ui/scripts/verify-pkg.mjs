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
import tailwindcss from '@tailwindcss/vite';
import { build as viteBuild } from 'vite';

const SCRIPT_DIR = dirname(fileURLToPath(import.meta.url));
const UI_DIR = resolve(SCRIPT_DIR, '..');
const SRC_DIR = join(UI_DIR, 'src');
const DIST_PKG_DIR = join(UI_DIR, 'dist-pkg');
const DIST_DIR = join(DIST_PKG_DIR, 'dist');
const FONTS_DIST_DIR_PATH = join(DIST_DIR, 'fonts');
const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const LIB_SUBPATH_EXPORTS = [
  ['./cn', 'lib/cn', '.ts'],
  ['./portal-container', 'lib/PortalContainer', '.tsx'],
  ['./use-aerial-theme', 'lib/useAerialTheme', '.ts'],
];

function pascalToKebab(name) {
  return name.replace(/([a-z0-9])([A-Z])/g, '$1-$2').toLowerCase();
}

function buildExpectedExports() {
  const exportsMap = {
    '.': {
      types: './dist/index.d.ts',
      import: './dist/index.js',
    },
    './styles.css': './dist/styles.css',
    './fonts.css': './dist/fonts.css',
    './tokens.css': './dist/tokens.css',
    './theme.css': './dist/theme.css',
    './prose.css': './dist/prose.css',
  };
  const workspaceExportsMap = {
    '.': './src/index.ts',
    './styles/prose.css': './src/styles/prose.css',
    './styles/theme.css': './src/styles/theme.css',
    './prose.css': './src/styles/prose.css',
    './theme.css': './src/styles/theme.css',
  };

  const componentsDir = join(SRC_DIR, 'components');
  const componentNames = readdirSync(componentsDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name)
    .sort();

  const entries = [];
  for (const name of componentNames) {
    entries.push([`./${pascalToKebab(name)}`, `components/${name}/${name}`, '.tsx']);
  }
  for (const [subpath, relBase, ext] of LIB_SUBPATH_EXPORTS) {
    entries.push([subpath, relBase, ext]);
  }
  entries.sort(([a], [b]) => a.localeCompare(b));

  for (const [subpath, relBase, ext] of entries) {
    exportsMap[subpath] = {
      types: `./dist/${relBase}.d.ts`,
      import: `./dist/${relBase}.js`,
    };
    workspaceExportsMap[subpath] = `./src/${relBase}${ext}`;
  }

  return { exportsMap, workspaceExportsMap, subpaths: entries };
}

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
assert.deepEqual(publishedPkg.bin, {
  'aerial-ui-lint': './dist/cli/lint.mjs',
});
const expected = buildExpectedExports();
assert.deepEqual(
  workspacePkg.exports,
  expected.workspaceExportsMap,
  'web/ui/package.json exports must match expected subpath exports',
);
assert.deepEqual(publishedPkg.exports, expected.exportsMap);
for (const [subpath, relBase] of expected.subpaths) {
  readNonEmptyFile(
    join(DIST_DIR, `${relBase}.js`),
    `subpath ${subpath} module dist/${relBase}.js`,
  );
  readNonEmptyFile(
    join(DIST_DIR, `${relBase}.d.ts`),
    `subpath ${subpath} types dist/${relBase}.d.ts`,
  );
}
assert.deepEqual(publishedPkg.peerDependencies, {
  react: '^19.0.0',
  'react-dom': '^19.0.0',
  typescript: '>=5.0.0',
});
assert.deepEqual(publishedPkg.peerDependenciesMeta, {
  typescript: {
    optional: true,
  },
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

// 4. Five CSS entrypoints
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
assert.ok(
  stylesCss.includes('.ae-ambient-backdrop'),
  'styles.css must expose opt-in .ae-ambient-backdrop utility',
);
const BODY_AMBIENT_COMPILED_RE =
  /body(?::not\(\[data-ambient=[^\]]+\]\))?\{[^}]*background-image:var\(--ae-ambient-backdrop\)/;
assert.ok(
  !BODY_AMBIENT_COMPILED_RE.test(stylesCss),
  'styles.css must not inject ambient backdrop on body',
);
assert.ok(
  BODY_AMBIENT_COMPILED_RE.test('body{background-image:var(--ae-ambient-backdrop)}') &&
    BODY_AMBIENT_COMPILED_RE.test(
      'body:not([data-ambient=none]){background-image:var(--ae-ambient-backdrop)}',
    ) &&
    BODY_AMBIENT_COMPILED_RE.test(
      'body:not([data-ambient="none"]){background-image:var(--ae-ambient-backdrop)}',
    ) &&
    !BODY_AMBIENT_COMPILED_RE.test(
      '.ae-ambient-backdrop{background-image:var(--ae-ambient-backdrop)}',
    ),
  'BODY_AMBIENT_COMPILED_RE must match bare and guarded body rules without matching .ae-ambient-backdrop',
);

const themeCss = readNonEmptyFile(join(DIST_DIR, 'theme.css'), 'dist/theme.css');
assert.ok(themeCss.includes('@import "./tokens.css";'), 'theme.css must import ./tokens.css');
assert.ok(themeCss.includes('@theme inline'), 'theme.css must include @theme inline');
assert.ok(themeCss.includes('@custom-variant dark'), 'theme.css must include @custom-variant dark');
assert.ok(
  themeCss.includes('@source "./components";') && themeCss.includes('@source "./lib";'),
  'theme.css must register @source directives for built components and lib modules',
);
assert.ok(
  themeCss.includes('.safe-pb') && themeCss.includes('.safe-pt'),
  'theme.css must include .safe-pb and .safe-pt utilities',
);
assert.ok(
  themeCss.includes('.ae-ambient-backdrop'),
  'theme.css must include opt-in .ae-ambient-backdrop utility',
);
assert.ok(!themeCss.includes('@font-face'), 'theme.css must not include @font-face declarations');
assert.ok(!/@layer\s+base/.test(themeCss), 'theme.css must not include @layer base body resets');
assert.ok(
  themeCss.includes('[data-cursor="none"]') && themeCss.includes('cursor: none'),
  'theme.css must include unlayered [data-cursor="none"] kiosk cursor rule',
);
assert.ok(
  /\[data-cursor=["']?none["']?\]/.test(stylesCss) && /cursor:\s*none/.test(stylesCss),
  'styles.css must include [data-cursor="none"] kiosk cursor rule',
);
assert.ok(
  themeCss.includes('[data-glass="off"]') &&
    themeCss.includes('backdrop-filter: none') &&
    themeCss.includes('--ae-glass-card') &&
    themeCss.includes('--ae-glass-hairline: var(--ae-border)') &&
    themeCss.includes('--ae-glass-toolbar-bg: linear-gradient(var(--ae-surface-elevated), var(--ae-surface-elevated))') &&
    themeCss.includes('--ae-glass-toolbar-border: var(--ae-border)') &&
    themeCss.includes('--ae-glass-dialog-bg: linear-gradient(var(--ae-surface-elevated), var(--ae-surface-elevated))') &&
    themeCss.includes('--ae-glass-dialog-border: var(--ae-border)') &&
    /\[data-glass="off"\]\s+\.ae-glass-specular::after\s*\{\s*display:\s*none;\s*\}/.test(themeCss),
  'theme.css must include unlayered [data-glass="off"] backdrop-filter, solid/border token overrides, and specular suppression',
);
assert.ok(
  /\[data-glass=["']?off["']?\]/.test(stylesCss) &&
    /(?<![-\w])backdrop-filter:\s*none/.test(stylesCss) &&
    stylesCss.includes('--ae-glass-card') &&
    /--ae-glass-hairline:\s*var\(--ae-border\)/.test(stylesCss) &&
    /--ae-glass-toolbar-border:\s*var\(--ae-border\)/.test(stylesCss) &&
    /--ae-glass-dialog-border:\s*var\(--ae-border\)/.test(stylesCss) &&
    /linear-gradient\(\s*var\(--ae-surface-elevated\)\s*,\s*var\(--ae-surface-elevated\)\s*\)/.test(
      stylesCss,
    ) &&
    /\[data-glass=["']?off["']?\]\s*\.ae-glass-specular::?after\s*\{\s*display:\s*none\s*;?\s*\}/.test(
      stylesCss,
    ),
  'styles.css must include [data-glass="off"] backdrop-filter, solid/border token overrides, and specular suppression',
);

const proseCss = readNonEmptyFile(join(DIST_DIR, 'prose.css'), 'dist/prose.css');
assert.ok(
  proseCss.includes('.docs-prose') &&
    proseCss.includes('.docs-heading-anchor') &&
    proseCss.includes('.hljs-keyword') &&
    proseCss.includes('--ae-ink'),
  'prose.css must include .docs-prose, .docs-heading-anchor, .hljs-*, and --ae-* tokens',
);
assert.ok(!proseCss.includes('@font-face'), 'prose.css must not include @font-face declarations');

function verifyProseCssRadii() {
  const disallowed = [];
  const stripped = proseCss.replace(/\/\*[\s\S]*?\*\//g, '');
  const radiusDeclRe = /(^|[;{\s])(border-(?:[a-z-]+-)?radius)\s*:\s*([^;{}]+)/gi;
  const allowedTokenRe =
    /^(?:0|0px|inherit|initial|unset|50%|9999px|var\(\s*--ae-radius-(?:md|lg|full)\s*\))$/i;
  for (const match of stripped.matchAll(radiusDeclRe)) {
    const prop = match[2].toLowerCase();
    const val = match[3].trim();
    const tokens = [];
    let buf = '';
    let depth = 0;
    for (let i = 0; i < val.length; i += 1) {
      const ch = val[i];
      if (ch === '(') depth += 1;
      else if (ch === ')' && depth > 0) depth -= 1;
      if (depth === 0 && (/\s/.test(ch) || ch === '/')) {
        if (buf.trim()) tokens.push(buf.trim());
        buf = '';
      } else {
        buf += ch;
      }
    }
    if (buf.trim()) tokens.push(buf.trim());
    for (const tok of tokens) {
      if (!allowedTokenRe.test(tok)) {
        disallowed.push(`${prop}: ${val} (token "${tok}")`);
      }
    }
  }
  assert.equal(
    disallowed.length,
    0,
    `dist/prose.css must not contain raw/disallowed border-radius values: ${disallowed.join('; ')}`,
  );
}
verifyProseCssRadii();

const fontsCss = readNonEmptyFile(join(DIST_DIR, 'fonts.css'), 'dist/fonts.css');
assert.ok(fontsCss.includes('@font-face'), 'fonts.css must include @font-face declarations');
const fontRefs = [...fontsCss.matchAll(/url\((['"]?)\.\/fonts\/([^'")]+)\1\)/g)].map(
  (match) => match[2],
);
assert.ok(fontRefs.length > 0, 'fonts.css must reference copied ./fonts/*.woff2 files');
assert.ok(
  fontRefs.includes('geist-latin-500.woff2'),
  'fonts.css must reference geist-latin-500.woff2',
);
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

// 4b. Font-weight coverage & aerial-fonts.css parity gate
const FONT_WEIGHT_UTILITY_MAP = {
  thin: 100,
  extralight: 200,
  light: 300,
  normal: 400,
  medium: 500,
  semibold: 600,
  bold: 700,
  extrabold: 800,
  black: 900,
};
const REQUIRED_FONT_WEIGHTS = [400, 500, 600, 700];
const FONT_WEIGHT_UTILITY_RE =
  /(?<![a-zA-Z0-9_-])font-(thin|extralight|light|normal|medium|semibold|bold|extrabold|black)\b/g;

function parseFontFaces(css, label) {
  const entries = [];
  for (const blockMatch of css.matchAll(/@font-face\s*\{([^}]*)\}/g)) {
    const block = blockMatch[1];
    const familyMatch = /font-family\s*:\s*["']?([^"';]+?)["']?\s*(?:;|$)/.exec(block);
    const weightMatch = /font-weight\s*:\s*(\d+)/.exec(block);
    const urlMatch = /url\((['"]?)\.\/fonts\/([^'")]+)\1\)/.exec(block);
    assert.ok(familyMatch && weightMatch && urlMatch, `Malformed @font-face block in ${label}`);
    entries.push({
      family: familyMatch[1].trim(),
      weight: Number(weightMatch[1]),
      filename: urlMatch[2].trim(),
    });
  }
  return entries;
}

function verifyFontWeightCoverage() {
  const distFaces = parseFontFaces(fontsCss, 'dist/fonts.css');
  const weightsByFamily = new Map();
  for (const face of distFaces) {
    if (!weightsByFamily.has(face.family)) weightsByFamily.set(face.family, new Set());
    weightsByFamily.get(face.family).add(face.weight);
  }

  for (const family of ['Geist', 'Geist Mono']) {
    const available = weightsByFamily.get(family) ?? new Set();
    assert.ok(available.size > 0, `dist/fonts.css must declare @font-face weights for ${family}`);
    for (const requiredWeight of REQUIRED_FONT_WEIGHTS) {
      assert.ok(
        available.has(requiredWeight),
        `dist/fonts.css must declare ${family} weight ${requiredWeight} (available: ${[...available].sort((a, b) => a - b).join(', ')})`,
      );
    }
  }

  const usedGeistWeights = new Map();
  const usedMonoWeights = new Map();
  for (const sub of ['components', 'lib']) {
    const baseDir = join(SRC_DIR, sub);
    for (const rel of walkFiles(baseDir)) {
      if (!/\.(?:ts|tsx)$/.test(rel) || rel.includes('.test.') || rel.includes('.stories.')) continue;
      const src = readFileSync(join(baseDir, rel), 'utf8');
      for (const match of src.matchAll(FONT_WEIGHT_UTILITY_RE)) {
        const utility = match[1];
        const weight = FONT_WEIGHT_UTILITY_MAP[utility];
        if (!usedGeistWeights.has(weight)) usedGeistWeights.set(weight, new Set());
        usedGeistWeights.get(weight).add(`${sub}/${rel} (font-${utility})`);
      }
      const lines = src.split('\n');
      for (const line of lines) {
        if (!/\bfont-mono\b/.test(line)) continue;
        for (const match of line.matchAll(FONT_WEIGHT_UTILITY_RE)) {
          const utility = match[1];
          const weight = FONT_WEIGHT_UTILITY_MAP[utility];
          if (!usedMonoWeights.has(weight)) usedMonoWeights.set(weight, new Set());
          usedMonoWeights.get(weight).add(`${sub}/${rel} (font-${utility})`);
        }
      }
    }
  }

  for (const [family, usedWeights] of [
    ['Geist', usedGeistWeights],
    ['Geist Mono', usedMonoWeights],
  ]) {
    const available = weightsByFamily.get(family) ?? new Set();
    const missing = [];
    for (const [weight, locations] of [...usedWeights.entries()].sort(([a], [b]) => a - b)) {
      if (!available.has(weight)) {
        missing.push(`weight ${weight} used in ${[...locations].slice(0, 3).join(', ')}`);
      }
    }
    assert.equal(
      missing.length,
      0,
      `Missing ${family} @font-face declarations in dist/fonts.css for: ${missing.join('; ')} (available: ${[...available].sort((a, b) => a - b).join(', ')})`,
    );
  }

  const aerialFontsPath = resolve(UI_DIR, '..', 'theme', 'aerial-fonts.css');
  const aerialFontsCss = readNonEmptyFile(aerialFontsPath, 'web/theme/aerial-fonts.css');
  const aerialFaces = parseFontFaces(aerialFontsCss, 'web/theme/aerial-fonts.css');
  const toKeys = (faces) =>
    faces.map((f) => `${f.family}|${f.weight}|${f.filename}`).sort();
  assert.deepEqual(
    toKeys(aerialFaces),
    toKeys(distFaces),
    'web/theme/aerial-fonts.css must declare the exact same (family, weight, filename) set as dist/fonts.css',
  );
}
verifyFontWeightCoverage();

// 4c. Dead --ae-* token check across web/theme/aerial-tokens.css, web/ui/src/, and web/ui/dist-pkg/dist/
const PUBLIC_TOKEN_ALLOWLIST = new Set([
  // Required -rgb twins for --ae-dark-accent-fg / --ae-light-accent-fg (enforced by web/theme/aerial-theme.test.js).
  '--ae-dark-accent-fg-rgb',
  '--ae-light-accent-fg-rgb',
]);

function verifyNoDeadTokens() {
  const sourceTokensPath = resolve(UI_DIR, '..', 'theme', 'aerial-tokens.css');
  const sourceTokensCss = readNonEmptyFile(sourceTokensPath, 'web/theme/aerial-tokens.css');
  const declared = new Set();
  for (const match of sourceTokensCss.matchAll(/(--ae-[a-zA-Z0-9-]+)\s*:/g)) {
    declared.add(match[1]);
  }
  assert.ok(declared.size > 0, 'Expected --ae-* declarations in web/theme/aerial-tokens.css');

  const referenced = new Set();
  const varRefRe = /var\s*\(\s*(--ae-[a-zA-Z0-9-]+)(?![a-zA-Z0-9-])/g;
  const anyRefRe = /(--ae-[a-zA-Z0-9-]+)(?![a-zA-Z0-9-])/g;

  for (const match of sourceTokensCss.matchAll(varRefRe)) {
    referenced.add(match[1]);
  }

  for (const rel of walkFiles(SRC_DIR)) {
    if (rel.startsWith('lint/') || rel.includes('.test.') || rel.includes('.stories.')) continue;
    if (!/\.(?:ts|tsx|css|js|mjs|html)$/.test(rel)) continue;
    const text = readFileSync(join(SRC_DIR, rel), 'utf8');
    const re = rel.endsWith('.css') ? varRefRe : anyRefRe;
    for (const match of text.matchAll(re)) {
      referenced.add(match[1]);
    }
  }

  for (const rel of walkFiles(DIST_DIR)) {
    if (rel.startsWith('cli/')) continue;
    if (!/\.(?:js|mjs|css|d\.ts)$/.test(rel)) continue;
    const text = readFileSync(join(DIST_DIR, rel), 'utf8');
    const re = rel.endsWith('.css') ? varRefRe : anyRefRe;
    for (const match of text.matchAll(re)) {
      referenced.add(match[1]);
    }
  }

  const dead = [...declared]
    .filter((tok) => !referenced.has(tok) && !PUBLIC_TOKEN_ALLOWLIST.has(tok))
    .sort();
  assert.equal(
    dead.length,
    0,
    `Unreferenced --ae-* tokens in web/theme/aerial-tokens.css: ${dead.join(', ')}`,
  );
}
verifyNoDeadTokens();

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

function linkConsumerNodeModules(consumerDir) {
  mkdirSync(join(consumerDir, 'node_modules', '@azylman'), { recursive: true });
  symlinkSync(DIST_PKG_DIR, join(consumerDir, 'node_modules', '@azylman', 'aerial-ui'), 'dir');
  for (const pkg of [
    'react',
    '@types/react',
    'react-dom',
    '@types/react-dom',
    '@base-ui/react',
    'clsx',
    'tailwind-merge',
    'tailwindcss',
  ]) {
    const target = join(UI_DIR, 'node_modules', pkg);
    if (existsSync(target)) {
      const dest = join(consumerDir, 'node_modules', pkg);
      mkdirSync(dirname(dest), { recursive: true });
      symlinkSync(target, dest, 'dir');
    }
  }
}

function verifyConsumerTypeResolution() {
  const { cmd: tscCmd, args: tscArgs } = resolveTscEntry();
  const consumerDir = mkdtempSync(join(tmpdir(), 'aerial-ui-consumer-'));
  try {
    linkConsumerNodeModules(consumerDir);
    writeFileSync(
      join(consumerDir, 'package.json'),
      JSON.stringify({ name: 'consumer-check', private: true, type: 'module' }, null, 2),
    );
    writeFileSync(
      join(consumerDir, 'index.tsx'),
      [
        "import { Button, Card, Popover, cn } from '@azylman/aerial-ui';",
        "import { Button as SubpathButton } from '@azylman/aerial-ui/button';",
        "import { Badge } from '@azylman/aerial-ui/badge';",
        "import { Select } from '@azylman/aerial-ui/select';",
        "import { Slider } from '@azylman/aerial-ui/slider';",
        "import { Tabs } from '@azylman/aerial-ui/tabs';",
        "import { Toggle } from '@azylman/aerial-ui/toggle';",
        "import { cn as subpathCn } from '@azylman/aerial-ui/cn';",
        "import { PortalContainerProvider } from '@azylman/aerial-ui/portal-container';",
        "import { BrandMark } from '@azylman/aerial-ui/brand-mark';",
        "import { CodeBlock, InlineCode } from '@azylman/aerial-ui/code-block';",
        "import { IconBadge } from '@azylman/aerial-ui/icon-badge';",
        "import { Kbd } from '@azylman/aerial-ui/kbd';",
        "import { SearchInput } from '@azylman/aerial-ui/search-input';",
        "import { StatusDot } from '@azylman/aerial-ui/status-dot';",
        "import { ThemeToggle } from '@azylman/aerial-ui/theme-toggle';",
        "import { AERIAL_THEME_COLORS, useAerialTheme } from '@azylman/aerial-ui/use-aerial-theme';",
        'export { AERIAL_THEME_COLORS, useAerialTheme };',
        'export const el = () => (',
        '  <PortalContainerProvider container={null}>',
        '    <Card className={cn("p-2", subpathCn("gap-2"))}>',
        '      <Button size="md" touchTarget>Hi</Button>',
        '      <SubpathButton variant="secondary">Subpath</SubpathButton>',
        '      <Button iconOnly variant="ghost" aria-label="Menu"><span /></Button>',
        '      <Badge tone="ok">OK</Badge>',
        '      <Popover.Root />',
        '      <Select.Root><Select.Trigger><Select.Value /></Select.Trigger></Select.Root>',
        '      <Slider.Root defaultValue={50}><Slider.Control><Slider.Track><Slider.Indicator /><Slider.Thumb /></Slider.Track></Slider.Control></Slider.Root>',
        '      <Tabs.Root defaultValue="a"><Tabs.List><Tabs.Tab value="a">A</Tabs.Tab></Tabs.List><Tabs.Panel value="a">Panel</Tabs.Panel></Tabs.Root>',
        '      <Toggle>On</Toggle>',
        '      <BrandMark size="sm" variant="monochrome" />',
        '      <IconBadge tone="accent"><StatusDot tone="ok" pulse /></IconBadge>',
        '      <Kbd>K</Kbd>',
        '      <SearchInput placeholder="Search" shortcut="⌘K" />',
        '      <CodeBlock language="sh" code="echo hi" />',
        '      <InlineCode>inline</InlineCode>',
        '      <ThemeToggle />',
        '    </Card>',
        '  </PortalContainerProvider>',
        ');',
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

// 5b. Verify Button + Badge imports tree-shake out heavy overlays
// Note: @base-ui/react/button legitimately pulls tiny DOM helpers from @floating-ui/utils;
// forbid positioning packages (@floating-ui/core, /dom, /react) and overlay components instead.
const FORBIDDEN_TREE_SHAKE_MARKERS = [
  'SelectRoot',
  'PopoverRoot',
  'SliderRoot',
  'OverlayAnimated',
  '@floating-ui/core',
  '@floating-ui/dom',
  '@floating-ui/react',
  'floatingUI',
  'useFloating',
  '@base-ui/react/select',
  '@base-ui/react/popover',
  '@base-ui/react/slider',
  '@base-ui/react/dialog',
  '@base-ui/react/combobox',
];

async function verifyTreeShaking() {
  const consumerDir = mkdtempSync(join(tmpdir(), 'aerial-ui-treeshake-'));
  try {
    linkConsumerNodeModules(consumerDir);
    writeFileSync(
      join(consumerDir, 'package.json'),
      JSON.stringify({ name: 'treeshake-check', private: true, type: 'module' }, null, 2),
    );
    const cases = [
      {
        name: 'subpath',
        source: [
          "import { Button } from '@azylman/aerial-ui/button';",
          "import { Badge } from '@azylman/aerial-ui/badge';",
          'export const render = () => [Button, Badge];',
        ].join('\n'),
      },
      {
        name: 'barrel',
        source: [
          "import { Button, Badge } from '@azylman/aerial-ui';",
          'export const render = () => [Button, Badge];',
        ].join('\n'),
      },
    ];
    for (const testCase of cases) {
      const entryPath = join(consumerDir, `${testCase.name}.js`);
      const outDir = join(consumerDir, `out-${testCase.name}`);
      writeFileSync(entryPath, testCase.source);
      await viteBuild({
        configFile: false,
        root: consumerDir,
        logLevel: 'silent',
        build: {
          outDir,
          emptyOutDir: true,
          minify: false,
          sourcemap: false,
          lib: {
            entry: entryPath,
            formats: ['es'],
            fileName: () => 'bundle.js',
          },
          rolldownOptions: {
            external: ['react', 'react-dom', 'react/jsx-runtime'],
          },
        },
      });
      const bundle = readNonEmptyFile(
        join(outDir, 'bundle.js'),
        `tree-shake ${testCase.name} bundle.js`,
      );
      assert.ok(
        bundle.includes('Button') && bundle.includes('Badge'),
        `tree-shake ${testCase.name} bundle must retain Button and Badge`,
      );
      for (const marker of FORBIDDEN_TREE_SHAKE_MARKERS) {
        assert.ok(
          !bundle.includes(marker),
          `tree-shake ${testCase.name} bundle unexpectedly contains "${marker}"`,
        );
      }
    }
  } finally {
    rmSync(consumerDir, { recursive: true, force: true });
  }
}
await verifyTreeShaking();

// 5c. Verify Tailwind v4 consumer importing only tailwindcss + @azylman/aerial-ui/theme.css emits component utilities
async function verifyThemeBridgeTailwindScan() {
  const consumerDir = mkdtempSync(join(tmpdir(), 'aerial-ui-theme-bridge-'));
  try {
    linkConsumerNodeModules(consumerDir);
    writeFileSync(
      join(consumerDir, 'package.json'),
      JSON.stringify({ name: 'theme-bridge-check', private: true, type: 'module' }, null, 2),
    );
    const entryCss = join(consumerDir, 'app.css');
    const sampleTsx = join(consumerDir, 'Sample.tsx');
    const outDir = join(consumerDir, 'out');
    writeFileSync(
      sampleTsx,
      'export const Sample = () => <div className="bg-ok bg-accent bg-media-stage text-media-ink bg-white bg-black bg-emerald-400 text-pink-700 font-sans font-mono font-serif rounded-sm rounded-md rounded-lg rounded-xl rounded-2xl rounded-full shadow-sm shadow-md shadow-lg shadow-xl shadow-2xl backdrop-blur-xs backdrop-blur-sm backdrop-blur-md backdrop-blur-lg backdrop-blur-xl backdrop-blur-2xl backdrop-blur-3xl ease-in ease-out ease-in-out ease-spring" />;\n',
    );
    writeFileSync(
      entryCss,
      [
        '@import "tailwindcss";',
        '@import "@azylman/aerial-ui/theme.css";',
        '@source "./Sample.tsx";',
      ].join('\n'),
    );
    await viteBuild({
      configFile: false,
      root: consumerDir,
      logLevel: 'silent',
      plugins: [tailwindcss()],
      build: {
        outDir,
        emptyOutDir: true,
        cssCodeSplit: true,
        cssMinify: true,
        rolldownOptions: {
          input: entryCss,
        },
      },
    });
    const cssFiles = walkFiles(outDir).filter((rel) => rel.endsWith('.css'));
    assert.ok(cssFiles.length > 0, 'theme bridge consumer build did not emit CSS');
    const compiled = readNonEmptyFile(join(outDir, cssFiles[0]), 'theme bridge consumer CSS');
    assert.ok(
      compiled.includes('--ae-canvas') && compiled.includes('--ae-radius-md'),
      'theme bridge consumer CSS must include Aerial tokens',
    );
    assert.ok(
      compiled.includes('.inline-flex') && compiled.includes('.bg-surface'),
      'theme bridge consumer CSS must emit component utilities via @source directives',
    );
    assert.ok(
      compiled.includes('.bg-ok') &&
        compiled.includes('.bg-accent') &&
        compiled.includes('.bg-media-stage') &&
        compiled.includes('.text-media-ink') &&
        compiled.includes('.font-sans') &&
        compiled.includes('.font-mono'),
      'theme bridge consumer CSS must emit semantic token and media primitive utilities',
    );
    assert.ok(
      !compiled.includes('.bg-white') &&
        !compiled.includes('.bg-black') &&
        !compiled.includes('.bg-emerald-400') &&
        !compiled.includes('.text-pink-700') &&
        !compiled.includes('.font-serif'),
      'theme bridge consumer CSS must NOT emit raw white/black, locked Tailwind default palette, or font utilities',
    );
    assert.ok(
      compiled.includes('.rounded-md') &&
        compiled.includes('.rounded-lg') &&
        compiled.includes('.rounded-full') &&
        compiled.includes('.shadow-sm') &&
        compiled.includes('.shadow-md') &&
        compiled.includes('.shadow-lg'),
      'theme bridge consumer CSS must emit locked radius and shadow scale utilities',
    );
    assert.ok(
      !compiled.includes('.rounded-sm') &&
        !compiled.includes('.rounded-xl') &&
        !compiled.includes('.rounded-2xl') &&
        !compiled.includes('.shadow-xl') &&
        !compiled.includes('.shadow-2xl'),
      'theme bridge consumer CSS must NOT emit locked-out radius or shadow utilities',
    );
    assert.ok(
      compiled.includes('.backdrop-blur-sm') &&
        compiled.includes('.backdrop-blur-md') &&
        compiled.includes('.ease-out') &&
        compiled.includes('.ease-spring'),
      'theme bridge consumer CSS must emit re-exposed blur and ease utilities',
    );
    assert.ok(
      !compiled.includes('.backdrop-blur-xs') &&
        !compiled.includes('.backdrop-blur-lg') &&
        !compiled.includes('.backdrop-blur-xl') &&
        !compiled.includes('.backdrop-blur-3xl') &&
        !/\.ease-in(?=[\s{,:])/.test(compiled),
      'theme bridge consumer CSS must NOT emit locked-out blur or ease utilities',
    );
    assert.ok(
      compiled.includes('data-\\[indeterminate\\]\\:ae-progress-indeterminate[data-indeterminate]') &&
        compiled.includes('@keyframes ae-progress-indeterminate'),
      'theme bridge consumer CSS must emit data-[indeterminate]:ae-progress-indeterminate and keyframes',
    );
    assert.ok(
      !BODY_AMBIENT_COMPILED_RE.test(compiled),
      'theme bridge consumer CSS must not inject ambient backdrop on body',
    );
    assert.ok(
      !compiled.includes('@font-face'),
      'theme bridge consumer CSS must not include @font-face declarations',
    );
  } finally {
    rmSync(consumerDir, { recursive: true, force: true });
  }
}
await verifyThemeBridgeTailwindScan();

// 5d. Verify aerial-ui-lint CLI bin is emitted and runs through a bin symlink
const lintCliPath = join(DIST_DIR, 'cli', 'lint.mjs');
const lintCliSrc = readNonEmptyFile(lintCliPath, 'dist/cli/lint.mjs');
assert.ok(lintCliSrc.startsWith('#!/usr/bin/env node'), 'dist/cli/lint.mjs must have node shebang');
assert.ok(
  lintCliSrc.includes('--ae-canvas') && lintCliSrc.includes('--font-sans') && lintCliSrc.includes('volume-x'),
  'dist/cli/lint.mjs must embed exported CSS custom properties and built-in Icon names',
);
readNonEmptyFile(join(DIST_DIR, 'cli', 'go_ast_guard.go'), 'dist/cli/go_ast_guard.go');
const cliHelp = execFileSync(process.execPath, [lintCliPath, '--help'], { encoding: 'utf8' });
assert.ok(cliHelp.includes('Usage: aerial-ui-lint'), 'aerial-ui-lint --help must print usage');
const symlinkDir = mkdtempSync(join(tmpdir(), 'aerial-ui-lint-symlink-'));
try {
  const binLink = join(symlinkDir, 'aerial-ui-lint');
  symlinkSync(lintCliPath, binLink);
  const badRepo = join(symlinkDir, 'repo');
  mkdirSync(join(badRepo, 'app', 'src'), { recursive: true });
  writeFileSync(
    join(badRepo, 'app', 'index.html'),
    '<!doctype html><html><head><meta name="theme-color" content="#181825"></head><body></body></html>\n',
  );
  let exitCode = 0;
  let stderr = '';
  try {
    execFileSync(process.execPath, [binLink, '--root', badRepo, '--skip-go'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch (err) {
    exitCode = err.status ?? 1;
    stderr = err.stderr ?? '';
  }
  assert.equal(exitCode, 1, 'symlinked aerial-ui-lint must exit 1 on violations');
  assert.match(stderr, /#181825/, 'symlinked aerial-ui-lint must report hardcoded theme-color violation');
} finally {
  rmSync(symlinkDir, { recursive: true, force: true });
}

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
  'dist/cli/lint.mjs',
  'dist/cli/go_ast_guard.go',
  'dist/styles.css',
  'dist/fonts.css',
  'dist/tokens.css',
  'dist/theme.css',
  'dist/prose.css',
  'dist/fonts/OFL.txt',
  ...fontRefs.map((fontFile) => `dist/fonts/${fontFile}`),
  ...expected.subpaths.flatMap(([, relBase]) => [`dist/${relBase}.js`, `dist/${relBase}.d.ts`]),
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
