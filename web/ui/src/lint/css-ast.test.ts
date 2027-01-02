// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { extractCssVarDefinitions, extractIconNamesFromSource } from './embedded-metadata';
import { lintCompiledCss, lintSourceCss } from './css-ast';

describe('lintSourceCss', () => {
  it('passes valid Tailwind + token CSS and ignores comments and strings', () => {
    const css = [
      '@import "tailwindcss";',
      '@import "@aerial/ui/styles/theme.css";',
      '/* #ff0000 oklch(0.5 0.2 120) !important --custom: 1 --bg-base .ae-card */',
      '@layer base {',
      '  body {',
      '    background-color: rgb(var(--ae-canvas-rgb) / 0.84);',
      '    color: var(--ae-ink);',
      '    content: "#ff0000 --foo: bar";',
      '  }',
      '  .my-body { background-image: radial-gradient(circle, var(--ae-accent), transparent); }',
      '}',
      '@layer components {',
      '  .valid-apply { @apply flex items-center text-[var(--ae-ink)] cat-pillar; }',
      '}',
      '@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', css)).toEqual([]);
  });

  it('requires @import "tailwindcss"; unless requireTailwindImport is false', () => {
    const css = '@import "tailwindcss/theme.css" layer(theme);\n';
    expect(lintSourceCss('app/src/index.css', css).map((v) => v.rule)).toContain(
      'css-tailwind-import',
    );
    expect(
      lintSourceCss('docs/sms.css', '@layer components { .sms { color: var(--ae-ink); } }\n', {
        requireTailwindImport: false,
      }),
    ).toEqual([]);
    expect(
      lintSourceCss('docs/sms.css', '@layer components { .sms { color: #ff0000; } }\n', {
        requireTailwindImport: false,
      }).map((v) => v.rule),
    ).toEqual(['css-color-literal']);
  });

  it('flags raw colors, !important, custom props, .ae-* overrides, legacy names, and body backdrops', () => {
    const css = [
      '@import "tailwindcss";',
      '.ae-card { color: var(--ae-ink); }',
      '.cyber-input { width: 100%; }',
      ':root {',
      '  --custom-spacing: 1rem;',
      '  --ae-token: var(--ae-ink);',
      '}',
      '.c {',
      '  color: oklch(0.65 0.2 290);',
      '  background: oklab(0.5 0.1 -0.1);',
      '  border-color: lch(50% 40 200);',
      '  outline-color: lab(50% 20 -30);',
      '  fill: #abc;',
      '  stroke: rgb(10, 20, 30);',
      '  background-color: var(--bg-card);',
      '  font-family: var(--mm-font);',
      '  box-shadow: var(--hud-shadow);',
      '  @apply bg-[oklch(0.5_0.1_120)] cat-pill animate-none! !block !important;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  .a { animation: none !important; }',
      '}',
      '@layer base {',
      '  body {',
      '    background-image: var(--ae-ambient-backdrop);',
      '    @media (min-width: 768px) {',
      '      background: radial-gradient(circle, var(--ae-accent), transparent);',
      '    }',
      '  }',
      '}',
      '.tail-no-semi { color: #ff0000 }',
      '.unclosed-fn { color: rgb(10, 20',
    ].join('\n');

    const hits = lintSourceCss('app/src/index.css', css);
    const rules = new Set(hits.map((v) => v.rule));
    expect(rules.has('css-ae-override')).toBe(true);
    expect(rules.has('css-legacy-class')).toBe(true);
    expect(rules.has('css-custom-prop')).toBe(true);
    expect(rules.has('css-color-literal')).toBe(true);
    expect(rules.has('css-legacy-var')).toBe(true);
    expect(rules.has('css-important')).toBe(true);
    expect(rules.has('css-body-backdrop')).toBe(true);
    expect(hits.some((v) => v.line === 21 && v.rule === 'css-important')).toBe(true);
    expect(hits.some((v) => v.line === 25 && v.rule === 'css-body-backdrop')).toBe(true);
    expect(hits.some((v) => v.line === 27 && v.rule === 'css-body-backdrop')).toBe(true);
  });

  it('handles multiline quoted strings, legacy prelude vars, and trailing unterminated declarations', () => {
    const css = [
      '@import "tailwindcss";',
      '.x { content: "line1\\',
      'line2"; }',
      '/* multi',
      'line comment */',
      '.x .cyber-input { border-color: var(--bg-card); }',
      '.y { color: #123456',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', css);
    expect(hits.some((v) => v.rule === 'css-legacy-class')).toBe(true);
    expect(hits.some((v) => v.rule === 'css-legacy-var')).toBe(true);
    expect(hits.some((v) => v.line === 7 && v.rule === 'css-color-literal')).toBe(true);
  });

  it('handles empty blocks, non-backdrop body backgrounds, bare @apply, and unclosed comments/strings', () => {
    expect(lintSourceCss('a.css', '@import "tailwindcss";\nbody { background: var(--ae-canvas); }\n.e {}\n@apply ;\n@layer base { .x { width: 1px; } }\n/* unclosed')).toEqual([]);
    expect(lintSourceCss('b.css', '@import "tailwindcss";\n@layer components { .a { color: #123456; } }\n@media (min-width: 1px) { .b { @apply flex; } }')).toHaveLength(1);
    expect(lintSourceCss('c.css', '@import "tailwindcss";\n.a { @apply bg-[#ff0000] !important hover:!block; }').some((v) => v.rule === 'css-important')).toBe(true);
    expect(lintCompiledCss('d.css', '@media (prefers-reduced-motion: reduce) { .a { color: #ff0000; } } .b { border-color: #0000 1px; } .c { color: #0000; }')).toHaveLength(2);
    expect(lintCompiledCss('d2.css', 'html.light { --x: #111; } .dark { --y: #222; } .light { --z: #333; } { color: var(--ae-ink); }')).toEqual([]);
    expect(lintSourceCss('e.css', '@import "tailwindcss";\n.x { content: "unclosed')).toEqual([]);
    expect(lintSourceCss('f.css', '@import "tailwindcss";\n.a { --bad: 1; }\n@media screen { @apply flex; }\n.b .ae-foo { color: var(--ae-ink); }').some((v) => v.rule === 'css-ae-override')).toBe(true);
  });

  it('forbids private @aerial/ui CSS variables in declarations and @apply while allowing public tokens', () => {
    const allowed = [
      '@import "tailwindcss";',
      '/* var(--ae-glass-hairline) var(--ae-control-well-bg) var(--ae-progress-pulse-sheen) */',
      '@layer base {',
      '  .ok {',
      '    border-color: var(--ae-border);',
      '    background-color: var(--ae-surface);',
      '    color: var(--ae-ink);',
      '    box-shadow: 0 0 12px rgb(var(--ae-danger-rgb) / 0.4);',
      '    content: "var(--ae-glass-hairline)";',
      '    @apply border-[var(--ae-border)] border-(--ae-border) bg-surface-muted;',
      '  }',
      '}',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer base {',
      '  .panel {',
      '    border-color: var(--ae-glass-hairline);',
      '    background: var(--ae-control-well-bg);',
      '    box-shadow: var( --ae-progress-pulse-glow-alpha );',
      '    @apply border-[var(--ae-glass-blur)] bg-[var(--ae-control-well-border)];',
      '    @apply border-(--ae-glass-hairline) bg-(--ae-control-well-bg) shadow-(length:--ae-progress-pulse-glow-alpha);',
      '    @apply hover:border-(color:--ae-glass-hairline);',
      '  }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(hits.map((v) => `${v.line}:${v.rule}`)).toEqual([
      '4:css-private-ae-var',
      '5:css-private-ae-var',
      '6:css-private-ae-var',
      '7:css-private-ae-var',
      '7:css-private-ae-var',
      '7:css-undefined-var',
      '8:css-private-ae-var',
      '8:css-private-ae-var',
      '8:css-private-ae-var',
      '9:css-private-ae-var',
    ]);
  });

  it('forbids raw --ae-dark-* and --ae-light-* palette vars while allowing semantic and media tokens', () => {
    const allowed = [
      '@import "tailwindcss";',
      '/* var(--ae-dark-canvas) var(--ae-light-surface) bg-(--ae-dark-ink) */',
      '@layer base {',
      '  .overlay {',
      '    background-color: var(--ae-media-stage);',
      '    background-image: linear-gradient(transparent, rgb(var(--ae-media-scrim-rgb) / 0.8));',
      '    border-color: var(--ae-media-scrim);',
      '    color: var(--ae-media-ink);',
      '    text-shadow: 0 1px 2px rgb(var(--ae-media-ink-rgb) / 0.2);',
      '    box-shadow: 0 0 8px rgb(var(--ae-canvas-rgb) / 0.4);',
      '    outline-color: var(--ae-ink);',
      '    content: "var(--ae-dark-canvas) var(--ae-light-ink)";',
      '    @apply bg-media-scrim text-media-ink border-(--ae-border) bg-(--ae-media-scrim);',
      '  }',
      '}',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .card {',
      '    background-color: var(--ae-dark-canvas);',
      '    background: linear-gradient(transparent, rgb(var(--ae-dark-canvas-rgb) / 0.7));',
      '    color: var( --ae-light-ink );',
      '    border-color: var(--ae-light-border);',
      '    @apply bg-[var(--ae-dark-surface)] text-[var(--ae-light-ink)];',
      '    @apply bg-(--ae-dark-canvas) text-(--ae-dark-ink) border-(color:--ae-light-border);',
      '    @apply hover:bg-(color:--ae-dark-surface-elevated);',
      '  }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(hits.map((v) => `${v.line}:${v.rule}`)).toEqual([
      '4:css-raw-palette-var',
      '5:css-raw-palette-var',
      '6:css-raw-palette-var',
      '7:css-raw-palette-var',
      '8:css-raw-palette-var',
      '8:css-raw-palette-var',
      '9:css-raw-palette-var',
      '9:css-raw-palette-var',
      '9:css-raw-palette-var',
      '10:css-raw-palette-var',
    ]);
    expect(hits[0]?.message).toContain('--ae-media-*');
  });

  it('forbids [data-slot...] selectors in app CSS without matching unrelated data attributes', () => {
    const allowed = [
      '@import "tailwindcss";',
      '[data-slots="2"] { display: grid; }',
      '[data-slot-id="main"] { display: block; }',
      '[data-state="open"] { opacity: 1; }',
      '/* .x [data-slot="slider-indicator"] */',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .ytm-vol-slider [data-slot="slider-indicator"] { background-color: var(--ae-danger); }',
      '  [data-slot] { padding: 0; }',
      "  .x [data-slot^='thumb'] { width: 1rem; }",
      '  .y [data-slot = "track"] { height: 0.5rem; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(hits.map((v) => `${v.line}:${v.rule}`)).toEqual([
      '3:css-ui-slot-override',
      '4:css-ui-slot-override',
      '5:css-ui-slot-override',
      '6:css-ui-slot-override',
    ]);
  });

  it('forbids declarations other than color-scheme inside [data-theme=...], .dark, and .light blocks', () => {
    const allowed = [
      '@import "tailwindcss";',
      ':root[data-theme="dark"] { color-scheme: dark; }',
      ':root[data-theme="light"] { color-scheme: light; }',
      '@layer base {',
      '  [data-theme="dark"] { color-scheme: dark; }',
      '  .dark { color-scheme: dark; }',
      '  .light { COLOR-SCHEME: light; }',
      '}',
      '@layer components {',
      '  .dark-mode { color: var(--ae-ink); }',
      '  .lighter { background-color: var(--ae-surface); }',
      '  .foo { color: var(--ae-ink); }',
      '}',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '[data-theme="dark"] {',
      '  color-scheme: dark;',
      '  background-color: var(--ae-canvas);',
      '}',
      ':where([data-theme="light"], .light) .foo {',
      '  border-color: var(--ae-border);',
      '}',
      '.dark .card {',
      '  color: var(--ae-ink);',
      '  @media (min-width: 768px) {',
      '    opacity: 0.9;',
      '  }',
      '}',
      '.light {',
      '  @apply bg-surface;',
      '}',
      'html.dark { padding: 4px; }',
      '[data-theme^="dark"] { margin: 0; }',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(
      hits
        .filter((v) => v.rule === 'css-theme-selector-override')
        .map((v) => `${v.line}:${v.rule}`),
    ).toEqual([
      '4:css-theme-selector-override',
      '7:css-theme-selector-override',
      '10:css-theme-selector-override',
      '12:css-theme-selector-override',
      '16:css-theme-selector-override',
      '18:css-theme-selector-override',
      '19:css-theme-selector-override',
    ]);
  });

  it('forbids letter-spacing and @apply tracking-* on html/body subjects while allowing descendants and other selectors', () => {
    const allowed = [
      '@import "tailwindcss";',
      'html, body { height: 100%; }',
      '.my-body { letter-spacing: 0.02em; @apply tracking-tight; }',
      'h1 { letter-spacing: -0.02em; }',
      'html { .label { letter-spacing: 0.05em; @apply tracking-wide; } }',
      'body .label { letter-spacing: 0.05em; @apply tracking-wide; }',
      'html.motion-ready .badge { letter-spacing: 0.02em; }',
      '.card:has(body .x) { letter-spacing: 0.01em; }',
      'body > :is(h1, h2) { letter-spacing: -0.01em; }',
      'body { @apply not-tracking-wide; }',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      'html { letter-spacing: -0.01em; }',
      'body { letter-spacing: normal; }',
      'html > body { letter-spacing: 0.01em; }',
      'body:not(.raw) { letter-spacing: 0.01em; }',
      'body { @apply tracking-tight md:-tracking-wide hover:tracking-(length:--ae-tracking); }',
      '@layer base {',
      '  html, body {',
      '    @media (min-width: 768px) {',
      '      letter-spacing: var(--ae-tracking);',
      '      @apply tracking-wide! !tracking-normal;',
      '    }',
      '  }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(
      hits.filter((v) => v.rule === 'css-body-typography-override').map((v) => `${v.line}:${v.rule}`),
    ).toEqual([
      '2:css-body-typography-override',
      '3:css-body-typography-override',
      '4:css-body-typography-override',
      '5:css-body-typography-override',
      '6:css-body-typography-override',
      '6:css-body-typography-override',
      '6:css-body-typography-override',
      '10:css-body-typography-override',
      '11:css-body-typography-override',
      '11:css-body-typography-override',
    ]);
  });

  it('enforces strictPrimitives css-app-component-class without exemptions or prefix wildcards', () => {
    const allowedCss = [
      '@import "tailwindcss";',
      '@custom-variant dark (&:where([data-theme="dark"], [data-theme="dark"] *));',
      '@theme inline { --color-surface: var(--ae-surface); }',
      '@keyframes pulse-ring { from { opacity: 0.4; } to { opacity: 1; } }',
      '@layer base {',
      '  html, body { height: 100%; }',
      '  * { box-sizing: border-box; }',
      '  a[href="https://example.com"] { text-decoration: none; }',
      '  [data-theme="dark"] { color-scheme: dark; }',
      '}',
      '@layer theme { .theme-token { color: var(--ae-ink); } }',
      '.exact-ok { display: flex; }',
      '.exact-attr[data-state="open"] { display: grid; }',
    ].join('\n');

    expect(
      lintSourceCss('app/src/index.css', allowedCss, {
        strictPrimitives: true,
        allowedCssSelectors: ['.exact-ok', '.exact-attr[data-state="open"]'],
      }).filter((v) => v.rule === 'css-app-component-class'),
    ).toEqual([]);

    // Non-strict mode leaves custom app classes alone
    const badCss = [
      '@import "tailwindcss";',
      '@layer components { .custom-card { display: flex; } }',
      '.unlayered { display: block; }',
      '.with-before::before { content: ""; }',
      '.with-after::after { content: ""; }',
      '.scroll::-webkit-scrollbar { width: 6px; }',
      '.scroll::-webkit-scrollbar-thumb { background: var(--ae-border); }',
      '@container panel (min-width: 300px) { .tile { display: grid; } }',
      '.data-rule[data-active="true"] { color: var(--ae-ink); }',
      '@layer components { .uses-var { color: var(--ae-ink); background: color-mix(in srgb, var(--ae-accent) 10%, transparent); } }',
      '@layer base { .base-class { margin: 0; } }',
      '.exact-ok, .blocked-sibling { display: flex; }',
      '.prefix-item { display: flex; }',
      '.a[data-k="("], .b[data-k="a\\"x,y"] { display: flex; }',
    ].join('\n');

    expect(
      lintSourceCss('app/src/index.css', badCss).filter(
        (v) => v.rule === 'css-app-component-class',
      ),
    ).toEqual([]);

    const hits = lintSourceCss('app/src/index.css', badCss, {
      strictPrimitives: true,
      allowedCssSelectors: ['.exact-ok', '.prefix-*'],
    });
    expect(
      hits
        .filter((v) => v.rule === 'css-app-component-class')
        .map((v) => `${v.line}:${v.rule}:${v.message.match(/selector "(.+)" is forbidden/)?.[1]}`),
    ).toEqual([
      '2:css-app-component-class:.custom-card',
      '3:css-app-component-class:.unlayered',
      '4:css-app-component-class:.with-before::before',
      '5:css-app-component-class:.with-after::after',
      '6:css-app-component-class:.scroll::-webkit-scrollbar',
      '7:css-app-component-class:.scroll::-webkit-scrollbar-thumb',
      '8:css-app-component-class:.tile',
      '9:css-app-component-class:.data-rule[data-active="true"]',
      '10:css-app-component-class:.uses-var',
      '11:css-app-component-class:.base-class',
      '12:css-app-component-class:.blocked-sibling',
      '13:css-app-component-class:.prefix-item',
      '14:css-app-component-class:.a[data-k="("]',
      '14:css-app-component-class:.b[data-k="a\\"x,y"]',
    ]);
  });
  it('rejects unlayered and @layer utilities surface/color/border overrides while preserving .glance-shim', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .glance-shim { --color-positive: var(--ae-ok); --color-widget-background: var(--ae-surface); }',
      '}',
      '@layer utilities {',
      '  .glance-shim .color-primary { color: var(--ae-accent); }',
      '  .glance-shim .list-with-separator > li + li { border-top: 1px solid var(--ae-border); }',
      '  .glance-shim { .color-primary { color: var(--ae-accent); } }',
      '  .layout-only { display: flex; }',
      '  .table-layout { @apply text-sm/6 text-xs/5 border-collapse border-separate; }',
      '}',
      '.glance-shim a, code { color: var(--ae-accent); }',
      '.unlayered-layout { display: block; width: 100%; }',
      '@layer components {',
      '  .docs-prose { color: var(--ae-ink); border-bottom: 1px solid var(--ae-border); }',
      '}',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', allowed)).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '.app-card { background-color: var(--ae-surface); border: 1px solid var(--ae-border); }',
      '.app-chip { @apply bg-surface text-ink border border-border; }',
      '.app-chip-ok { @apply text-left text-sm flex; }',
      '.app-nested { &:hover { background: var(--ae-canvas); } h2 { color: var(--ae-ink); } }',
      '@layer utilities {',
      '  .app-override { color: var(--ae-accent); }',
      '  .app-override-apply { @apply shadow-sm rounded-lg; }',
      '  .glance-shim-fake { color: var(--ae-accent); }',
      '  @media (min-width: 768px) { .app-nested { background: var(--ae-canvas); } }',
      '  .glance-shim .x, .app-mixed { color: var(--ae-accent); }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad);
    expect(hits.filter((v) => v.rule === 'css-surface-override').map((v) => v.line)).toEqual([
      2,
      2,
      3,
      3,
      3,
      3,
      5,
      5,
      7,
      8,
      9,
      10,
      11,
    ]);
    expect(hits.find((v) => v.line === 11)?.message).toContain('".app-mixed"');

    const badProps = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .glance-shim { --color-positive: #00ff00; --custom-foo: var(--ae-ok); }',
      '  .app-other { --color-positive: var(--ae-ok); }',
      '}',
    ].join('\n');
    const propHits = lintSourceCss('app/src/index.css', badProps);
    expect(propHits.filter((v) => v.rule === 'css-custom-prop').map((v) => v.line)).toEqual([3, 3, 4]);
    expect(propHits.filter((v) => v.rule === 'css-color-literal').map((v) => v.line)).toEqual([3]);
  });

  it('flags radial-gradient, text-shadow, and box-shadow in @layer components even when allowlisted while exempting .docs-prose*, .hljs-*, and .glance-shim', () => {
    const css = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .docs-prose { text-shadow: 0 1px 2px var(--ae-scrim); box-shadow: 0 2px 4px var(--ae-scrim); background: radial-gradient(circle, var(--ae-accent), transparent); }',
      '  .docs-prose-note { box-shadow: 0 1px 2px var(--ae-scrim); }',
      '  .hljs-keyword { text-shadow: 0 1px 1px var(--ae-scrim); }',
      '  .glance-shim .card { box-shadow: 0 1px 2px var(--ae-scrim); }',
      '  .allowed-scrim { background-image: radial-gradient(circle, var(--ae-accent), transparent); }',
      '  .allowed-caption { text-shadow: 0 1px 4px rgb(var(--ae-media-scrim-rgb) / 0.85); }',
      '  .allowed-frame { box-shadow: 0 0 0 1px var(--ae-border); }',
      '  .allowed-frame { @media (min-width: 768px) { &:hover { box-shadow: 0 2px 8px var(--ae-scrim); } } }',
      '  .docs-prose p, .mixed-scrim { text-shadow: 0 1px 2px var(--ae-scrim); }',
      '  .glance-shim-fake { box-shadow: 0 1px 2px var(--ae-scrim); }',
      '  .allowed-frame { .glance-shim { box-shadow: 0 1px 2px var(--ae-scrim); } }',
      '  .docs-prose { p { text-shadow: 0 1px 2px var(--ae-scrim); } }',
      '}',
      '@layer base {',
      '  .allowed-frame { box-shadow: 0 0 0 1px var(--ae-border); }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', css, {
      strictPrimitives: true,
      allowedCssSelectors: ['.allowed-scrim', '.allowed-caption', '.allowed-frame', '.mixed-scrim'],
    });
    const surfaceHacks = hits.filter((v) => v.rule === 'css-allowlisted-surface-hack');
    expect(surfaceHacks.map((v) => `${v.line}:${v.message.match(/ on "([^"]+)"/)?.[1]}`)).toEqual([
      '7:.allowed-scrim',
      '8:.allowed-caption',
      '9:.allowed-frame',
      '10:.allowed-frame',
      '11:.mixed-scrim',
      '12:.glance-shim-fake',
    ]);
    expect(surfaceHacks[0]?.message).toContain('bg-linear-to-* from-media-scrim to-transparent');
    expect(surfaceHacks[0]?.message).toContain('text-shadow-sm');
  });

  it('enforces css-disallowed-radius on border-radius and directional border-*-radius including .docs-prose and .glance-shim', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .docs-prose blockquote { border-radius: 0 var(--ae-radius-md) var(--ae-radius-md) 0; }',
      '  .docs-prose img { border-radius: var(--ae-radius-md); }',
      '  .glance-shim code { border-radius: var(--ae-radius-lg); }',
      '  .pill { border-radius: var(--ae-radius-full); }',
      '  .circle { border-radius: 50%; }',
      '  .capsule { border-radius: 9999px; }',
      '  .sharp { border-radius: 0; border-top-left-radius: 0px; }',
      '  .kw { border-radius: inherit; border-bottom-right-radius: initial; border-start-end-radius: unset; }',
      '  .ellip { border-radius: var(--ae-radius-md) / var(--ae-radius-lg); }',
      '  .spaced { border-radius: var( --ae-radius-md ); }',
      '}',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter((v) => v.rule === 'css-disallowed-radius'),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .docs-prose :not(pre) > code { border-radius: 0.375rem; }',
      '  .docs-prose img { border-radius: 0.5rem; }',
      '  .docs-prose blockquote { border-radius: 0 0.5rem 0.5rem 0; }',
      '  .glance-shim img { border-radius: 4px; }',
      '  .card { border-top-left-radius: 6px; }',
      '  .card2 { border-start-end-radius: var(--ae-radius-xl); }',
      '  .card3 { border-radius: var(--ae-radius-md, 4px); }',
      '  .card4 { border-radius: calc(var(--ae-radius-md) + 2px); }',
      '  .card5 { border-radius: 4px !important; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-disallowed-radius',
    );
    expect(hits.map((v) => `${v.line}:${v.message.match(/value "([^"]+)"/)?.[1]}`)).toEqual([
      '3:0.375rem',
      '4:0.5rem',
      '5:0.5rem',
      '5:0.5rem',
      '6:4px',
      '7:6px',
      '8:var(--ae-radius-xl)',
      '9:var(--ae-radius-md, 4px)',
      '10:calc(var(--ae-radius-md) + 2px)',
      '11:4px',
    ]);
  });

  it('enforces css-invalid-theme-selector allowing only dark and light values', () => {
    const allowed = [
      '@import "tailwindcss";',
      ':root[data-theme="dark"] { color-scheme: dark; }',
      ':root[data-theme=\'light\'] { color-scheme: light; }',
      '[data-theme=dark] { color-scheme: dark; }',
      '[DATA-THEME=LIGHT] { color-scheme: light; }',
      '[data-theme="Dark" i] { color-scheme: dark; }',
      '[data-theme="light" s] { color-scheme: light; }',
      '[data-theme] { color-scheme: dark; }',
      '[data-theme-mode="day"] { display: block; }',
      'a[title=\'[data-theme="day"]\'] { display: inline; }',
      '/* [data-theme="night"] */',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter(
        (v) => v.rule === 'css-invalid-theme-selector',
      ),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '[data-theme="day"] { color-scheme: light; }',
      ":root[data-theme='night'] { color-scheme: dark; }",
      '[data-theme=night] { color-scheme: dark; }',
      '[DATA-THEME="Midnight"] { color-scheme: dark; }',
      '[data-theme=""] { color-scheme: dark; }',
      ':where([data-theme="day"], [data-theme="dark"], [data-theme^="sepia"]) { color-scheme: light; }',
      '[data-theme=] { color-scheme: dark; }',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-invalid-theme-selector',
    );
    expect(hits.map((v) => `${v.line}:${v.message.match(/value "([^"]*)"/)?.[1]}`)).toEqual([
      '2:day',
      '3:night',
      '4:night',
      '5:Midnight',
      '6:',
      '7:day',
      '7:sepia',
      '8:',
    ]);
    expect(hits[0]?.message).toContain('dark');
    expect(hits[0]?.message).toContain('light');
  });

  it('enforces css-disallowed-easing on timing functions and shorthands without false positives', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@layer base {',
      '  .ok {',
      '    transition-timing-function: ease-out;',
      '    animation-timing-function: ease-in-out;',
      '    transition-timing-function: linear;',
      '    transition-timing-function: step-start;',
      '    animation-timing-function: step-end;',
      '    animation-timing-function: steps(4, end);',
      '    transition-timing-function: var(--ease-out);',
      '    transition-timing-function: var(--ease-in-out);',
      '    animation-timing-function: var(--ease-spring);',
      '    animation-timing-function: var(--ae-ease-spring);',
      '    transition-timing-function: inherit;',
      '    animation-timing-function: initial;',
      '    transition-timing-function: unset;',
      '    transition: opacity 200ms ease-out, transform 250ms var(--ease-spring);',
      '    animation: step-enter-forward 220ms var(--ease-out) both;',
      '    animation: my-ease-fade 200ms ease-in-out infinite;',
      '    animation: ease-enter 200ms linear both;',
      '    animation: release-pulse 2s steps(6) infinite;',
      '    animation: easeIn-custom 200ms ease-out both;',
      '    transition: --ease-in 200ms ease-out;',
      '  }',
      '}',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter(
        (v) => v.rule === 'css-disallowed-easing',
      ),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer base {',
      '  .bad {',
      '    transition-timing-function: ease;',
      '    transition-timing-function: ease-in;',
      '    transition-timing-function: cubic-bezier(0.22, 1, 0.36, 1);',
      '    animation-timing-function: EASE;',
      '    animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);',
      '    transition: opacity 200ms ease, transform 250ms ease-in;',
      '    animation: step-enter-forward 220ms cubic-bezier(0.22, 1, 0.36, 1) both;',
      '    transition:',
      '      color 150ms ease-out,',
      '      background-color 200ms ease !important;',
      '  }',
      '  .unclosed { transition-timing-function: cubic-bezier(0.22, 1; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-disallowed-easing',
    );
    expect(hits.map((v) => `${v.line}:${v.message.match(/easing "([^"]+)"/)?.[1]}`)).toEqual([
      '4:ease',
      '5:ease-in',
      '6:cubic-bezier(0.22, 1, 0.36, 1)',
      '7:EASE',
      '8:cubic-bezier(0.4, 0, 0.2, 1)',
      '9:ease',
      '9:ease-in',
      '10:cubic-bezier(0.22, 1, 0.36, 1)',
      '13:ease',
      '15:cubic-bezier(0.22, 1...',
    ]);
  });

  it('enforces css-disallowed-duration on transition-duration and animation durations', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@utility step-enter {',
      '  animation: step-enter 150ms var(--ease-out) both;',
      '}',
      '@layer components {',
      '  .ok {',
      '    animation-duration: 250ms, 0.15s, var(--default-transition-duration);',
      '    animation: fade 150ms ease-out 50ms both;',
      '    animation: none;',
      '    transition: color 150ms ease-out 50ms, opacity 250ms var(--ease-out);',
      '    transition: none;',
      '  }',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  .ok { transition-duration: 0ms; animation-duration: 0s; transition: color 0ms; }',
      '}',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter((v) => v.rule === 'css-disallowed-duration'),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer base {',
      '  body { transition-duration: 200ms; }',
      '  a { transition-duration: 150ms; }',
      '  span { transition: color 400ms ease-out; }',
      '}',
      '@utility step-enter {',
      '  animation: step-enter 220ms var(--ease-out) both;',
      '}',
      '.slow {',
      '  animation-duration: 0.4s, 300ms, 150ms;',
      '  animation: pulse 2s ease-out infinite;',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-disallowed-duration',
    );
    expect(hits.map((v) => v.line)).toEqual([3, 4, 5, 8, 11, 11, 12]);
  });

  it('enforces css-disallowed-font-size allowing 1 root html/:root scale, relative em on inline code, and .glance-shim', () => {
    const allowedHtml = [
      '@import "tailwindcss";',
      '@layer base {',
      '  html { font-size: 13px; }',
      '  code, pre, kbd, samp { font-size: 0.9em; }',
      '  .glance-shim table { font-size: 0.75rem; }',
      '}',
      '@layer utilities {',
      '  .glance-shim .size-h1 { font-size: 1.5rem; }',
      '}',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowedHtml).filter((v) => v.rule === 'css-disallowed-font-size'),
    ).toEqual([]);

    const allowedRoot = '@import "tailwindcss";\n:root { font-size: clamp(14px, 1.2vw, 20px); }\n';
    expect(
      lintSourceCss('app/src/index.css', allowedRoot).filter((v) => v.rule === 'css-disallowed-font-size'),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer base {',
      '  html { font-size: 14px; }',
      '  :root { font-size: 16px; }',
      '  body { font-size: 16px; }',
      '  html, body { font-size: 15px; }',
      '  p { font-size: 1rem; }',
      '  code { font-size: 14px; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-disallowed-font-size',
    );
    expect(hits.map((v) => v.line)).toEqual([4, 5, 6, 7, 8]);
  });

  it('enforces css-disallowed-focus-visible on outline overrides in app CSS', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@layer base {',
      '  a:focus-visible { text-decoration: underline; }',
      '  .x { outline: none; }',
      '}',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter((v) => v.rule === 'css-disallowed-focus-visible'),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '@layer base {',
      '  a:focus-visible,',
      '  button:focus-visible {',
      '    outline: 2px solid var(--ae-accent);',
      '    outline-offset: 2px;',
      '  }',
      '  .btn { &:focus-visible { outline-color: var(--ae-accent); } }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-disallowed-focus-visible',
    );
    expect(hits.map((v) => v.line)).toEqual([5, 6, 8]);
  });

  it('enforces css-tailwind-utility-override while allowing .glance-shim and app semantic class names', () => {
    const allowed = [
      '@import "tailwindcss";',
      '@layer utilities {',
      '  .glance-shim .gap-4 { gap: 4px; }',
      '  .glance-shim .flex { display: flex; }',
      '}',
      '@layer components {',
      '  .grid-pane { contain: strict; }',
      '  .flex-panel { display: flex; }',
      '  .text-editor { width: 100%; }',
      '}',
      '@layer theme { .flex { display: flex; } }',
    ].join('\n');
    expect(
      lintSourceCss('app/src/index.css', allowed).filter(
        (v) => v.rule === 'css-tailwind-utility-override',
      ),
    ).toEqual([]);

    const bad = [
      '@import "tailwindcss";',
      '.gap-4 { gap: 2px; }',
      '@layer components {',
      '  .flex { display: block; }',
      '  .grid { display: flex; }',
      '  .text-sm { line-height: 1.5; }',
      '  .items-center { align-items: start; }',
      '  .w-full { width: 90%; }',
      '  .rounded-lg { border-radius: var(--ae-radius-md); }',
      '  .bg-surface { background: var(--ae-canvas); }',
      '  .gap-1\\.5 { gap: 6px; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', bad).filter(
      (v) => v.rule === 'css-tailwind-utility-override',
    );
    expect(hits.map((v) => v.line)).toEqual([2, 4, 5, 6, 7, 8, 9, 10, 11]);
    expect(hits[0]?.message).toContain('.gap-4');
  });

  it('enforces css-undefined-var against locally defined vars, exported tokens, and ignores --tw-*', () => {
    const css = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .ok {',
      '    --local-gap: 0.5rem;',
      '    gap: var(--local-gap);',
      '    color: var(--ae-ink);',
      '    font-family: var(--font-mono);',
      '    box-shadow: var(--tw-shadow);',
      '  }',
      '  .bad {',
      '    color: var(--ae-does-not-exist);',
      '    @apply text-[var(--missing-apply-var)];',
      '  }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', css).filter(
      (v) => v.rule === 'css-undefined-var',
    );
    expect(hits.map((v) => v.line)).toEqual([11, 12]);
    expect(hits[0]?.message).toContain('--ae-does-not-exist');
    expect(hits[1]?.message).toContain('--missing-apply-var');
  });

  it('allows explicitly allowlisted runtime vars via allowedCssVars while flagging unlisted typos', () => {
    const css = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .event {',
      '    border-left-color: var(--event-color);',
      '    @apply text-[var(--event-ink)];',
      '    background: var(--event-colr);',
      '  }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', css, {
      allowedCssVars: [' --event-color ', '--event-ink'],
    }).filter((v) => v.rule === 'css-undefined-var');
    expect(hits.map((v) => v.line)).toEqual([6]);
    expect(hits[0]?.message).toContain('--event-colr');
  });

  it('supports isLibraryCss mode for web/ui/src/styles/prose.css while enforcing token and color checks', () => {
    const proseLike = [
      '@layer components {',
      '  .docs-prose h1 { font-size: 1.875rem; color: var(--ae-ink); }',
      '  .docs-prose a { transition-duration: var(--default-transition-duration); }',
      '  .docs-prose .bad-color { color: #ff0000; }',
      '  .docs-prose .bad-var { color: var(--ae-missing-prose-var); }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('web/ui/src/styles/prose.css', proseLike, {
      strictPrimitives: true,
      requireTailwindImport: false,
      isLibraryCss: true,
    });
    expect(hits.map((v) => `${v.line}:${v.rule}`)).toEqual([
      '4:css-color-literal',
      '5:css-undefined-var',
    ]);
    expect(extractCssVarDefinitions('/* --commented: 1; */ :root { --real: 2; }')).toEqual(['--real']);
    expect(extractIconNamesFromSource('export const x = 1;')).toEqual([]);
    expect(
      extractIconNamesFromSource(
        "const PATHS = {\n  foo: 'M0',\n  'bar-baz': 'M1',\n  \"qux\": 'M2',\n} as const;",
      ),
    ).toEqual(['bar-baz', 'foo', 'qux']);
  });

  it('enforces css-layout-viewport-vh for raw 100vh and h-screen/min-h-screen in @apply', () => {
    const css = [
      '@import "tailwindcss";',
      '@layer components {',
      '  .ok { height: 100dvh; min-height: calc(100dvh - 2rem); @apply h-dvh min-h-dvh; }',
      '  .bad-raw { height: 100vh; }',
      '  .bad-calc { min-height: calc(100vh - 4rem); }',
      '  .bad-apply { @apply h-screen md:min-h-screen max-h-[100vh]; }',
      '}',
    ].join('\n');
    const hits = lintSourceCss('app/src/index.css', css).filter(
      (v) => v.rule === 'css-layout-viewport-vh',
    );
    expect(hits.map((v) => v.line)).toEqual([4, 5, 6, 6, 6]);
  });
});

describe('lintCompiledCss', () => {
  it('allows color literals in :root/[data-theme]/@theme/@property and !important in prefers-reduced-motion', () => {
    const dist = [
      '@layer theme { :root, :host { --ae-media-ink: #ffffff; --ae-media-stage: #000000; --ae-dark-canvas: #181825; } }',
      '@property --tw-shadow-color { syntax: "*"; inherits: false; initial-value: #0000; }',
      '[data-theme="light"] { --ae-canvas: #eff1f5; }',
      'html.dark { --ae-ink: #cdd6f4; }',
      '@media (prefers-reduced-motion: reduce) { * { animation: none !important; transition: none !important; } }',
      '[data-motion=reduced],[data-motion=reduced] *,[data-motion=reduced] :before,[data-motion=reduced] :after { animation: none !important; transition: none !important; scroll-behavior: auto !important; }',
      '[data-motion="reduced"] *::before { animation: none !important; }',
      '[hidden]:where(:not([hidden=until-found])) { display: none !important; }',
      '*, ::backdrop { --tw-shadow: 0 0 #0000; --tw-ring-offset-color: #fff; }',
      '.bg-transparent { background-color: #0000; }',
      '.btn { color: var(--ae-ink); background-color: rgb(var(--ae-accent-rgb) / 0.2); }',
    ].join('\n');
    expect(lintCompiledCss('dist/styles.css', dist)).toEqual([]);
  });

  it('fails on raw color literals outside token blocks and !important outside reduced-motion', () => {
    const dist = [
      '.bad-color { color: #ff0088; background: rgb(12, 34, 56); }',
      '.bad-imp { display: block !important; }',
      '@media (min-width: 640px) { .also-bad { color: oklch(0.5 0.2 120); } }',
      '@media (prefers-reduced-motion: reduce) { .ok { animation: none !important; } }',
      '.no-colon',
    ].join('\n');
    const hits = lintCompiledCss('dist/app.css', dist);
    expect(hits.map((v) => `${v.line}:${v.rule}`)).toEqual([
      '1:dist-css-color-literal',
      '1:dist-css-color-literal',
      '2:dist-css-important',
      '3:dist-css-color-literal',
    ]);
  });
});
