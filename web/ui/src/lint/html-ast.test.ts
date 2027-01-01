// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { lintHtml } from './html-ast';

describe('lintHtml', () => {
  it('passes clean HTML without theme-color meta or inline style blocks, ignoring scripts and comments', () => {
    const validSvg = encodeURIComponent('<svg><rect fill="#181825" stroke="#cba6f7"/></svg>');
    const b64Svg = Buffer.from('<svg><rect fill="#eff1f5"/></svg>').toString('base64');
    const html = [
      '<!doctype html>',
      '<html><head>',
      '<meta name="description" content="Aerial">',
      `<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,${validSvg}">`,
      `<link rel="icon" type="image/svg+xml" href="data:image/svg+xml;base64,${b64Svg}">`,
      '<link rel="icon" href="./favicon.svg">',
      '<script>const x = "<link href=https://fonts.googleapis.com><style>body{color:red}</style>";</script>',
      '<!-- <link href="https://fonts.gstatic.com/x"> <meta name="theme-color" content="#211c30"> -->',
      '</head><body class="min-h-screen"><div id="root"></div></body></html>',
    ].join('\n');
    expect(lintHtml('app/index.html', html)).toEqual([]);
  });

  it('flags formerly-allowed theme-color hexes and 1-line FOUC style blocks', () => {
    const html = [
      '<!doctype html><html><head>',
      '<meta name="theme-color" content="#181825">',
      '<meta name="theme-color" content="#eff1f5">',
      '<meta name="theme-color" content="#EFF1F5">',
      '<style>:root { color-scheme: dark; background: #181825; } :root[data-theme="light"] { color-scheme: light; background: #eff1f5; }</style>',
      '<style>:root { color-scheme: dark; background: #181825; }</style>',
      '</head><body></body></html>',
    ].join('\n');
    const hits = lintHtml('app/index.html', html);
    const rules = hits.map((v) => v.rule);
    expect(rules.filter((r) => r === 'html-theme-color')).toHaveLength(3);
    expect(rules.filter((r) => r === 'html-style-tag')).toHaveLength(2);
  });

  it('flags external font hosts, bad/missing theme-color, body backdrop, stale favicon hexes, and style blocks', () => {
    const staleSvg = encodeURIComponent('<svg><rect fill="#211c30"/></svg>');
    const html = [
      '<!doctype html><html><head>',
      '<link\n  href="https://fonts.googleapis.com/css2?family=Inter"\n>',
      '<link href="https://fonts.gstatic.com">',
      `<link rel="icon" href="data:image/svg+xml,${staleSvg}">`,
      '<link rel="icon" href="data:image/svg+xml">',
      '<meta name="theme-color" content="#211c30">',
      '<meta content=purple name=theme-color>',
      '<meta name="theme-color">',
      '<style>body { color: red; }</style>',
      '<style>\n:root { color-scheme: dark; background: #181825; }\n</style>',
      '<link rel="icon" href="data:image/svg+xml,%E0%A4%A#123456">',
      '</head><body class="min-h-screen ae-ambient-backdrop"></body></html>',
    ].join('\n');

    const hits = lintHtml('app/index.html', html);
    const rules = hits.map((v) => v.rule);
    expect(rules.filter((r) => r === 'html-external-font')).toHaveLength(2);
    expect(rules.filter((r) => r === 'html-favicon-hex')).toHaveLength(2);
    expect(rules.filter((r) => r === 'html-theme-color')).toHaveLength(3);
    expect(rules.filter((r) => r === 'html-style-tag')).toHaveLength(2);
    expect(rules.filter((r) => r === 'html-body-backdrop')).toHaveLength(1);
    expect(hits.some((v) => v.line === 3 && v.rule === 'html-external-font')).toBe(true);
  });

  it('handles unquoted/boolean attributes, stray < characters, and multiline tags cleanly', () => {
    const html = '<!doctype html><html><head><meta disabled name\n =\n \'description\' content = ok></head><body class=""> < 3</body></html>';
    expect(lintHtml('app/index.html', html)).toEqual([]);
    expect(lintHtml('app/index.html', '<!-- unclosed')).toEqual([]);
    expect(lintHtml('app/index.html', '<script>var x = 1')).toEqual([]);
    expect(lintHtml('app/index.html', '<style>body{color:red}')).toHaveLength(1);
    expect(lintHtml('app/index.html', '<link rel="icon" href="data:image/svg+xml;base64,!!!">')).toEqual([]);
    expect(lintHtml('app/index.html', '<div a="1"')).toEqual([]);
    expect(lintHtml('app/index.html', '<link rel="stylesheet" href="./app.css"><link>')).toEqual([]);
    expect(lintHtml('app/index.html', '<body></body><body class="foo bar"></body>')).toEqual([]);
  });
});
