const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const REPO_ROOT = path.resolve(__dirname, '..');
const SCRIPT_SRC = path.join(__dirname, 'check-legacy-css.sh');
const APPS = [
  'services/console/ui',
  'services/setup-wizard/ui',
  'services/preview/ui',
  'services/docs-service/ui',
  'apps/desktop/frontend',
  'web/site',
  'web/ui/oauth',
];

function createFixture(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'check-legacy-css-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.mkdirSync(path.join(dir, 'scripts'), { recursive: true });
  const scriptDst = path.join(dir, 'scripts', 'check-legacy-css.sh');
  fs.copyFileSync(SCRIPT_SRC, scriptDst);
  fs.chmodSync(scriptDst, 0o755);
  fs.writeFileSync(
    path.join(dir, '.aerial-ui-lint.json'),
    JSON.stringify({
      tokenDirs: ['web/theme', 'web/ui/src/styles'],
      goExemptions: [
        {
          file: 'pkg/oauthpage/page.go',
          line: '<style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>',
        },
      ],
    }),
  );
  for (const app of APPS) {
    fs.mkdirSync(path.join(dir, app, 'src'), { recursive: true });
    fs.writeFileSync(path.join(dir, app, 'src', 'index.css'), '@import "tailwindcss";\n');
    fs.writeFileSync(
      path.join(dir, app, 'index.html'),
      '<!doctype html><html><head><meta name="theme-color" content="#171324"><style>:root { color-scheme: dark; background: #171324; }</style></head><body></body></html>\n',
    );
  }
  return { dir, scriptDst };
}

function resolveLintBin() {
  if (process.env.AERIAL_UI_LINT_BIN) return process.env.AERIAL_UI_LINT_BIN;
  const distPkgCli = path.join(REPO_ROOT, 'web/ui/dist-pkg/dist/cli/lint.mjs');
  if (fs.existsSync(distPkgCli)) return distPkgCli;
  const bazelBin = path.join(REPO_ROOT, 'bazel-bin/web/ui/aerial_ui_lint_/aerial_ui_lint');
  if (fs.existsSync(bazelBin)) return bazelBin;
  return undefined;
}

function runGuard(scriptDst, lintBin) {
  const env = { ...process.env };
  if (lintBin) env.AERIAL_UI_LINT_BIN = lintBin;
  return spawnSync(scriptDst, [], { encoding: 'utf8', env });
}

test('passes on valid tokens, canonical FOUC style, layout styles, and Go exemption', (t) => {
  const lintBin = resolveLintBin();
  if (!lintBin) {
    t.skip('aerial-ui-lint binary not pre-built (run via Bazel //scripts:check_legacy_css_test)');
    return;
  }
  const { dir, scriptDst } = createFixture(t);
  fs.writeFileSync(
    path.join(dir, 'services/console/ui/src/Valid.tsx'),
    'export const V = ({ w }: { w: number }) => <div className="bg-surface text-ink rounded-xl rounded-[inherit]" style={{ width: w }} />;\n',
  );
  fs.mkdirSync(path.join(dir, 'pkg/oauthpage'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'go.mod'), 'module example.com/test\n\ngo 1.24\n');
  fs.writeFileSync(
    path.join(dir, 'pkg/oauthpage/page.go'),
    'package oauthpage\nconst p = `\n  <style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>\n`\n',
  );
  const res = runGuard(scriptDst, lintBin);
  assert.equal(res.status, 0, res.stderr);
});

test('fails on CSS, HTML, TSX AST, and Go AST violations', (t) => {
  const lintBin = resolveLintBin();
  if (!lintBin) {
    t.skip('aerial-ui-lint binary not pre-built (run via Bazel //scripts:check_legacy_css_test)');
    return;
  }
  const { dir, scriptDst } = createFixture(t);
  fs.writeFileSync(
    path.join(dir, 'services/console/ui/src/index.css'),
    '@import "tailwindcss";\n.bad { color: #ff0000; }\n',
  );
  fs.writeFileSync(
    path.join(dir, 'web/site/index.html'),
    '<!doctype html><html><head><meta name="theme-color" content="#010203"></head><body></body></html>\n',
  );
  fs.writeFileSync(
    path.join(dir, 'services/console/ui/src/Bad.tsx'),
    'const s = { backgroundColor: "red" };\nexport const B = () => <div className="bg-emerald-400" style={s} />;\n',
  );
  fs.mkdirSync(path.join(dir, 'services/demo'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'go.mod'), 'module example.com/test\n\ngo 1.24\n');
  fs.writeFileSync(
    path.join(dir, 'services/demo/bad.go'),
    'package demo\nconst h = `<div style="color:red"></div>`\n',
  );
  const res = runGuard(scriptDst, lintBin);
  assert.equal(res.status, 1);
  assert.match(res.stderr, /#ff0000/);
  assert.match(res.stderr, /#010203/);
  assert.match(res.stderr, /backgroundColor/);
  assert.match(res.stderr, /bg-emerald-400/);
  assert.match(res.stderr, /inline HTML style attribute/);
});

test('legacy AWK scripts have been removed', () => {
  for (const name of ['check-css-guard.awk', 'check-html-guard.awk', 'check-tsx-style-guard.awk']) {
    assert.equal(fs.existsSync(path.join(__dirname, 'lib', name)), false, `${name} should be deleted`);
  }
});
