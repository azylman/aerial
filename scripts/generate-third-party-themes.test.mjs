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

function loadRepoTokens() {
  return {
    tokens: parseCssTokens(fs.readFileSync(TOKENS_PATH, 'utf8')),
    fonts: parseCssTokens(fs.readFileSync(FONTS_PATH, 'utf8')),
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

test('parseCssTokens strips comments, resolves var() aliases, and separates scoped dark/light tokens', () => {
  const sample = `
    /* --ae-dark-canvas: #000000; */
    :root {
      --ae-dark-canvas: #211c30;
      --ae-dark-mauve: #c5a3ff;
      --ae-dark-mauve-rgb: 197 163 255;
      --ae-dark-accent: var(--ae-dark-mauve);
      --ae-dark-accent-rgb: var(--ae-dark-mauve-rgb);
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

test('renderGatusHslBlock outputs all shadcn/ui variables for dark and light modes', () => {
  const { tokens } = loadRepoTokens();
  const block = renderGatusHslBlock(tokens);

  assert.match(block, /^html:root\.dark \{/m);
  assert.match(block, /^html:root:not\(\.dark\) \{/m);
  assert.match(block, /--background: 255\.0 26\.3% 14\.9%;/);
  assert.match(block, /--primary: 262\.2 100\.0% 82\.0%;/);
  assert.match(block, /--border: 252\.0 20\.7% 33\.1%;/);
  assert.match(block, /--background: 38\.8 29\.8% 88\.8%;/);
  assert.match(block, /--primary: 258\.6 65\.5% 55\.7%;/);
  assert.match(block, /--border: 37\.5 21\.6% 85\.5%;/);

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

test('renderHomeAssistantTheme derives fonts, scales, and legacy variables from tokens', () => {
  const { tokens, fonts } = loadRepoTokens();
  const theme = renderHomeAssistantTheme(tokens, fonts);

  assert.match(theme, /^Aerial:/m);
  assert.match(theme, /ha-card-border-radius: "12px"/);
  assert.match(theme, /ha-dialog-border-radius: "16px"/);
  assert.match(theme, /ha-font-family-body: '"Geist", -apple-system/);
  assert.match(theme, /ha-font-family-code: '"Geist Mono", ui-monospace/);
  assert.match(theme, /^    dark:$/m);
  assert.match(theme, /^    light:$/m);
  assert.match(theme, /ha-panel-background: "radial-gradient\(.*#211c30"/);
  assert.match(theme, /lovelace-background: "radial-gradient\(.*#ebe5da"/);
  assert.match(theme, /ha-color-primary-60: "#c5a3ff"/);
  assert.match(theme, /ha-color-primary-70: "#d4bcff"/);
  assert.match(theme, /ha-color-primary-30: "#6234c6"/);
  assert.match(theme, /ha-color-primary-40: "#7244d8"/);
  assert.match(theme, /ha-color-fill-success-loud-resting: "#c2ffdf"/);
  assert.match(theme, /ha-color-fill-danger-loud-resting: "#be1b52"/);
  assert.match(theme, /ha-card-box-shadow: "inset 0 1px 0 rgb\(255 255 255 \/ 0\.10\)/);
  assert.match(theme, /ha-card-box-shadow: "inset 0 1px 0 rgb\(255 255 255 \/ 0\.94\)/);
  assert.match(theme, /text-accent-color: "#211c30"/);
  assert.match(theme, /text-accent-color: "#ffffff"/);
  assert.match(theme, /info-color: "#84fff8"/);
  assert.match(theme, /info-color: "#186497"/);

  // Confirm deterministic output across repeated calls.
  assert.equal(renderHomeAssistantTheme(tokens, fonts), theme);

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

test('main supports --target, --sync-gatus, --sync-ha, and --check drift detection', () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'aerial-theme-gen-'));
  try {
    const gatusFile = path.join(tmpDir, 'gatus.yaml');
    const haFile = path.join(tmpDir, 'ha.yaml');
    fs.writeFileSync(
      gatusFile,
      `custom-css: |\n    ${GATUS_BEGIN_MARKER}\n    stale\n    ${GATUS_END_MARKER}\n`,
    );
    fs.writeFileSync(
      haFile,
      `data:\n  aerial.yaml: |\n    ${HA_BEGIN_MARKER}\n    stale\n    ${HA_END_MARKER}\n`,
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

    // Invalid flags fail loudly.
    assert.throws(() => main(['--bogus'], io), /Unknown flag: --bogus/);
    assert.throws(() => main(['--target', 'nope'], io), /Invalid --target/);
    assert.throws(() => main(['--target', 'gatus-hsl', '--check'], io), /--check requires/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});
