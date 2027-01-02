// @vitest-environment node
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { isAerialUiPackageRepo, parseCliArgs, runLint } from './cli';

const tempDirs: string[] = [];

function makeRepo(): string {
  const dir = mkdtempSync(join(tmpdir(), 'aerial-ui-lint-test-'));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  while (tempDirs.length > 0) {
    rmSync(tempDirs.pop()!, { recursive: true, force: true });
  }
});

describe('parseCliArgs', () => {
  it('parses root, config, repeatable dist/include, strict-primitives, skip-go, and help', () => {
    expect(
      parseCliArgs([
        '--root',
        '/a',
        '--config',
        'c.json',
        '--dist',
        'd1',
        '--dist',
        'd2',
        '--include',
        'app-a',
        '--include',
        'app-b',
        '--strict-primitives',
        '--skip-go',
      ]),
    ).toEqual({
      root: '/a',
      configPath: 'c.json',
      distPaths: ['d1', 'd2'],
      includePaths: ['app-a', 'app-b'],
      skipGo: true,
      strictPrimitives: true,
      help: false,
    });
    expect(parseCliArgs(['--help']).help).toBe(true);
  });

  it('rejects missing flag values and unknown flags', () => {
    expect(() => parseCliArgs(['--root'])).toThrow('--root requires');
    expect(() => parseCliArgs(['--config'])).toThrow('--config requires');
    expect(() => parseCliArgs(['--dist'])).toThrow('--dist requires');
    expect(() => parseCliArgs(['--include'])).toThrow('--include requires');
    expect(() => parseCliArgs(['--bogus'])).toThrow('Unknown flag');
  });
});

describe('runLint', () => {
  it('prints usage with --help', async () => {
    const out: string[] = [];
    const res = await runLint(['--help'], { stdout: (m) => out.push(m), stderr: () => {} });
    expect(res.exitCode).toBe(0);
    expect(out.join('\n')).toContain('Usage: aerial-ui-lint');
  });

  it('passes clean auto-discovered repo including compiled --dist CSS and token dirs', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'app/src/tokens'), { recursive: true });
    mkdirSync(join(root, 'app/dist'), { recursive: true });
    mkdirSync(join(root, 'coverage'), { recursive: true });
    mkdirSync(join(root, 'node_modules/pkg'), { recursive: true });
    mkdirSync(join(root, 'deploy/examples'), { recursive: true });

    writeFileSync(join(root, '.aerial-ui-lint.json'), JSON.stringify({ tokenDirs: ['app/src/tokens'] }));
    writeFileSync(join(root, 'app/src/tokens/tokens.css'), ':root { --ae-canvas: #181825; }\n');
    writeFileSync(join(root, 'app/src/index.css'), '@import "tailwindcss";\n@layer components { .a { color: var(--ae-ink); } }\n');
    writeFileSync(join(root, 'app/index.html'), '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n');
    writeFileSync(join(root, 'app/src/App.tsx'), 'export const App = () => <div className="bg-surface text-ink" />;\n');
    writeFileSync(join(root, 'app/src/App.test.tsx'), 'export const t = <div className="bg-[#ff0000]" />;\n');
    writeFileSync(join(root, 'app/dist/app.css'), ':root{--ae-canvas:#181825}.btn{color:var(--ae-ink)}\n');
    writeFileSync(join(root, 'coverage/index.html'), '<html><head><style>body{color:red}</style></head></html>\n');
    writeFileSync(join(root, 'node_modules/pkg/bad.tsx'), 'export const Bad = () => <div className="bg-[#ff0000]" />;\n');
    writeFileSync(join(root, 'deploy/examples/bad.tsx'), 'export const x = <div className="bg-[#ff0000]" />;\n');

    const errors: string[] = [];
    const res = await runLint(['--root', root, '--dist', 'app/dist', '--dist', 'app/dist/app.css'], {
      stderr: (m) => errors.push(m),
    });
    expect(res.exitCode).toBe(0);
    expect(errors).toEqual([]);
  });

  it('catches extra CSS, storybook CSS, multiple entrypoints, HTML/CSS/TSX violations, and dist CSS violations', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'app/src'), { recursive: true });
    mkdirSync(join(root, 'app/.storybook'), { recursive: true });
    mkdirSync(join(root, 'out'), { recursive: true });

    writeFileSync(join(root, 'app/index.html'), '<!doctype html><html><head><meta name="color-scheme" content="dark light"><meta name="theme-color" content="#010203"></head><body></body></html>\n');
    writeFileSync(join(root, 'app/src/index.css'), '@import "tailwindcss";\n.x { color: #ff0000; }\n');
    writeFileSync(join(root, 'app/src/styles.css'), '@import "tailwindcss";\n');
    writeFileSync(join(root, 'app/src/extra.css'), '.e {}\n');
    writeFileSync(join(root, 'app/.storybook/preview.css'), '.sb {}\n');
    writeFileSync(join(root, 'app/src/Bad.tsx'), 'export const B = () => <div style={{ color: "red" }} />;\n');
    writeFileSync(join(root, 'out/bundle.css'), '.b { color: #123456; }\n');

    const errors: string[] = [];
    const res = await runLint(['--root', root, '--dist', 'out'], {
      stderr: (m) => errors.push(m),
    });
    expect(res.exitCode).toBe(1);
    const rules = new Set(res.violations.map((v) => v.rule));
    expect(rules.has('css-multiple-entrypoints')).toBe(true);
    expect(rules.has('css-extra-file')).toBe(true);
    expect(rules.has('css-storybook-file')).toBe(true);
    expect(rules.has('css-color-literal')).toBe(true);
    expect(rules.has('html-theme-color')).toBe(true);
    expect(rules.has('tsx-inline-style-prop')).toBe(true);
    expect(rules.has('dist-css-color-literal')).toBe(true);
    expect(errors.length).toBe(res.violations.length);
  });

  it('invokes go_ast_guard.go when go.mod exists and respects goExemptions', async () => {
    const root = makeRepo();
    writeFileSync(join(root, 'go.mod'), 'module example.com/demo\n\ngo 1.24\n');
    mkdirSync(join(root, 'pkg/oauthpage'), { recursive: true });
    writeFileSync(
      join(root, '.aerial-ui-lint.json'),
      JSON.stringify({
        goExemptions: [
          {
            file: 'pkg/oauthpage/page.go',
            line: '<style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>',
          },
        ],
      }),
    );
    writeFileSync(
      join(root, 'pkg/oauthpage/page.go'),
      'package oauthpage\nconst p = `\n  <style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>\n`\n',
    );
    const cleanRes = await runLint(['--root', root], { stderr: () => {} });
    expect(cleanRes.exitCode).toBe(0);

    mkdirSync(join(root, 'services/demo'), { recursive: true });
    writeFileSync(
      join(root, 'services/demo/bad.go'),
      'package demo\nconst h = `<svg><path fill="#ff0000" /></svg>`\nconst v = `--mm-bg`\n',
    );
    const badRes = await runLint(['--root', root], { stderr: () => {} });
    expect(badRes.exitCode).toBe(1);
  }, 60_000);

  it('throws on nonexistent --dist or explicit --config path', async () => {
    const root = makeRepo();
    await expect(runLint(['--root', root, '--dist', 'missing.css'])).rejects.toThrow(
      '--dist path does not exist',
    );
    await expect(runLint(['--root', root, '--config', join(root, 'missing.json')])).rejects.toThrow(
      '--config file does not exist',
    );
  });

  it('scans non-linter src/lint and src/features/vendor directories', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'app/src/lint'), { recursive: true });
    mkdirSync(join(root, 'app/src/features/vendor'), { recursive: true });
    writeFileSync(join(root, 'app/index.html'), '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n');
    writeFileSync(join(root, 'app/src/index.css'), '@import "tailwindcss";\n');
    writeFileSync(join(root, 'app/src/lint/Panel.tsx'), 'export const P = () => <div className="bg-[#ff0000]" />;\n');
    writeFileSync(join(root, 'app/src/features/vendor/Card.tsx'), 'export const C = () => <div className="bg-[#123456]" />;\n');
    const res = await runLint(['--root', root, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.some((v) => v.file === 'app/src/lint/Panel.tsx')).toBe(true);
    expect(res.violations.some((v) => v.file === 'app/src/features/vendor/Card.tsx')).toBe(true);
  });

  it('supports root-level app, ignore rules, explicit --config, and styles.css entrypoint', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'src/lint'), { recursive: true });
    mkdirSync(join(root, 'ignored-dir'), { recursive: true });
    mkdirSync(join(root, '.storybook'), { recursive: true });
    const cfgPath = join(root, 'custom-lint.json');
    writeFileSync(
      cfgPath,
      JSON.stringify({
        ignore: ['ignored-dir', 'ignored.tsx'],
        tokenDirs: ['tokens'],
        canonicalThemeHexFiles: ['src/theme.ts'],
      }),
    );
    writeFileSync(join(root, 'index.html'), '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n');
    writeFileSync(join(root, 'src/styles.css'), '@import "tailwindcss";\n');
    writeFileSync(join(root, 'src/theme.ts'), 'export const C = "#181825";\n');
    writeFileSync(join(root, 'src/types.d.ts'), 'export type X = "#ff0000";\n');
    writeFileSync(join(root, 'src/App.stories.tsx'), 'export const S = "#ff0000";\n');
    writeFileSync(join(root, 'src/lint/go_ast_guard.go'), '// marker\n');
    writeFileSync(join(root, 'src/lint/cli.ts'), 'export const L = "#ff0000";\n');
    writeFileSync(join(root, 'vite.config.ts'), 'export const V = "#ff0000";\n');
    writeFileSync(join(root, 'ignored.tsx'), 'export const I = "#ff0000";\n');
    writeFileSync(join(root, 'ignored-dir/bad.tsx'), 'export const B = "#ff0000";\n');
    writeFileSync(join(root, 'go.mod'), 'module example.com/demo\n\ngo 1.24\n');
    const res = await runLint(['--root', root, '--config', cfgPath], { stderr: () => {} });
    expect(res.exitCode).toBe(0);
    expect(res.violations).toEqual([]);

    writeFileSync(cfgPath, '{}');
    const emptyRes = await runLint(['--root', root, '--config', cfgPath, '--skip-go'], { stderr: () => {} });
    expect(emptyRes.exitCode).toBe(1);
  }, 15_000);

  it('prints an actionable error to stderr when go cannot be spawned', async () => {
    const root = makeRepo();
    writeFileSync(join(root, 'go.mod'), 'module example.com/demo\n\ngo 1.24\n');
    const errors: string[] = [];
    const prevPath = process.env.PATH;
    process.env.PATH = '';
    try {
      const res = await runLint(['--root', root], { stderr: (m) => errors.push(m) });
      expect(res.exitCode).toBe(1);
      expect(errors.some((m) => m.includes('failed to run go AST guard'))).toBe(true);
    } finally {
      process.env.PATH = prevPath;
    }
  });

  it('only exempts web/ui/src/ when web/ui/package.json identifies @aerial/ui or @azylman/aerial-ui, while still enforcing opacity modifiers', async () => {
    const sample = `
      import { Card } from '@aerial/ui';
      export const App = () => (
        <Card className="bg-surface p-4 bg-accent/12">
          <svg><rect fill="var(--ae-surface)" /></svg>
        </Card>
      );
    `;

    // Downstream repo with frontend at web/ui/src/ (no package.json, e.g. mirrormere)
    const downstream = makeRepo();
    mkdirSync(join(downstream, 'web/ui/src'), { recursive: true });
    writeFileSync(join(downstream, 'web/ui/src/App.tsx'), sample);
    const downstreamRes = await runLint(['--root', downstream, '--skip-go'], { stderr: () => {} });
    expect(downstreamRes.exitCode).toBe(1);
    const downstreamRules = new Set(downstreamRes.violations.map((v) => v.rule));
    expect(downstreamRules.has('tsx-ui-component-override')).toBe(true);
    expect(downstreamRules.has('tsx-css-var')).toBe(true);
    expect(downstreamRules.has('tsx-color-opacity-modifier')).toBe(true);

    // Downstream repo with different package name or invalid JSON
    const otherPkg = makeRepo();
    mkdirSync(join(otherPkg, 'web/ui/src'), { recursive: true });
    writeFileSync(join(otherPkg, 'web/ui/package.json'), JSON.stringify({ name: 'mirrormere-ui' }));
    writeFileSync(join(otherPkg, 'web/ui/src/App.tsx'), sample);
    const otherRes = await runLint(['--root', otherPkg, '--skip-go'], { stderr: () => {} });
    expect(otherRes.violations.some((v) => v.rule === 'tsx-ui-component-override')).toBe(true);
    expect(otherRes.violations.some((v) => v.rule === 'tsx-css-var')).toBe(true);

    writeFileSync(join(otherPkg, 'web/ui/package.json'), '{invalid json');
    expect(isAerialUiPackageRepo(otherPkg)).toBe(false);

    // @aerial/ui and @azylman/aerial-ui repos exempt overrides & var(--*), NOT opacity modifiers
    for (const pkgName of ['@aerial/ui', '@azylman/aerial-ui']) {
      const uiRepo = makeRepo();
      mkdirSync(join(uiRepo, 'web/ui/src'), { recursive: true });
      writeFileSync(join(uiRepo, 'web/ui/package.json'), JSON.stringify({ name: pkgName }));
      writeFileSync(join(uiRepo, 'web/ui/src/Demo.tsx'), sample);
      const uiRes = await runLint(['--root', uiRepo, '--skip-go'], { stderr: () => {} });
      expect(uiRes.exitCode).toBe(1);
      const uiRules = new Set(uiRes.violations.map((v) => v.rule));
      expect(uiRules.has('tsx-ui-component-override')).toBe(false);
      expect(uiRules.has('tsx-css-var')).toBe(false);
      expect(uiRules.has('tsx-color-opacity-modifier')).toBe(true);
    }
  });

  it('supports --strict-primitives, --include, config strictPrimitives, and exact-match allowedCssSelectors', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'app-a/src'), { recursive: true });
    mkdirSync(join(root, 'app-b/src'), { recursive: true });
    mkdirSync(join(root, 'services/demo'), { recursive: true });
    writeFileSync(join(root, 'go.mod'), 'module example.com/demo\n\ngo 1.24\n');
    writeFileSync(join(root, 'services/demo/bad.go'), 'package demo\nconst v = `--mm-bg`\n');
    writeFileSync(
      join(root, '.aerial-ui-lint.json'),
      JSON.stringify({
        strictPrimitives: true,
        allowedCssSelectors: ['.allowed-exact', '.prefix-*'],
      }),
    );

    // Clean app-a under strictPrimitives + exact CSS allowlist
    writeFileSync(
      join(root, 'app-a/index.html'),
      '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n',
    );
    writeFileSync(
      join(root, 'app-a/src/index.css'),
      '@import "tailwindcss";\n.allowed-exact { display: flex; }\n',
    );
    writeFileSync(
      join(root, 'app-a/src/App.tsx'),
      'import { Button } from "@aerial/ui";\nexport const A = () => <Button>OK</Button>;\n',
    );

    // Dirty app-b under strictPrimitives
    writeFileSync(
      join(root, 'app-b/index.html'),
      '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n',
    );
    writeFileSync(
      join(root, 'app-b/src/index.css'),
      '@import "tailwindcss";\n.prefix-item { display: flex; }\n',
    );
    writeFileSync(
      join(root, 'app-b/src/App.tsx'),
      'export const B = () => <button type="button">Raw</button>;\n',
    );

    // Scoped to app-a passes and skips Go guard
    const resA = await runLint(['--root', root, '--include', './app-a/'], { stderr: () => {} });
    expect(resA.exitCode).toBe(0);
    expect(resA.violations).toEqual([]);

    // Scoped to app-b catches strict CSS and TSX violations (and .prefix-* does NOT match .prefix-item)
    const resB = await runLint(['--root', root, '--include', 'app-b'], { stderr: () => {} });
    expect(resB.exitCode).toBe(1);
    const rulesB = new Set(resB.violations.map((v) => v.rule));
    expect(rulesB.has('css-app-component-class')).toBe(true);
    expect(rulesB.has('tsx-raw-html-control')).toBe(true);

    // --strict-primitives CLI flag works even when config does not enable it
    writeFileSync(join(root, '.aerial-ui-lint.json'), JSON.stringify({}));
    const resFlag = await runLint(['--root', root, '--include', 'app-b', '--strict-primitives'], {
      stderr: () => {},
    });
    expect(resFlag.exitCode).toBe(1);
    expect(resFlag.violations.some((v) => v.rule === 'tsx-raw-html-control')).toBe(true);
    expect(resFlag.violations.some((v) => v.rule === 'css-app-component-class')).toBe(true);
    expect(resFlag.violations.every((v) => v.file.startsWith('app-b/'))).toBe(true);

    // Without strictPrimitives, app-b passes
    const resOff = await runLint(['--root', root, '--include', 'app-b'], { stderr: () => {} });
    expect(resOff.exitCode).toBe(0);

    // --include . scans entire repo (even when combined with a narrower --include)
    const resDot = await runLint(
      ['--root', root, '--include', '.', '--include', 'app-a', '--strict-primitives', '--skip-go'],
      { stderr: () => {} },
    );
    expect(resDot.exitCode).toBe(1);
    expect(resDot.violations.some((v) => v.file === 'app-a/src/index.css')).toBe(true);
    expect(resDot.violations.some((v) => v.file === 'app-b/src/index.css')).toBe(true);

    // Absolute --include inside --root is accepted and scans matching files
    const resAbs = await runLint(
      ['--root', root, '--include', join(root, 'app-b'), '--strict-primitives'],
      { stderr: () => {} },
    );
    expect(resAbs.exitCode).toBe(1);
    expect(resAbs.violations.length).toBeGreaterThan(0);
    expect(resAbs.violations.every((v) => v.file.startsWith('app-b/'))).toBe(true);

    // Nonexistent or out-of-root --include throws
    await expect(runLint(['--root', root, '--include', 'app-missing'])).rejects.toThrow(
      '--include path does not exist',
    );
    await expect(runLint(['--root', root, '--include', '..'])).rejects.toThrow(
      '--include path is outside --root',
    );
  });

  it('catches relative component imports from web/ui/oauth in @aerial/ui repos', async () => {
    const repo = makeRepo();
    mkdirSync(join(repo, 'web/ui/oauth/src'), { recursive: true });
    writeFileSync(join(repo, 'web/ui/package.json'), JSON.stringify({ name: '@aerial/ui' }));
    writeFileSync(
      join(repo, 'web/ui/oauth/src/OAuthApp.tsx'),
      `import { IconBadge } from '../../src/components/IconBadge/IconBadge';\nexport const O = () => <IconBadge className="mb-1 size-14 rounded-2xl" />;\n`,
    );
    const res = await runLint(['--root', repo, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.some((v) => v.rule === 'tsx-ui-component-override')).toBe(true);
  });

  it('discovers all *.html files and standalone *.css files outside skipped dirs', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'docs'), { recursive: true });
    mkdirSync(join(root, 'splat/viewer'), { recursive: true });
    mkdirSync(join(root, 'web/theme'), { recursive: true });
    mkdirSync(join(root, 'web/ui/.storybook'), { recursive: true });
    mkdirSync(join(root, 'vendor/lib'), { recursive: true });
    mkdirSync(join(root, 'testdata/mock'), { recursive: true });
    mkdirSync(join(root, 'deploy/examples'), { recursive: true });
    mkdirSync(join(root, 'out'), { recursive: true });

    writeFileSync(join(root, '.aerial-ui-lint.json'), JSON.stringify({ tokenDirs: ['web/theme'] }));
    writeFileSync(join(root, 'web/theme/tokens.css'), ':root { --ae-ink: #cdd6f4; }\n');
    writeFileSync(join(root, 'web/ui/.storybook/preview.css'), 'body { padding: 0 !important; }\n');
    writeFileSync(join(root, 'vendor/lib/bad.html'), '<html><head><style>body{color:red}</style></head></html>\n');
    writeFileSync(join(root, 'testdata/mock/bad.css'), '.x { color: #ff0000; }\n');
    writeFileSync(join(root, 'deploy/examples/bad.css'), '.y { color: #00ff00; }\n');
    writeFileSync(join(root, 'out/compiled.css'), '.ae-card { color: var(--ae-ink); }\n');

    writeFileSync(
      join(root, 'docs/sms-opt-in.html'),
      '<!doctype html><html><head><meta name="color-scheme" content="dark light"><meta name="theme-color" content="#010203"></head><body></body></html>\n',
    );
    writeFileSync(join(root, 'docs/sms.css'), '@layer components { .sms { color: #ff0000; } }\n');
    writeFileSync(join(root, 'splat/viewer/styles.css'), '@layer components { .viewer { color: var(--ae-ink); } }\n');

    const res = await runLint(['--root', root, '--dist', 'out/compiled.css', '--skip-go'], {
      stderr: () => {},
    });
    expect(res.exitCode).toBe(1);
    expect(res.violations.map((v) => `${v.file}:${v.rule}`).sort()).toEqual([
      'docs/sms-opt-in.html:html-theme-color',
      'docs/sms.css:css-color-literal',
    ]);
  });

  it('enforces hardened rules end-to-end across UI package components and consumer apps', async () => {
    const repo = makeRepo();
    mkdirSync(join(repo, 'web/ui/src/components/Icon'), { recursive: true });
    mkdirSync(join(repo, 'web/ui/src/components/BrandMark'), { recursive: true });
    mkdirSync(join(repo, 'web/ui/src/components/Chip'), { recursive: true });
    mkdirSync(join(repo, 'app/src'), { recursive: true });
    writeFileSync(join(repo, 'web/ui/package.json'), JSON.stringify({ name: '@aerial/ui' }));
    writeFileSync(
      join(repo, '.aerial-ui-lint.json'),
      JSON.stringify({ strictPrimitives: true }),
    );
    writeFileSync(
      join(repo, 'web/ui/src/components/Icon/Icon.tsx'),
      'export const Icon = () => <svg viewBox="0 0 24 24"><path d="M0 0" /></svg>;\n',
    );
    writeFileSync(
      join(repo, 'web/ui/src/components/BrandMark/BrandMark.tsx'),
      'export const BrandMark = () => <svg viewBox="0 0 24 24"><path d="M0 0" /></svg>;\n',
    );
    writeFileSync(
      join(repo, 'web/ui/src/components/Chip/Chip.tsx'),
      'export const Chip = () => <svg viewBox="0 0 24 24"><path d="M0 0" /></svg>;\n',
    );
    writeFileSync(
      join(repo, 'app/index.html'),
      '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n',
    );
    writeFileSync(
      join(repo, 'app/src/index.css'),
      '@import "tailwindcss";\n.gap-4 { gap: 2px; }\n',
    );
    writeFileSync(
      join(repo, 'app/src/App.tsx'),
      [
        "import { Card as UiCard, Icon } from '@azylman/aerial-ui';",
        'function Card() { return <UiCard />; }',
        'export const App = () => <div className="z-10"><h1>Hi</h1><Icon name="check" strokeWidth={2} /><Card /></div>;',
      ].join('\n'),
    );

    const res = await runLint(['--root', repo, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    const rules = res.violations.map((v) => `${v.file}:${v.rule}`).sort();
    expect(rules).toEqual([
      'app/src/App.tsx:tsx-disallowed-z-index',
      'app/src/App.tsx:tsx-icon-strokewidth',
      'app/src/App.tsx:tsx-raw-heading',
      'app/src/App.tsx:tsx-ui-symbol-shadow',
      'app/src/index.css:css-app-component-class',
      'app/src/index.css:css-tailwind-utility-override',
      'web/ui/src/components/Chip/Chip.tsx:tsx-raw-icon-svg',
    ]);
  });

  it('scans .storybook/preview.ts(x) while still excluding main.ts(x) and stories', async () => {
    const root = makeRepo();
    mkdirSync(join(root, 'app/.storybook'), { recursive: true });
    writeFileSync(join(root, 'app/.storybook/main.ts'), 'export const c = "#ff0000";\n');
    writeFileSync(join(root, 'app/.storybook/main.tsx'), 'export const c = "#ff0000";\n');
    writeFileSync(join(root, 'app/.storybook/Button.stories.tsx'), 'export const s = "#ff0000";\n');
    writeFileSync(join(root, 'app/.storybook/preview.ts'), 'export const p = "#112233";\n');
    writeFileSync(join(root, 'app/.storybook/preview.tsx'), 'export const P = () => <div className="bg-[#445566]" />;\n');
    const res = await runLint(['--root', root, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.map((v) => v.file).sort()).toEqual([
      'app/.storybook/preview.ts',
      'app/.storybook/preview.tsx',
    ]);
  });

  it('lints web/ui/src/styles/prose.css with library mode and scans local SVG icon assets', async () => {
    const repo = makeRepo();
    mkdirSync(join(repo, 'web/ui/src/styles'), { recursive: true });
    mkdirSync(join(repo, 'app/src/assets'), { recursive: true });
    writeFileSync(join(repo, 'web/ui/package.json'), JSON.stringify({ name: '@aerial/ui' }));
    writeFileSync(
      join(repo, '.aerial-ui-lint.json'),
      JSON.stringify({ strictPrimitives: true, tokenDirs: ['web/theme', 'web/ui/src/styles/theme.css'] }),
    );
    writeFileSync(join(repo, 'web/ui/src/styles/theme.css'), ':root { --ae-bad-custom: #ff0000; }\n');
    writeFileSync(
      join(repo, 'web/ui/src/styles/prose.css'),
      '@layer components {\n  .docs-prose h1 { font-size: 1.5rem; color: var(--ae-ink); }\n  .docs-prose .bad { color: #ff0000; }\n}\n',
    );
    writeFileSync(
      join(repo, 'app/src/assets/volume-off.svg'),
      '<svg viewBox="0 0 24 24"><path d="M0 0" /></svg>\n',
    );
    const res = await runLint(['--root', repo, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.map((v) => `${v.file}:${v.rule}`).sort()).toEqual([
      'app/src/assets/volume-off.svg:tsx-duplicate-icon-svg',
      'web/ui/src/styles/prose.css:css-color-literal',
    ]);
  });

  it('passes allowedCssVars from .aerial-ui-lint.json to css-undefined-var checks', async () => {
    const repo = makeRepo();
    mkdirSync(join(repo, 'app/src'), { recursive: true });
    writeFileSync(
      join(repo, '.aerial-ui-lint.json'),
      JSON.stringify({ allowedCssVars: [' --event-color '] }),
    );
    writeFileSync(join(repo, 'app/package.json'), JSON.stringify({ name: 'demo-app' }));
    writeFileSync(
      join(repo, 'app/src/index.css'),
      '@import "tailwindcss";\n@layer components { .ev { color: var(--event-color); background: var(--event-colr); } }\n',
    );
    const res = await runLint(['--root', repo, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.map((v) => `${v.file}:${v.line}:${v.rule}`)).toEqual([
      'app/src/index.css:2:css-undefined-var',
    ]);
    expect(res.violations[0]?.message).toContain('--event-colr');
  });

  it('enforces a11y and viewport-vh rules end-to-end via CLI', async () => {
    const repo = makeRepo();
    mkdirSync(join(repo, 'app/src'), { recursive: true });
    writeFileSync(
      join(repo, 'app/index.html'),
      '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body></body></html>\n',
    );
    writeFileSync(
      join(repo, 'app/src/index.css'),
      '@import "tailwindcss";\n@layer components { .shell { height: 100vh; } }\n',
    );
    writeFileSync(
      join(repo, 'app/src/App.tsx'),
      [
        "import { Button, Dialog, Icon, Input, Toolbar } from '@azylman/aerial-ui';",
        'export const App = ({ onClick }: { onClick: () => void }) => (',
        '  <div className="min-h-screen">',
        '    <Button><Icon name="plus" /></Button>',
        '    <Input />',
        '    <li onClick={onClick}>item</li>',
        '    <Toolbar.Group aria-label="Ops"><Button aria-label="Go">Go</Button></Toolbar.Group>',
        '    <Dialog.Root modal={false} />',
        '  </div>',
        ');',
      ].join('\n'),
    );
    const res = await runLint(['--root', repo, '--skip-go'], { stderr: () => {} });
    expect(res.exitCode).toBe(1);
    expect(res.violations.map((v) => `${v.file}:${v.rule}`).sort()).toEqual([
      'app/src/App.tsx:tsx-a11y-clickable-non-interactive',
      'app/src/App.tsx:tsx-a11y-icon-button-label',
      'app/src/App.tsx:tsx-a11y-input-label',
      'app/src/App.tsx:tsx-a11y-modal-disabled',
      'app/src/App.tsx:tsx-a11y-toolbar-direct-button',
      'app/src/App.tsx:tsx-layout-viewport-vh',
      'app/src/index.css:css-layout-viewport-vh',
    ]);
  });
});
