import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  GATUS_BEGIN_MARKER,
  GATUS_END_MARKER,
  HA_BEGIN_MARKER,
  HA_END_MARKER,
  hexToHslTriplet,
  main,
  parseCssTokens,
  renderGatusHslBlock,
  renderHomeAssistantTheme,
  syncMarkedBlock,
} from './generate-third-party-themes.mjs';

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const TOKENS_PATH = path.join(REPO_ROOT, 'web/theme/aerial-tokens.css');
const FONTS_PATH = path.join(REPO_ROOT, 'web/theme/aerial-fonts.css');

function makeSyntheticTokens(overrides = {}) {
  return {
    '--ae-dark-canvas': '#102030',
    '--ae-dark-surface': '#182838',
    '--ae-dark-surface-elevated': '#203040',
    '--ae-dark-border': 'rgba(255, 255, 255, 0.15)',
    '--ae-dark-border-rgb': '48 64 80',
    '--ae-dark-ink': '#f0f4f8',
    '--ae-dark-ink-muted': '#90a0b0',
    '--ae-dark-accent': '#aa66ff',
    '--ae-dark-accent-rgb': '170 102 255',
    '--ae-dark-accent-solid': '#aa66ff',
    '--ae-dark-accent-solid-hover': '#cc99ff',
    '--ae-dark-accent-fg': '#102030',
    '--ae-dark-ok': '#33cc88',
    '--ae-dark-ok-rgb': '51 204 136',
    '--ae-dark-info': '#44bbee',
    '--ae-dark-warn': '#eecc33',
    '--ae-dark-warn-rgb': '238 204 51',
    '--ae-dark-danger': '#ee5566',
    '--ae-dark-danger-rgb': '238 85 102',
    '--ae-dark-ambient-backdrop': 'radial-gradient(circle, rgb(170 102 255 / 0.2), transparent)',
    '--ae-dark-card-shadow': '0 4px 12px rgb(0 0 0 / 0.4)',

    '--ae-light-canvas': '#f2ede4',
    '--ae-light-surface': '#ffffff',
    '--ae-light-surface-elevated': '#faf7f2',
    '--ae-light-border': '#d8cfc0',
    '--ae-light-border-rgb': '216 207 192',
    '--ae-light-ink': '#221133',
    '--ae-light-ink-muted': '#665577',
    '--ae-light-accent': '#4422cc',
    '--ae-light-accent-rgb': '68 34 204',
    '--ae-light-accent-solid': '#4422cc',
    '--ae-light-accent-solid-hover': '#3311aa',
    '--ae-light-accent-fg': '#fafafa',
    '--ae-light-ok': '#117755',
    '--ae-light-ok-rgb': '17 119 85',
    '--ae-light-info': '#116699',
    '--ae-light-warn': '#996600',
    '--ae-light-warn-rgb': '153 102 0',
    '--ae-light-danger': '#aa2244',
    '--ae-light-danger-rgb': '170 34 68',
    '--ae-light-ambient-backdrop': 'radial-gradient(circle, rgb(68 34 204 / 0.15), transparent)',
    '--ae-light-card-shadow': '0 2px 8px rgb(0 0 0 / 0.08)',
    ...overrides,
  };
}

function makeSyntheticFonts(overrides = {}) {
  return {
    '--ae-font-sans': '"Test Sans", system-ui, sans-serif',
    '--ae-font-mono': '"Test Mono", ui-monospace, monospace',
    ...overrides,
  };
}

test('hexToHslTriplet converts hex colors to 1-decimal HSL triplets', () => {
  assert.equal(hexToHslTriplet('#211c30'), '255.0 26.3% 14.9%');
  assert.equal(hexToHslTriplet('#f8f8f2'), '60.0 30.0% 96.1%');
  assert.equal(hexToHslTriplet('#36304c'), '252.9 22.6% 24.3%');
  assert.equal(hexToHslTriplet('#c5a3ff'), '262.2 100.0% 82.0%');
  assert.equal(hexToHslTriplet('#4a4366'), '252.0 20.7% 33.1%');
  assert.equal(hexToHslTriplet('#ebe5da'), '38.8 29.8% 88.8%');
  assert.equal(hexToHslTriplet('#7244d8'), '258.6 65.5% 55.7%');
  assert.equal(hexToHslTriplet('#fff'), '0.0 0.0% 100.0%');
  assert.equal(hexToHslTriplet('#000000'), '0.0 0.0% 0.0%');
  assert.throws(() => hexToHslTriplet('not-a-hex'), /Invalid hex color/);
});

test('parseCssTokens strips comments, resolves var() aliases and nested fallbacks, and separates scoped dark/light tokens', () => {
  const sample = `
    /* --ae-dark-canvas: #000000; */
    :root {
      --ae-dark-canvas: #211c30;
      --ae-dark-mauve: #c5a3ff;
      --ae-dark-mauve-rgb: 197 163 255;
      --ae-dark-accent: var(--ae-dark-mauve);
      --ae-dark-accent-rgb: var(--ae-dark-mauve-rgb);
      --ae-defined-fallback: var(--ae-dark-canvas, rgb(0 0 0));
      --ae-undefined-rgb-fallback: var(--ae-absent, rgb(1, 2, 3));
      --ae-undefined-var-fallback: var(--ae-absent, var(--ae-dark-mauve, rgb(4 5 6)));
      --ae-light-canvas: #ebe5da;
      --ae-light-cobalt: #7244d8;
      --ae-light-cobalt-rgb: 114 68 216;
      --ae-light-accent: var(--ae-light-cobalt);
      --ae-light-accent-rgb: var(--ae-light-cobalt-rgb);
    }
    :root[data-theme="dark"], html.dark {
      --ae-accent-rgb: var(--ae-dark-accent-rgb);
      --ae-card-shadow: 0 4px 12px rgb(0 0 0 / 0.4);
      --ae-ambient-backdrop: radial-gradient(circle, rgb(var(--ae-accent-rgb) / 0.2), transparent);
    }
    :root[data-theme="light"], html.light {
      --ae-accent-rgb: var(--ae-light-accent-rgb);
      --ae-card-shadow: 0 4px 12px rgb(0 0 0 / 0.1);
      --ae-ambient-backdrop: radial-gradient(circle, rgb(var(--ae-accent-rgb) / 0.15), transparent);
    }
  `;

  const parsed = parseCssTokens(sample);
  assert.equal(parsed['--ae-dark-canvas'], '#211c30');
  assert.equal(parsed['--ae-dark-accent'], '#c5a3ff');
  assert.equal(parsed['--ae-defined-fallback'], '#211c30');
  assert.equal(parsed['--ae-undefined-rgb-fallback'], 'rgb(1, 2, 3)');
  assert.equal(parsed['--ae-undefined-var-fallback'], '#c5a3ff');
  assert.equal(parsed['--ae-dark-card-shadow'], '0 4px 12px rgb(0 0 0 / 0.4)');
  assert.equal(parsed['--ae-light-card-shadow'], '0 4px 12px rgb(0 0 0 / 0.1)');
  assert.equal(
    parsed['--ae-dark-ambient-backdrop'],
    'radial-gradient(circle, rgb(197 163 255 / 0.2), transparent)',
  );
  assert.equal(
    parsed['--ae-light-ambient-backdrop'],
    'radial-gradient(circle, rgb(114 68 216 / 0.15), transparent)',
  );

  assert.throws(
    () => parseCssTokens(':root { --a: var(--b); --b: var(--a); }'),
    /Circular CSS custom property/,
  );
  assert.throws(
    () => parseCssTokens(':root { --a: var(--missing); }'),
    /Unresolved CSS custom property/,
  );
});

test('renderGatusHslBlock maps synthetic dark and light tokens to all shadcn/ui variables', () => {
  const tokens = makeSyntheticTokens();
  const block = renderGatusHslBlock(tokens);
  const [darkSection, lightSection] = block.split('\nhtml:root:not(.dark) {');

  assert.match(block, /^html:root\.dark \{/m);
  assert.match(block, /^html:root:not\(\.dark\) \{/m);

  assert.match(darkSection, new RegExp(`--background: ${hexToHslTriplet('#102030')};`));
  assert.match(darkSection, new RegExp(`--primary: ${hexToHslTriplet('#aa66ff')};`));
  assert.match(darkSection, new RegExp(`--border: ${hexToHslTriplet('#304050')};`));

  assert.match(lightSection, new RegExp(`--background: ${hexToHslTriplet('#f2ede4')};`));
  assert.match(lightSection, new RegExp(`--primary: ${hexToHslTriplet('#4422cc')};`));
  assert.match(lightSection, new RegExp(`--border: ${hexToHslTriplet('#d8cfc0')};`));

  const expectedVars = [
    '--background',
    '--foreground',
    '--card',
    '--card-foreground',
    '--popover',
    '--popover-foreground',
    '--primary',
    '--primary-foreground',
    '--secondary',
    '--secondary-foreground',
    '--muted',
    '--muted-foreground',
    '--accent',
    '--accent-foreground',
    '--destructive',
    '--destructive-foreground',
    '--border',
    '--input',
    '--ring',
  ];
  for (const name of expectedVars) {
    const matches = block.match(new RegExp(`^  ${name}: \\d+\\.\\d \\d+\\.\\d% \\d+\\.\\d%;$`, 'gm'));
    assert.equal(matches?.length, 2, `expected ${name} in both dark and light modes`);
  }

  assert.throws(() => renderGatusHslBlock({}), /Missing required CSS token: --ae-dark-canvas/);
});

test('renderHomeAssistantTheme routes synthetic tokens, anchors, fonts, and rgba light borders', () => {
  const tokens = makeSyntheticTokens();
  const fonts = makeSyntheticFonts();
  const theme = renderHomeAssistantTheme(tokens, fonts);
  const [darkSection, lightSection] = theme.split('\n    light:\n');

  assert.match(theme, /^Aerial:/m);
  assert.match(theme, /ha-font-family-body: '"Test Sans", system-ui, sans-serif'/);
  assert.match(theme, /ha-font-family-code: '"Test Mono", ui-monospace, monospace'/);
  assert.match(theme, /^    dark:$/m);
  assert.match(theme, /^    light:$/m);

  assert.match(darkSection, /ha-panel-background: "radial-gradient\(circle, rgb\(170 102 255 \/ 0\.2\), transparent\), #102030"/);
  assert.match(darkSection, /ha-card-box-shadow: "0 4px 12px rgb\(0 0 0 \/ 0\.4\)"/);
  assert.match(darkSection, /ha-color-primary-60: "#aa66ff"/);
  assert.match(darkSection, /ha-color-primary-70: "#cc99ff"/);
  assert.match(darkSection, /ha-color-fill-success-loud-resting: "#33cc88"/);
  assert.match(darkSection, /text-accent-color: "#102030"/);
  assert.match(darkSection, /info-color: "#44bbee"/);

  assert.match(lightSection, /lovelace-background: "radial-gradient\(circle, rgb\(68 34 204 \/ 0\.15\), transparent\), #f2ede4"/);
  assert.match(lightSection, /ha-card-box-shadow: "0 2px 8px rgb\(0 0 0 \/ 0\.08\)"/);
  assert.match(lightSection, /ha-color-primary-30: "#3311aa"/);
  assert.match(lightSection, /ha-color-primary-40: "#4422cc"/);
  assert.match(lightSection, /ha-color-fill-danger-loud-resting: "#aa2244"/);
  assert.match(lightSection, /text-accent-color: "#fafafa"/);
  assert.match(lightSection, /info-color: "#116699"/);

  // Light rgba() border falls back cleanly to --ae-light-border-rgb when building the neutral scale.
  const rgbaLightTheme = renderHomeAssistantTheme(
    makeSyntheticTokens({
      '--ae-light-border': 'rgba(10, 20, 30, 0.2)',
      '--ae-light-border-rgb': '180 170 160',
    }),
    fonts,
  );
  assert.match(rgbaLightTheme, /ha-color-neutral-80: "#b4aaa0"/);

  // Missing required font token fails loudly.
  assert.throws(() => renderHomeAssistantTheme(tokens, {}), /Missing required CSS token: --ae-font-sans/);
  // Missing required palette token fails loudly.
  assert.throws(() => renderHomeAssistantTheme({}, fonts), /Missing required CSS token: --ae-dark-canvas/);
});

test('syncMarkedBlock replaces content cleanly, is idempotent, and rejects bad markers', () => {
  const initial = [
    '  custom-css: |',
    `    ${GATUS_BEGIN_MARKER}`,
    '    /* old */',
    `    ${GATUS_END_MARKER}`,
    '  buttons: []',
  ].join('\n');

  const rendered = 'html:root.dark {\n  --background: 0.0 0.0% 0.0%;\n}';
  const once = syncMarkedBlock(initial, GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4);
  const twice = syncMarkedBlock(once, GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4);

  assert.equal(once, twice);
  assert.equal(
    once,
    [
      '  custom-css: |',
      `    ${GATUS_BEGIN_MARKER}`,
      '    html:root.dark {',
      '      --background: 0.0 0.0% 0.0%;',
      '    }',
      `    ${GATUS_END_MARKER}`,
      '  buttons: []',
    ].join('\n'),
  );

  assert.throws(
    () => syncMarkedBlock('no markers here', GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4),
    /Missing required begin marker/,
  );
  assert.throws(
    () => syncMarkedBlock(GATUS_BEGIN_MARKER, GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4),
    /Missing required end marker/,
  );
  assert.throws(
    () => syncMarkedBlock(`${GATUS_END_MARKER}\n${GATUS_BEGIN_MARKER}`, GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4),
    /End marker appears before begin marker/,
  );
  assert.throws(
    () => syncMarkedBlock(`${GATUS_BEGIN_MARKER}\n${GATUS_BEGIN_MARKER}\n${GATUS_END_MARKER}`, GATUS_BEGIN_MARKER, GATUS_END_MARKER, rendered, 4),
    /Duplicate begin marker/,
  );
});

test('main supports --target, --sync-gatus, --sync-ha, --check drift detection, and marker indent preservation', () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'aerial-theme-gen-'));
  try {
    const gatusFile = path.join(tmpDir, 'gatus.yaml');
    const haFile = path.join(tmpDir, 'ha.yaml');
    const nestedHaFile = path.join(tmpDir, 'nested-ha.yaml');
    fs.writeFileSync(
      gatusFile,
      `custom-css: |\n    ${GATUS_BEGIN_MARKER}\n    stale\n    ${GATUS_END_MARKER}\n`,
    );
    fs.writeFileSync(
      haFile,
      `data:\n  aerial.yaml: |\n    ${HA_BEGIN_MARKER}\n    stale\n    ${HA_END_MARKER}\n`,
    );
    fs.writeFileSync(
      nestedHaFile,
      `config:\n  nested:\n    data:\n      aerial.yaml: |\n        ${HA_BEGIN_MARKER}\n        stale\n        ${HA_END_MARKER}\n`,
    );

    const outChunks = [];
    const errChunks = [];
    const io = {
      stdout: (s) => outChunks.push(s),
      stderr: (s) => errChunks.push(s),
    };

    // --target prints generated output.
    assert.equal(main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--target', 'gatus-hsl'], io), 0);
    assert.match(outChunks.join(''), /html:root\.dark/);

    outChunks.length = 0;
    assert.equal(main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--target', 'home-assistant'], io), 0);
    assert.match(outChunks.join(''), /^Aerial:/m);

    // --check reports drift and returns 1 without mutating files.
    assert.equal(
      main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--sync-gatus', gatusFile, '--sync-ha', haFile, '--check'], io),
      1,
    );
    assert.match(errChunks.join(''), /DRIFT:.*gatus\.yaml/);
    assert.match(errChunks.join(''), /DRIFT:.*ha\.yaml/);
    assert.match(fs.readFileSync(gatusFile, 'utf8'), /stale/);

    // Sync writes both files and subsequent --check returns 0.
    errChunks.length = 0;
    assert.equal(
      main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--sync-gatus', gatusFile, '--sync-ha', haFile], io),
      0,
    );
    assert.equal(
      main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--sync-gatus', gatusFile, '--sync-ha', haFile, '--check'], io),
      0,
    );
    assert.equal(errChunks.join(''), '');

    // Markers indented at 8 spaces keep 8-space indentation and pass --check cleanly.
    assert.equal(
      main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--sync-ha', nestedHaFile], io),
      0,
    );
    const nestedContent = fs.readFileSync(nestedHaFile, 'utf8');
    assert.match(nestedContent, /^ {8}Aerial:$/m);
    assert.match(nestedContent, /^ {10}modes:$/m);
    assert.equal(
      main(['--tokens', TOKENS_PATH, '--fonts', FONTS_PATH, '--sync-ha', nestedHaFile, '--check'], io),
      0,
    );

    // Invalid flags fail loudly.
    assert.throws(() => main(['--bogus'], io), /Unknown flag: --bogus/);
    assert.throws(() => main(['--target', 'nope'], io), /Invalid --target/);
    assert.throws(() => main(['--target', 'gatus-hsl', '--check'], io), /--check requires/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});
