const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const SCRIPT_SRC = path.join(__dirname, 'check-legacy-css.sh');
const APPS = [
  'services/console/ui',
  'services/setup-wizard/ui',
  'services/preview/ui',
  'services/docs-service/ui',
  'apps/desktop/frontend',
  'web/site',
];

function createFixture(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'check-legacy-css-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.mkdirSync(path.join(dir, 'scripts', 'lib'), { recursive: true });
  const scriptDst = path.join(dir, 'scripts', 'check-legacy-css.sh');
  fs.copyFileSync(SCRIPT_SRC, scriptDst);
  fs.chmodSync(scriptDst, 0o755);
  for (const lib of ['check-css-guard.awk', 'check-html-guard.awk', 'check-tsx-style-guard.awk']) {
    fs.copyFileSync(path.join(__dirname, 'lib', lib), path.join(dir, 'scripts', 'lib', lib));
  }
  for (const app of APPS) {
    fs.mkdirSync(path.join(dir, app, 'src'), { recursive: true });
    fs.writeFileSync(path.join(dir, app, 'src', 'index.css'), '@import "tailwindcss";\n');
    fs.writeFileSync(
      path.join(dir, app, 'index.html'),
      '<!doctype html><html><head><style>:root { color-scheme: dark; background: #171324; }</style></head><body></body></html>\n',
    );
  }
  return { dir, scriptDst };
}

function runGuard(scriptDst) {
  return spawnSync(scriptDst, [], { encoding: 'utf8' });
}

test('passes on valid layout, token references, keyframes, and anti-FOUC style', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const css = [
    '@import "tailwindcss";',
    '@import "@aerial/ui/styles/theme.css";',
    '',
    '#root {',
    '  isolation: isolate;',
    '}',
    '',
    '/* Comments mentioning --ae-bad: 1, #ff0000, rgb(1, 2, 3), !important, .ae-foo, --bg-base are ignored */',
    '@keyframes ae-indeterminate-slide {',
    '  0% { transform: translateX(-100%); }',
    '  100% { transform: translateX(100%); }',
    '}',
    '',
    '@layer base {',
    '  body {',
    '    background-color: rgb(var(--ae-canvas-rgb) / 0.84);',
    '    color: var(--ae-ink);',
    '    border-color: rgba(var(--ae-accent-rgb), 0.45);',
    '    content: "#ff0000 rgb(0,0,0) !important";',
    '  }',
    '}',
    '',
    '/* <!-- commented link ignored in HTML below --> */',
  ].join('\n');
  fs.writeFileSync(path.join(dir, 'services/console/ui/src/index.css'), `${css}\n`);
  fs.writeFileSync(
    path.join(dir, 'services/console/ui/index.html'),
    [
      '<!doctype html>',
      '<html><head>',
      '<style>:root { color-scheme: dark; background: #171324; }</style>',
      '<!-- <link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Geist"> -->',
      '<link rel="icon" type="image/svg+xml" href="./favicon.svg">',
      '</head><body></body></html>',
    ].join('\n'),
  );

  const res = runGuard(scriptDst);
  assert.equal(res.status, 0, res.stderr);
});

test('fails with file:line on --ae-* custom property declarations', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/setup-wizard/ui/src/index.css';
  fs.writeFileSync(
    path.join(dir, rel),
    ['@import "tailwindcss";', ':root {', '  --ae-custom-token: var(--ae-ink);', '}'].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:3:.*--ae-custom-token:`));
});

test('fails with file:line on .ae-* selectors', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/preview/ui/src/index.css';
  fs.writeFileSync(
    path.join(dir, rel),
    ['@import "tailwindcss";', '.wrapper .ae-card {', '  color: var(--ae-ink);', '}'].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:2:.*\\.ae-card`));
});

test('fails with file:line on hardcoded hex, rgb, rgba, hsl, and hsla literals', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/docs-service/ui/src/index.css';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      '@import "tailwindcss";',
      '.a {',
      '  color: #abc;',
      '  background: #171324;',
      '  border-color: rgb(255, 0, 128);',
      '  outline-color: rgba(10, 20, 30, 0.5);',
      '  fill: hsl(200, 50%, 50%);',
      '  stroke: hsla(200, 50%, 50%, 0.25);',
      '}',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:3:.*#abc`));
  assert.match(res.stderr, new RegExp(`${rel}:4:.*#171324`));
  assert.match(res.stderr, new RegExp(`${rel}:5:.*rgb\\(255`));
  assert.match(res.stderr, new RegExp(`${rel}:6:.*rgba\\(10`));
  assert.match(res.stderr, new RegExp(`${rel}:7:.*hsl\\(200`));
  assert.match(res.stderr, new RegExp(`${rel}:8:.*hsla\\(200`));
});

test('fails unconditionally on !important including inside prefers-reduced-motion media queries', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'web/site/src/index.css';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      '@import "tailwindcss";',
      '.a { color: var(--ae-ink) !important; }',
      '@media not (prefers-reduced-motion: reduce) {',
      '  .b { animation: none !important; }',
      '}',
      '@media (prefers-reduced-motion: reduce), screen {',
      '  .c { transition: none !important; }',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  .d { animation: none !important; }',
      '}',
      '.e { opacity: 1 !IMPORTANT; }',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:2:.*!important`));
  assert.match(res.stderr, new RegExp(`${rel}:4:.*!important`));
  assert.match(res.stderr, new RegExp(`${rel}:7:.*!important`));
  assert.match(res.stderr, new RegExp(`${rel}:10:.*!important`));
  assert.match(res.stderr, new RegExp(`${rel}:12:.*!important`));
});

test('fails with file:line on legacy Console aliases and classes', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/console/ui/src/index.css';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      '@import "tailwindcss";',
      '.ok-wrapper {',
      '  background: var(--bg-base);',
      '  color: var(--accent-primary);',
      '  border-color: var(--text-primary);',
      '}',
      '.cyber-input { width: 100%; }',
      '.cat-pill { display: inline-flex; }',
      '.summary-card { padding: 1rem; }',
      '.cat-pillar { margin: 0; }',
      '.cyber-input.cat-pill { color: inherit; }',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:3:.*--bg-base`));
  assert.match(res.stderr, new RegExp(`${rel}:4:.*--accent-primary`));
  assert.match(res.stderr, new RegExp(`${rel}:5:.*--text-primary`));
  assert.match(res.stderr, new RegExp(`${rel}:7:.*\\.cyber-input`));
  assert.match(res.stderr, new RegExp(`${rel}:8:.*\\.cat-pill`));
  assert.match(res.stderr, new RegExp(`${rel}:9:.*\\.summary-card`));
  assert.doesNotMatch(res.stderr, new RegExp(`${rel}:10:`));
  assert.match(res.stderr, new RegExp(`${rel}:11:.*\\.cyber-input`));
  assert.match(res.stderr, new RegExp(`${rel}:11:.*\\.cat-pill`));
});

test('validates @apply statements for colors, legacy names, and importance', (t) => {
  const passFixture = createFixture(t);
  fs.writeFileSync(
    path.join(passFixture.dir, 'services/console/ui/src/index.css'),
    [
      '@import "tailwindcss";',
      '.valid {',
      '  @apply flex items-center text-[var(--ae-ink)] bg-[rgb(var(--ae-canvas-rgb)/0.84)] cat-pillar;',
      '}',
    ].join('\n'),
  );
  const passRes = runGuard(passFixture.scriptDst);
  assert.equal(passRes.status, 0, passRes.stderr);

  const failFixture = createFixture(t);
  const rel = 'services/console/ui/src/index.css';
  fs.writeFileSync(
    path.join(failFixture.dir, rel),
    [
      '@import "tailwindcss";',
      '.bad {',
      '  @apply bg-[#ff0000];',
      '  @apply text-[rgb(255,0,0)];',
      '  @apply border-[var(--bg-base)];',
      '  @apply cat-pill hover:cyber-input summary-card;',
      '  @apply flex !important;',
      '  @apply block! hover:!inline;',
      '  @apply shadow-[0_0_0_1px_#ff0000];',
      '  @apply shadow-[0_1px_2px_rgb(0_0_0/0.5)];',
      '  @apply bg-[linear-gradient(#fff_0%,#000_100%)];',
      '  @apply bg-(--ae-canvas)! !-mt-2;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  .calm {',
      '    @apply animate-none! !transition-none;',
      '  }',
      '}',
    ].join('\n'),
  );
  const failRes = runGuard(failFixture.scriptDst);
  assert.equal(failRes.status, 1);
  assert.match(failRes.stderr, new RegExp(`${rel}:3:.*#ff0000`));
  assert.match(failRes.stderr, new RegExp(`${rel}:4:.*rgb\\(255,0,0\\)`));
  assert.match(failRes.stderr, new RegExp(`${rel}:5:.*--bg-base`));
  assert.match(failRes.stderr, new RegExp(`${rel}:6:.*cat-pill`));
  assert.match(failRes.stderr, new RegExp(`${rel}:6:.*cyber-input`));
  assert.match(failRes.stderr, new RegExp(`${rel}:6:.*summary-card`));
  assert.match(failRes.stderr, new RegExp(`${rel}:7:.*!important`));
  assert.match(failRes.stderr, new RegExp(`${rel}:8:.*block!`));
  assert.match(failRes.stderr, new RegExp(`${rel}:8:.*hover:!inline`));
  assert.match(failRes.stderr, new RegExp(`${rel}:9:.*#ff0000`));
  assert.match(failRes.stderr, new RegExp(`${rel}:10:.*rgb\\(0 0 0/0\\.5\\)`));
  assert.match(failRes.stderr, new RegExp(`${rel}:11:.*#fff`));
  assert.match(failRes.stderr, new RegExp(`${rel}:11:.*#000`));
  assert.match(failRes.stderr, new RegExp(`${rel}:12:.*bg-\\(--ae-canvas\\)!`));
  assert.match(failRes.stderr, new RegExp(`${rel}:12:.*!-mt-2`));
  assert.match(failRes.stderr, new RegExp(`${rel}:16:.*animate-none!`));
  assert.match(failRes.stderr, new RegExp(`${rel}:16:.*!transition-none`));
});

test('fails with file:line on external fonts.googleapis.com <link> tags in app index.html', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'web/site/index.html';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      '<!doctype html>',
      '<html>',
      '<head>',
      '  <link',
      '    rel="stylesheet"',
      '    href="https://fonts.googleapis.com/css2?family=Inter:wght@400;600&display=swap"',
      '  >',
      '</head>',
      '<body></body>',
      '</html>',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:6:.*fonts\\.googleapis\\.com`));
});

test('allows canonical Tailwind radii, rounded-[inherit], and layout arbitrary brackets', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/console/ui/src/ValidRadii.tsx';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      'export const ValidRadii = () => (',
      '  <div className="rounded-lg rounded-3xl rounded-[inherit] rounded-t-[inherit] min-h-[44px] grid-cols-[1fr_auto]" />',
      ');',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 0, res.stderr);
});

test('fails with file:line on arbitrary rounded-[...] utilities including var(--ae-radius-*) in app TSX', (t) => {
  const { dir, scriptDst } = createFixture(t);
  const rel = 'services/console/ui/src/BadRadii.tsx';
  fs.writeFileSync(
    path.join(dir, rel),
    [
      'export const BadRadii = () => (',
      '  <div className="rounded-[3px] lg:rounded-[10px]">',
      '    <span className="rounded-t-[0.625rem]" />',
      '    <span className="rounded-[var(--ae-radius-xl)]" />',
      '  </div>',
      ');',
    ].join('\n'),
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, new RegExp(`${rel}:2:.*rounded-\\[3px\\]`));
  assert.match(res.stderr, new RegExp(`${rel}:2:.*rounded-\\[10px\\]`));
  assert.match(res.stderr, new RegExp(`${rel}:3:.*rounded-t-\\[0\\.625rem\\]`));
  assert.match(res.stderr, new RegExp(`${rel}:4:.*rounded-\\[var\\(--ae-radius-xl\\)\\]`));
});

test('enforces strict theme-color allowlist, forbids .storybook CSS, and scans web/ui and palette/DOM style rules', (t) => {
  const { dir, scriptDst } = createFixture(t);
  fs.mkdirSync(path.join(dir, 'services/console/ui/.storybook'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'services/console/ui/.storybook/preview.css'), 'a{}\n');
  fs.writeFileSync(
    path.join(dir, 'web/site/index.html'),
    '<!doctype html><html><head><meta name="theme-color" content="#010203"></head><body></body></html>\n',
  );
  fs.mkdirSync(path.join(dir, 'web/ui/src/components'), { recursive: true });
  fs.writeFileSync(
    path.join(dir, 'web/ui/src/components/BadUi.tsx'),
    [
      'export const BadUi = (el: HTMLElement) => {',
      '  el.style.backgroundColor = "red";',
      '  return <div className="rounded-[26px] bg-emerald-400 text-[var(--color-pink-700)]" />;',
      '};',
    ].join('\n'),
  );
  fs.mkdirSync(path.join(dir, 'apps/demo'), { recursive: true });
  fs.writeFileSync(
    path.join(dir, 'apps/demo/bad.go'),
    'package demo\nconst h = `<div style="color:red"></div>`\n',
  );
  const res = runGuard(scriptDst);
  assert.equal(res.status, 1);
  assert.match(res.stderr, /Extra CSS files under \.storybook\//);
  assert.match(res.stderr, /web\/site\/index\.html:1:.*#010203/);
  assert.match(res.stderr, /web\/ui\/src\/components\/BadUi\.tsx:2:.*style\.backgroundColor/);
  assert.match(res.stderr, /web\/ui\/src\/components\/BadUi\.tsx:3:.*rounded-\[26px\]/);
  assert.match(res.stderr, /web\/ui\/src\/components\/BadUi\.tsx:3:.*bg-emerald-400/);
  assert.match(res.stderr, /web\/ui\/src\/components\/BadUi\.tsx:3:.*--color-pink-700/);
  assert.match(res.stderr, /apps\/demo\/bad\.go:2:.*inline HTML style attribute/);
});
