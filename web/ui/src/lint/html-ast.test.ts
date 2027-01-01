// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { lintHtml } from './html-ast';

const CANONICAL_INIT_SCRIPT = `<script>(function(){var t=null;try{if(localStorage.getItem('aerial-theme-mode')==='auto'){t=window.matchMedia&&!window.matchMedia('(prefers-color-scheme: dark)').matches?'light':'dark';}}catch(_){}if(!t){try{var m=/(?:^|;\\s*)theme=(dark|light)(?=;|\\s|$)/.exec(document.cookie);if(m)t=m[1];}catch(_){}}if(!t){try{var s=localStorage.getItem('aerial-theme');if(s==='dark'||s==='light')t=s;}catch(_){}}if(!t){try{if(window.matchMedia&&!window.matchMedia('(prefers-color-scheme: dark)').matches)t='light';}catch(_){}}var r=t==='light'?'light':'dark';document.documentElement.dataset.theme=r;document.documentElement.style.colorScheme=r;})();</script>`;

describe('lintHtml', () => {
  it('passes clean HTML without theme-color meta or inline style blocks, ignoring scripts and comments', () => {
    const validSvg = encodeURIComponent('<svg><rect fill="#181825" stroke="#cba6f7"/></svg>');
    const b64Svg = Buffer.from('<svg><rect fill="#eff1f5"/></svg>').toString('base64');
    const html = [
      '<!doctype html>',
      '<html><head>',
      '<meta name="color-scheme" content="dark light">',
      '<meta name="description" content="Aerial">',
      `<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,${validSvg}">`,
      `<link rel="icon" type="image/svg+xml" href="data:image/svg+xml;base64,${b64Svg}">`,
      '<link rel="icon" href="./favicon.svg">',
      '<script>const x = "<link href=https://fonts.googleapis.com><style>body{color:red}</style>";</script>',
      CANONICAL_INIT_SCRIPT,
      '<!-- <link href="https://fonts.gstatic.com/x"> <meta name="theme-color" content="#211c30"> -->',
      '</head><body class="min-h-screen"><div id="root"></div><script type="module" src="/src/main.tsx"></script></body></html>',
    ].join('\n');
    expect(lintHtml('app/index.html', html)).toEqual([]);
  });

  it('flags formerly-allowed theme-color hexes and 1-line FOUC style blocks', () => {
    const html = [
      '<!doctype html><html><head>',
      '<meta name="color-scheme" content="dark light">',
      '<meta name="theme-color" content="#181825">',
      '<meta name="theme-color" content="#eff1f5">',
      '<style>:root { color-scheme: dark; background: #181825; } :root[data-theme="light"] { color-scheme: light; background: #eff1f5; }</style>',
      '<style>:root { color-scheme: dark; background: #181825; }</style>',
      '</head><body></body></html>',
    ].join('\n');
    const hits = lintHtml('app/index.html', html);
    const rules = hits.map((v) => v.rule);
    expect(rules.filter((r) => r === 'html-theme-color')).toHaveLength(2);
    expect(rules.filter((r) => r === 'html-style-tag')).toHaveLength(2);
  });

  it('flags external font hosts, bad/missing theme-color, body backdrop, stale favicon hexes, and style blocks', () => {
    const staleSvg = encodeURIComponent('<svg><rect fill="#211c30"/></svg>');
    const html = [
      '<!doctype html><html><head>',
      '<meta name="color-scheme" content="dark light">',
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
    expect(hits.some((v) => v.line === 4 && v.rule === 'html-external-font')).toBe(true);
  });

  it('flags static data-theme on html, missing color-scheme, and missing/out-of-order theme init script', () => {
    const staticTheme = '<!doctype html><html data-theme="dark"><head><meta name="color-scheme" content="dark light"></head><body></body></html>';
    expect(lintHtml('app/index.html', staticTheme).map((v) => v.rule)).toEqual(['html-static-theme']);

    const missingColorScheme = '<!doctype html><html><head></head><body></body></html>';
    expect(lintHtml('app/index.html', missingColorScheme).map((v) => v.rule)).toEqual(['html-missing-color-scheme']);

    const missingInit = '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body><script type="module" src="/src/main.tsx"></script></body></html>';
    expect(lintHtml('app/index.html', missingInit).map((v) => v.rule)).toEqual(['html-missing-theme-init']);

    const wrongOrderInit = '<!doctype html><html><head><meta name="color-scheme" content="dark light"><script>document.cookie; localStorage.getItem("aerial-theme-mode") === "auto"; localStorage.getItem("aerial-theme"); matchMedia("(prefers-color-scheme: dark)");</script></head><body><script type="module" src="/src/main.tsx"></script></body></html>';
    expect(lintHtml('app/index.html', wrongOrderInit).map((v) => v.rule)).toEqual(['html-missing-theme-init']);
  });

  it('handles unquoted/boolean attributes, stray < characters, and multiline tags cleanly', () => {
    const html = '<!doctype html><html><head><meta name="color-scheme" content="dark light"><meta disabled name\n =\n \'description\' content = ok></head><body class=""> < 3</body></html>';
    expect(lintHtml('app/index.html', html)).toEqual([]);
    expect(lintHtml('app/index.html', '<!-- unclosed')).toEqual([]);
    expect(lintHtml('app/index.html', '<script>var x = 1')).toEqual([]);
    expect(lintHtml('app/index.html', '<style>body{color:red}')).toHaveLength(1);
    expect(lintHtml('app/index.html', '<link rel="icon" href="data:image/svg+xml;base64,!!!">')).toEqual([]);
    expect(lintHtml('app/index.html', '<div a="1"')).toEqual([]);
    expect(lintHtml('app/index.html', '<link rel="stylesheet" href="./app.css"><link>')).toEqual([]);
    expect(lintHtml('app/index.html', '<body></body><body class="foo bar"></body>')).toEqual([]);
  });

  it('enforces html-viewport rules for user-scalable, maximum-scale, and viewport-fit=cover', () => {
    const valid = [
      '<!doctype html><html><head>',
      '<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">',
      '<meta name="color-scheme" content="dark light">',
      '</head><body></body></html>',
    ].join('\n');
    expect(lintHtml('app/index.html', valid)).toEqual([]);

    const badZoom = [
      '<!doctype html><html><head>',
      '<meta name="viewport" content="width=device-width, initial-scale=1.0, user-scalable=no, maximum-scale=1.0">',
      '<meta name="color-scheme" content="dark light">',
      '</head><body></body></html>',
    ].join('\n');
    expect(lintHtml('app/index.html', badZoom).map((v) => v.rule)).toEqual([
      'html-viewport',
      'html-viewport',
      'html-viewport',
    ]);

    const maxScaleOne = '<!doctype html><html><head><meta name="viewport" content="width=device-width, maximum-scale=1, viewport-fit=cover"><meta name="color-scheme" content="dark light"></head><body></body></html>';
    expect(lintHtml('app/index.html', maxScaleOne).map((v) => v.rule)).toEqual(['html-viewport']);

    const userScalableZero = '<meta name="viewport" content="width=device-width, user-scalable=0">';
    expect(lintHtml('frag.html', userScalableZero).map((v) => v.rule)).toEqual(['html-viewport']);

    const okZoom = '<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1.0, maximum-scale=2, viewport-fit=cover, bare-flag"><meta name="color-scheme" content="dark light"></head><body></body></html>';
    expect(lintHtml('app/index.html', okZoom)).toEqual([]);

    const missingFit = '<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1.0"><meta name="color-scheme" content="dark light"></head><body></body></html>';
    expect(lintHtml('app/index.html', missingFit).map((v) => v.rule)).toEqual(['html-viewport']);

    const bareViewport = '<!doctype html><html><head><meta name="viewport"><meta name="color-scheme" content="dark light"></head><body></body></html>';
    expect(lintHtml('app/index.html', bareViewport).map((v) => v.rule)).toEqual(['html-viewport']);
  });

  it('extends html-missing-theme-init to non-module docs referencing theme and enforces html-theme-color-scheme-sync', () => {
    const nonModuleScriptRef = '<!doctype html><html><head><meta name="color-scheme" content="dark light"><script>document.documentElement.dataset.theme="dark";</script></head><body></body></html>';
    expect(lintHtml('app/index.html', nonModuleScriptRef).map((v) => v.rule)).toEqual([
      'html-missing-theme-init',
    ]);

    const nonModuleAttrRef = '<!doctype html><html><head><meta name="color-scheme" content="dark light"><script src="/aerial-theme.js"></script></head><body></body></html>';
    expect(lintHtml('app/index.html', nonModuleAttrRef).map((v) => v.rule)).toEqual([
      'html-missing-theme-init',
    ]);

    const nonModuleDivRef = '<!doctype html><html><head><meta name="color-scheme" content="dark light"></head><body><div data-theme="dark"></div></body></html>';
    expect(lintHtml('app/index.html', nonModuleDivRef).map((v) => v.rule)).toEqual([
      'html-missing-theme-init',
    ]);

    const initWithoutColorScheme = `<script>(function(){var t=null;if(localStorage.getItem('aerial-theme-mode')==='auto'){t='dark';}if(!t){document.cookie;}if(!t){localStorage.getItem('aerial-theme');}if(!t){window.matchMedia('(prefers-color-scheme: dark)');}document.documentElement.dataset.theme=t;})();</script>`;
    const missingSync = `<!doctype html><html><head><meta name="color-scheme" content="dark light">${initWithoutColorScheme}</head><body><script type="module" src="/src/main.tsx"></script></body></html>`;
    expect(lintHtml('app/index.html', missingSync).map((v) => v.rule)).toEqual([
      'html-theme-color-scheme-sync',
    ]);

    const initWithSetProperty = `<script>(function(){var t=null;if(localStorage.getItem('aerial-theme-mode')==='auto'){t='dark';}if(!t){document.cookie;}if(!t){localStorage.getItem('aerial-theme');}if(!t){window.matchMedia('(prefers-color-scheme: dark)');}document.documentElement.dataset.theme=t;document.documentElement.style.setProperty('color-scheme', t);})();</script>`;
    const withSetProperty = `<!doctype html><html><head><meta name="color-scheme" content="dark light">${initWithSetProperty}</head><body></body></html>`;
    expect(lintHtml('app/index.html', withSetProperty)).toEqual([]);
  });
});
