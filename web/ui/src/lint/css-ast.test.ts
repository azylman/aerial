// @vitest-environment node
import { describe, expect, it } from 'vitest';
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
      '}',
      '.my-body { background-image: radial-gradient(circle, var(--ae-accent), transparent); }',
      '.valid-apply { @apply flex items-center text-[var(--ae-ink)] cat-pillar; }',
      '@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }',
    ].join('\n');
    expect(lintSourceCss('app/src/index.css', css)).toEqual([]);
  });

  it('requires @import "tailwindcss"; by default and allows opting out', () => {
    const css = '@import "tailwindcss/theme.css" layer(theme);\n';
    expect(lintSourceCss('app/src/index.css', css).map((v) => v.rule)).toContain(
      'css-tailwind-import',
    );
    expect(lintSourceCss('app/src/index.css', css, { requireTailwindImport: false })).toEqual([]);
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
    expect(lintSourceCss('b.css', '@import "tailwindcss";\n.a { color: #123456; }\n@media (min-width: 1px) { .b { @apply flex; } }')).toHaveLength(1);
    expect(lintSourceCss('c.css', '@import "tailwindcss";\n.a { @apply bg-[#ff0000] !important hover:!block; }').some((v) => v.rule === 'css-important')).toBe(true);
    expect(lintCompiledCss('d.css', '@media (prefers-reduced-motion: reduce) { .a { color: #ff0000; } } .b { border-color: #0000 1px; } .c { color: #0000; }')).toHaveLength(2);
    expect(lintCompiledCss('d2.css', 'html.light { --x: #111; } .dark { --y: #222; } .light { --z: #333; } { color: var(--ae-ink); }')).toEqual([]);
    expect(lintSourceCss('e.css', '@import "tailwindcss";\n.x { content: "unclosed')).toEqual([]);
    expect(lintSourceCss('f.css', '@import "tailwindcss";\n.a { --bad: 1; }\n@media screen { @apply flex; }\n.b .ae-foo { color: var(--ae-ink); }').some((v) => v.rule === 'css-ae-override')).toBe(true);
  });
});

describe('lintCompiledCss', () => {
  it('allows color literals in :root/[data-theme]/@theme/@property and !important in prefers-reduced-motion', () => {
    const dist = [
      '@layer theme { :root, :host { --color-white: #ffffff; --ae-dark-canvas: #171324; } }',
      '@property --tw-shadow-color { syntax: "*"; inherits: false; initial-value: #0000; }',
      '[data-theme="light"] { --ae-canvas: #ebe5da; }',
      'html.dark { --ae-ink: #f8f8f2; }',
      '@media (prefers-reduced-motion: reduce) { * { animation: none !important; transition: none !important; } }',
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
