import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import { build as viteBuild } from 'vite';

const SCRIPT_DIR = dirname(fileURLToPath(import.meta.url));
const UI_DIR = resolve(SCRIPT_DIR, '..');
const THEME_DIR = resolve(UI_DIR, '../theme');
const ROOT_LICENSE_PATH = resolve(UI_DIR, '../../LICENSE');
const SRC_DIR = join(UI_DIR, 'src');
const THEME_CSS_PATH = join(SRC_DIR, 'styles', 'theme.css');
const PROSE_CSS_PATH = join(SRC_DIR, 'styles', 'prose.css');
const TOKENS_CSS_PATH = join(THEME_DIR, 'aerial-tokens.css');
const ICON_TSX_PATH = join(SRC_DIR, 'components', 'Icon', 'Icon.tsx');
const FONTS_SRC_DIR = join(SRC_DIR, 'assets', 'fonts');
const FONT_LICENSE_PATH = join(FONTS_SRC_DIR, 'OFL.txt');
const DIST_PKG_DIR = join(UI_DIR, 'dist-pkg');
const DIST_DIR = join(DIST_PKG_DIR, 'dist');
const CLI_DIST_DIR = join(DIST_DIR, 'cli');
const FONTS_DIST_DIR = join(DIST_DIR, 'fonts');
const TMP_CSS_DIR = join(DIST_PKG_DIR, '.tmp-css');
const LINT_CLI_ENTRY = join(SRC_DIR, 'lint', 'cli.ts');
const LINT_GO_GUARD_SRC = join(SRC_DIR, 'lint', 'go_ast_guard.go');

const PUBLISHED_PACKAGE_NAME = '@azylman/aerial-ui';
const DEFAULT_VERSION = '0.1.0';
const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const RUNTIME_DEP_KEYS = ['@base-ui/react', 'clsx', 'tailwind-merge'];
const LIB_SUBPATH_EXPORTS = [
  ['./cn', 'lib/cn'],
  ['./portal-container', 'lib/PortalContainer'],
  ['./use-aerial-theme', 'lib/useAerialTheme'],
];

function pascalToKebab(name) {
  return name.replace(/([a-z0-9])([A-Z])/g, '$1-$2').toLowerCase();
}

function buildPublishedExports() {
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

  const componentsDir = join(SRC_DIR, 'components');
  const componentNames = readdirSync(componentsDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name)
    .sort();

  const entries = [];
  for (const name of componentNames) {
    const srcPath = join(componentsDir, name, `${name}.tsx`);
    assert.ok(existsSync(srcPath), `Missing component entry file: ${srcPath}`);
    entries.push([`./${pascalToKebab(name)}`, `components/${name}/${name}`]);
  }
  entries.push(...LIB_SUBPATH_EXPORTS);
  entries.sort(([a], [b]) => a.localeCompare(b));

  for (const [subpath, relBase] of entries) {
    const typesPath = `./dist/${relBase}.d.ts`;
    const importPath = `./dist/${relBase}.js`;
    assert.ok(
      existsSync(join(DIST_PKG_DIR, typesPath)),
      `Missing built declaration for ${subpath}: ${typesPath}`,
    );
    assert.ok(
      existsSync(join(DIST_PKG_DIR, importPath)),
      `Missing built module for ${subpath}: ${importPath}`,
    );
    exportsMap[subpath] = {
      types: typesPath,
      import: importPath,
    };
  }

  return exportsMap;
}

const FONT_FACE_RE = /@font-face\s*\{[^}]*\}/g;
const FONT_URL_RE = /url\((['"]?)\.\.\/assets\/fonts\/([^'")]+)\1\)/g;
const TOKENS_IMPORT_RE = /@import\s+["']@aerial-theme\/aerial-tokens\.css["'];/;
const BODY_AMBIENT_RULE_RE = /body(?::not\(\[data-ambient="none"\]\))?\s*\{[^}]*--ae-ambient-backdrop[^}]*\}/g;
const REL_DTS_SPECIFIER_RE =
  /((?:from\s+|import\s*\(\s*|import\s+)(['"]))(\.\.?\/[^'"]+)(\2)/g;
const EXPLICIT_EXT_RE = /\.(?:[cm]?js|json|css)$/;

function stripBalancedAtBlock(css, headerPattern) {
  const match = headerPattern.exec(css);
  if (!match) return css;
  const start = match.index;
  const openBrace = css.indexOf('{', start);
  if (openBrace === -1) return css;
  let depth = 0;
  for (let i = openBrace; i < css.length; i += 1) {
    if (css[i] === '{') depth += 1;
    else if (css[i] === '}') {
      depth -= 1;
      if (depth === 0) {
        return `${css.slice(0, start)}${css.slice(i + 1)}`;
      }
    }
  }
  return css;
}

const GENERATED_README = `# ${PUBLISHED_PACKAGE_NAME}

Tree-shakeable React 19 UI primitives styled with Aerial dual-theme design tokens.

## Installation

\`\`\`sh
npm install ${PUBLISHED_PACKAGE_NAME} react react-dom
\`\`\`

## CSS Entrypoints

Choose only what your application needs:

- \`${PUBLISHED_PACKAGE_NAME}/styles.css\` — compiled design tokens and Tailwind v4 utilities used by the components (no embedded \`@font-face\` declarations or unconditional \`body\` ambient backdrop).
- \`${PUBLISHED_PACKAGE_NAME}/theme.css\` — raw Tailwind v4 bridge (\`@import "./tokens.css"\`, \`@custom-variant dark\`, \`@theme inline\` mappings, opt-in backdrop/safe-area utilities, and \`@source\` directives for built components, without \`@font-face\` or base \`body\` resets).
- \`${PUBLISHED_PACKAGE_NAME}/fonts.css\` — optional self-hosted Geist and Geist Mono \`@font-face\` declarations and \`.woff2\` files.
- \`${PUBLISHED_PACKAGE_NAME}/prose.css\` — optional Markdown prose (\`.docs-prose*\`, \`.docs-heading-anchor*\`) and highlight.js (\`.hljs-*\`) styles mapped to \`--ae-*\` tokens.
- \`${PUBLISHED_PACKAGE_NAME}/tokens.css\` — raw CSS custom property theme tokens only.

\`\`\`ts
import '@azylman/aerial-ui/styles.css';
// Optional if your app does not already self-host Geist:
import '@azylman/aerial-ui/fonts.css';
import { Button } from '@azylman/aerial-ui';
\`\`\`
`;

function resolvePackageVersion(raw) {
  const trimmed = (raw ?? '').trim();
  const stripped = trimmed ? trimmed.replace(/^(?:ui-v|v)/, '') : DEFAULT_VERSION;
  assert.match(
    stripped,
    SEMVER_RE,
    `Invalid AERIAL_UI_VERSION "${raw}" (normalized to "${stripped}")`,
  );
  return stripped;
}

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

function runTscDeclarations() {
  const { cmd, args } = resolveTscEntry();
  execFileSync(cmd, [...args, '-p', join(UI_DIR, 'tsconfig.build.json')], {
    cwd: UI_DIR,
    stdio: 'inherit',
  });
  rewriteDtsRelativeSpecifiers(DIST_DIR);
}

function rewriteDtsRelativeSpecifiers(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      rewriteDtsRelativeSpecifiers(full);
    } else if (entry.name.endsWith('.d.ts')) {
      const original = readFileSync(full, 'utf8');
      const fileDir = dirname(full);
      const rewritten = original.replace(
        REL_DTS_SPECIFIER_RE,
        (_match, prefix, _quote, spec, suffix) => {
          if (EXPLICIT_EXT_RE.test(spec)) {
            return `${prefix}${spec}${suffix}`;
          }
          const target = resolve(fileDir, spec);
          if (existsSync(`${target}.d.ts`)) {
            return `${prefix}${spec}.js${suffix}`;
          }
          if (existsSync(join(target, 'index.d.ts'))) {
            return `${prefix}${spec}/index.js${suffix}`;
          }
          throw new Error(
            `Cannot resolve relative declaration specifier "${spec}" in ${full}`,
          );
        },
      );
      if (rewritten !== original) {
        writeFileSync(full, rewritten, 'utf8');
      }
    }
  }
}

function findCssAsset(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      const found = findCssAsset(full);
      if (found) return found;
    } else if (entry.name.endsWith('.css')) {
      return full;
    }
  }
  return null;
}

async function emitCssEntrypoints() {
  assert.ok(existsSync(TOKENS_CSS_PATH), `Missing ${TOKENS_CSS_PATH}`);
  assert.ok(existsSync(THEME_CSS_PATH), `Missing ${THEME_CSS_PATH}`);
  assert.ok(existsSync(PROSE_CSS_PATH), `Missing ${PROSE_CSS_PATH}`);

  // 1. Raw tokens.css
  copyFileSync(TOKENS_CSS_PATH, join(DIST_DIR, 'tokens.css'));

  // 1b. Optional Markdown prose + highlight.js stylesheet
  copyFileSync(PROSE_CSS_PATH, join(DIST_DIR, 'prose.css'));

  // 2. Self-hosted fonts.css + copied .woff2 files
  const themeSource = readFileSync(THEME_CSS_PATH, 'utf8');
  const fontFaceBlocks = themeSource.match(FONT_FACE_RE) ?? [];
  assert.ok(
    fontFaceBlocks.length > 0,
    `Expected @font-face declarations in ${THEME_CSS_PATH}`,
  );

  mkdirSync(FONTS_DIST_DIR, { recursive: true });
  const referencedFonts = new Set();
  const fontsCss = `${fontFaceBlocks
    .map((block) =>
      block.replace(FONT_URL_RE, (_match, quote, fontFile) => {
        referencedFonts.add(fontFile);
        return `url(${quote}./fonts/${fontFile}${quote})`;
      }),
    )
    .join('\n\n')}\n`;

  assert.ok(
    referencedFonts.size > 0,
    `Expected font asset URLs in @font-face blocks from ${THEME_CSS_PATH}`,
  );
  for (const fontFile of referencedFonts) {
    const srcFont = join(FONTS_SRC_DIR, fontFile);
    assert.ok(existsSync(srcFont), `Missing referenced font file: ${srcFont}`);
    copyFileSync(srcFont, join(FONTS_DIST_DIR, fontFile));
  }
  assert.ok(existsSync(FONT_LICENSE_PATH), `Missing Geist font license: ${FONT_LICENSE_PATH}`);
  copyFileSync(FONT_LICENSE_PATH, join(FONTS_DIST_DIR, 'OFL.txt'));
  writeFileSync(join(DIST_DIR, 'fonts.css'), fontsCss, 'utf8');

  // 3. Raw Tailwind v4 bridge theme.css (no @font-face, no @layer base body resets)
  assert.ok(
    TOKENS_IMPORT_RE.test(themeSource),
    `Expected @import "@aerial-theme/aerial-tokens.css"; in ${THEME_CSS_PATH}`,
  );
  const rawThemeBridge = [
    stripBalancedAtBlock(
      themeSource.replace(FONT_FACE_RE, '').replace(TOKENS_IMPORT_RE, '@import "./tokens.css";'),
      /@layer\s+base\s*\{/,
    )
      .replace(/\n{3,}/g, '\n\n')
      .trim(),
    '@source "./components";\n@source "./lib";',
  ].join('\n\n');
  assert.ok(rawThemeBridge.includes('@import "./tokens.css";'), 'theme.css must import ./tokens.css');
  assert.ok(rawThemeBridge.includes('--color-*: initial;'), 'theme.css must reset --color-* namespace');
  assert.ok(rawThemeBridge.includes('--font-*: initial;'), 'theme.css must reset --font-* namespace');
  assert.ok(rawThemeBridge.includes('@custom-variant dark'), 'theme.css must include @custom-variant dark');
  assert.ok(rawThemeBridge.includes('@theme inline'), 'theme.css must include @theme inline');
  assert.ok(rawThemeBridge.includes('@source "./components";') && rawThemeBridge.includes('@source "./lib";'), 'theme.css must register @source directives for built modules');
  assert.ok(rawThemeBridge.includes('.safe-pb') && rawThemeBridge.includes('.safe-pt'), 'theme.css must include .safe-pb and .safe-pt utilities');
  assert.ok(!rawThemeBridge.includes('@font-face'), 'theme.css must not include @font-face declarations');
  assert.ok(!/@layer\s+base/.test(rawThemeBridge), 'theme.css must not include @layer base resets');
  writeFileSync(join(DIST_DIR, 'theme.css'), `${rawThemeBridge}\n`, 'utf8');

  // 4. Compiled font-free styles.css (tokens + Tailwind v4 utilities used by components, no unconditional body ambient backdrop)
  const strippedTheme = themeSource
    .replace(FONT_FACE_RE, '')
    .replace(BODY_AMBIENT_RULE_RE, '')
    .replace(
      TOKENS_IMPORT_RE,
      [
        '@import "tailwindcss" source(none);',
        '@import "@aerial-theme/aerial-tokens.css";',
        '@source "../../src/components";',
        '@source "../../src/lib/styles";',
        '@source not "../../src/components/**/*.test.{ts,tsx}";',
        '@source not "../../src/components/**/*.stories.{ts,tsx}";',
      ].join('\n'),
    );

  const tmpOutDir = join(TMP_CSS_DIR, 'out');
  const entryCssPath = join(TMP_CSS_DIR, 'styles.css');
  mkdirSync(TMP_CSS_DIR, { recursive: true });
  try {
    writeFileSync(entryCssPath, strippedTheme, 'utf8');
    await viteBuild({
      configFile: false,
      root: UI_DIR,
      logLevel: 'warn',
      plugins: [tailwindcss()],
      resolve: {
        alias: { '@aerial-theme': THEME_DIR },
      },
      build: {
        outDir: tmpOutDir,
        emptyOutDir: true,
        cssCodeSplit: true,
        cssMinify: true,
        rolldownOptions: {
          input: entryCssPath,
        },
      },
    });

    const compiledPath = findCssAsset(tmpOutDir);
    assert.ok(compiledPath, `Vite did not emit a compiled CSS file in ${tmpOutDir}`);
    const compiledCss = readFileSync(compiledPath, 'utf8');
    assert.ok(
      compiledCss.includes('--ae-canvas'),
      'Compiled styles.css is missing --ae-canvas token',
    );
    assert.ok(
      !compiledCss.includes('@font-face'),
      'Compiled styles.css must not contain @font-face declarations',
    );
    assert.ok(
      compiledCss.includes('.ae-ambient-backdrop'),
      'Compiled styles.css must include opt-in .ae-ambient-backdrop utility',
    );
    assert.ok(
      !/body(?::not\(\[data-ambient=[^\]]+\]\))?\{[^}]*background-image:var\(--ae-ambient-backdrop\)/.test(
        compiledCss,
      ),
      'Compiled styles.css must not inject ambient backdrop on body',
    );
    writeFileSync(join(DIST_DIR, 'styles.css'), compiledCss, 'utf8');
  } finally {
    rmSync(TMP_CSS_DIR, { recursive: true, force: true });
  }
}

function extractCssVarDefinitions(css) {
  const cleaned = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const vars = new Set();
  for (const match of cleaned.matchAll(/(?:^|[^a-zA-Z0-9_-])(--[a-zA-Z0-9_-]+)\s*:/g)) {
    if (match[1]) vars.add(match[1]);
  }
  return [...vars].sort();
}

function extractBuiltInIconNames(iconSource) {
  const blockMatch = /const\s+PATHS\s*=\s*\{([\s\S]*?)\}\s*as\s+const/.exec(iconSource);
  assert.ok(blockMatch?.[1], `Could not locate PATHS object in ${ICON_TSX_PATH}`);
  const body = blockMatch[1].replace(/\/\/.*$/gm, '');
  const names = new Set();
  for (const match of body.matchAll(/^\s*(?:'([^']+)'|"([^"]+)"|([a-zA-Z0-9_-]+))\s*:/gm)) {
    const key = match[1] ?? match[2] ?? match[3];
    if (key) names.add(key);
  }
  return [...names].sort();
}

function collectLintMetadata() {
  assert.ok(existsSync(TOKENS_CSS_PATH), `Missing ${TOKENS_CSS_PATH}`);
  assert.ok(existsSync(THEME_CSS_PATH), `Missing ${THEME_CSS_PATH}`);
  assert.ok(existsSync(ICON_TSX_PATH), `Missing ${ICON_TSX_PATH}`);
  const exportedCssVars = [
    ...new Set([
      ...extractCssVarDefinitions(readFileSync(TOKENS_CSS_PATH, 'utf8')),
      ...extractCssVarDefinitions(readFileSync(THEME_CSS_PATH, 'utf8')),
    ]),
  ].sort();
  assert.ok(exportedCssVars.includes('--ae-canvas'), 'Missing --ae-canvas in exported CSS vars');
  assert.ok(exportedCssVars.includes('--font-sans'), 'Missing --font-sans in exported CSS vars');
  assert.ok(exportedCssVars.includes('--ease-out'), 'Missing --ease-out in exported CSS vars');
  assert.ok(
    exportedCssVars.includes('--default-transition-duration'),
    'Missing --default-transition-duration in exported CSS vars',
  );
  const builtInIconNames = extractBuiltInIconNames(readFileSync(ICON_TSX_PATH, 'utf8'));
  assert.ok(builtInIconNames.length >= 50, `Expected >= 50 built-in icon names, got ${builtInIconNames.length}`);
  assert.ok(builtInIconNames.includes('volume-x'), 'Missing volume-x in built-in icon names');
  return { exportedCssVars, builtInIconNames };
}

async function buildLintCli(outDir = CLI_DIST_DIR) {
  assert.ok(existsSync(LINT_CLI_ENTRY), `Missing ${LINT_CLI_ENTRY}`);
  assert.ok(existsSync(LINT_GO_GUARD_SRC), `Missing ${LINT_GO_GUARD_SRC}`);
  const { exportedCssVars, builtInIconNames } = collectLintMetadata();
  mkdirSync(outDir, { recursive: true });
  await viteBuild({
    configFile: false,
    root: UI_DIR,
    logLevel: 'warn',
    define: {
      __AERIAL_UI_EXPORTED_CSS_VARS__: JSON.stringify(exportedCssVars),
      __AERIAL_UI_ICON_NAMES__: JSON.stringify(builtInIconNames),
    },
    build: {
      outDir,
      emptyOutDir: true,
      target: 'node22',
      minify: false,
      sourcemap: false,
      lib: {
        entry: LINT_CLI_ENTRY,
        formats: ['es'],
        fileName: () => 'lint.mjs',
      },
      rolldownOptions: {
        external: (id) =>
          id.startsWith('node:') ||
          id === 'typescript' ||
          id === 'typescript/sync' ||
          id === 'typescript/ast',
      },
    },
  });
  const cliOut = join(outDir, 'lint.mjs');
  const bundled = readFileSync(cliOut, 'utf8');
  const withShebang = bundled.startsWith('#!') ? bundled : `#!/usr/bin/env node\n${bundled}`;
  writeFileSync(cliOut, withShebang, 'utf8');
  chmodSync(cliOut, 0o755);
  copyFileSync(LINT_GO_GUARD_SRC, join(outDir, 'go_ast_guard.go'));
}

function writePublishedManifest(version) {
  const sourcePkg = JSON.parse(readFileSync(join(UI_DIR, 'package.json'), 'utf8'));
  const dependencies = {};
  for (const dep of RUNTIME_DEP_KEYS) {
    const depVersion = sourcePkg.dependencies?.[dep];
    assert.equal(
      typeof depVersion,
      'string',
      `Missing expected runtime dependency "${dep}" in web/ui/package.json`,
    );
    dependencies[dep] = depVersion;
  }

  const publishedPkg = {
    name: PUBLISHED_PACKAGE_NAME,
    version,
    license: 'Apache-2.0 AND OFL-1.1',
    type: 'module',
    sideEffects: ['*.css'],
    files: ['dist', 'README.md', 'LICENSE'],
    bin: {
      'aerial-ui-lint': './dist/cli/lint.mjs',
    },
    exports: buildPublishedExports(),
    peerDependencies: {
      react: '^19.0.0',
      'react-dom': '^19.0.0',
      typescript: '>=5.0.0',
    },
    peerDependenciesMeta: {
      typescript: {
        optional: true,
      },
    },
    dependencies,
    publishConfig: {
      access: 'public',
      provenance: true,
    },
    repository: {
      type: 'git',
      url: 'https://github.com/azylman/aerial.git',
      directory: 'web/ui',
    },
  };

  writeFileSync(
    join(DIST_PKG_DIR, 'package.json'),
    `${JSON.stringify(publishedPkg, null, 2)}\n`,
    'utf8',
  );

  const readmePath = join(UI_DIR, 'README.md');
  if (existsSync(readmePath)) {
    copyFileSync(readmePath, join(DIST_PKG_DIR, 'README.md'));
  } else {
    writeFileSync(join(DIST_PKG_DIR, 'README.md'), GENERATED_README, 'utf8');
  }

  assert.ok(existsSync(ROOT_LICENSE_PATH), `Missing repository license: ${ROOT_LICENSE_PATH}`);
  copyFileSync(ROOT_LICENSE_PATH, join(DIST_PKG_DIR, 'LICENSE'));
}

async function main() {
  const cliOnlyIdx = process.argv.indexOf('--cli-only');
  if (cliOnlyIdx !== -1) {
    const outArg = process.argv[cliOnlyIdx + 1];
    const targetDir = outArg ? resolve(process.cwd(), outArg) : join(UI_DIR, 'lint-cli-dist');
    await buildLintCli(targetDir);
    console.log(`Built aerial-ui-lint CLI into ${targetDir}`);
    return;
  }
  const version = resolvePackageVersion(process.env.AERIAL_UI_VERSION);
  rmSync(DIST_PKG_DIR, { recursive: true, force: true });
  mkdirSync(DIST_DIR, { recursive: true });

  await viteBuild({
    configFile: join(UI_DIR, 'vite.lib.config.ts'),
  });
  runTscDeclarations();
  await buildLintCli();
  await emitCssEntrypoints();
  writePublishedManifest(version);

  console.log(`Built ${PUBLISHED_PACKAGE_NAME}@${version} into ${DIST_PKG_DIR}`);
}

await main();
