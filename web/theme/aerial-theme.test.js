'use strict';

// Unit tests for the shared theme script: node --test web/theme/aerial-theme.test.js
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const theme = require('./aerial-theme.js');

const SOURCE = fs.readFileSync(path.join(__dirname, 'aerial-theme.js'), 'utf8');
const FONTS = fs.readFileSync(path.join(__dirname, 'aerial-fonts.css'), 'utf8');
const TOKENS = fs.readFileSync(path.join(__dirname, 'aerial-tokens.css'), 'utf8');

test('parseThemeCookie', async (t) => {
  const tests = [
    { name: 'single dark entry', cookie: 'theme=dark', want: 'dark' },
    { name: 'single light entry among others', cookie: 'a=1; theme=light; b=2', want: 'light' },
    { name: 'first entry wins over a later one', cookie: 'theme=light; theme=dark', want: 'light' },
    { name: 'invalid first value is skipped like Gatus', cookie: 'theme=sepia; theme=dark', want: 'dark' },
    { name: 'suffix-named cookie does not count', cookie: 'xtheme=light; theme=dark', want: 'dark' },
    { name: 'longer value is not a match', cookie: 'theme=darker', want: null },
    { name: 'empty value', cookie: 'theme=', want: null },
    { name: 'no theme cookie', cookie: 'session=abc', want: null },
    { name: 'empty string', cookie: '', want: null },
    { name: 'non-string input', cookie: undefined, want: null },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      assert.equal(theme.parseThemeCookie(tc.cookie), tc.want);
    });
  }
});

test('countThemeCookies', async (t) => {
  const tests = [
    { name: 'none', cookie: 'a=1; b=2', want: 0 },
    { name: 'one', cookie: 'a=1; theme=dark', want: 1 },
    { name: 'two including an invalid value', cookie: 'theme=dark; a=1; theme=bogus', want: 2 },
    { name: 'suffix-named cookie ignored', cookie: 'xtheme=dark; theme=light', want: 1 },
    { name: 'empty string', cookie: '', want: 0 },
    { name: 'non-string input', cookie: null, want: 0 },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      assert.equal(theme.countThemeCookies(tc.cookie), tc.want);
    });
  }
});

test('candidateCookieDomains', async (t) => {
  const tests = [
    { name: 'deep host under a two-label suffix', host: 'a.b.example.co.uk', want: ['co.uk', 'example.co.uk', 'b.example.co.uk', 'a.b.example.co.uk'] },
    { name: 'subdomain', host: 'app.example.com', want: ['example.com', 'app.example.com'] },
    { name: 'apex', host: 'example.com', want: ['example.com'] },
    { name: 'trailing dot and upper case', host: 'App.Example.COM.', want: ['example.com', 'app.example.com'] },
    { name: 'single label', host: 'intranet', want: [] },
    { name: 'localhost', host: 'localhost', want: [] },
    { name: 'IPv4', host: '192.0.2.20', want: [] },
    { name: 'IPv6', host: '[::1]', want: [] },
    { name: 'empty', host: '', want: [] },
    { name: 'non-string', host: undefined, want: [] },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      assert.deepEqual(theme.candidateCookieDomains(tc.host), tc.want);
    });
  }
});

test('themeCookieDomain', async (t) => {
  const tests = [
    { name: 'skips a rejected public suffix', host: 'a.b.example.co.uk', accepted: ['example.co.uk', 'b.example.co.uk'], want: 'example.co.uk' },
    { name: 'takes the apex of a subdomain', host: 'status.example.com', accepted: ['example.com', 'status.example.com'], want: 'example.com' },
    { name: 'falls back to host-only when nothing sticks', host: 'status.example.com', accepted: [], want: '' },
    { name: 'host-only for localhost', host: 'localhost', accepted: ['localhost'], want: '' },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      assert.equal(theme.themeCookieDomain(tc.host, (d) => tc.accepted.includes(d)), tc.want);
    });
  }
});

test('serializeThemeCookie', async (t) => {
  const tests = [
    { name: 'dark on a shared domain over https', args: ['dark', 'example.com', true], want: 'theme=dark; path=/; max-age=31536000; samesite=lax; domain=example.com; secure' },
    { name: 'light host-only over http', args: ['light', '', false], want: 'theme=light; path=/; max-age=31536000; samesite=lax' },
    { name: 'light on a shared domain over http', args: ['light', 'example.org', false], want: 'theme=light; path=/; max-age=31536000; samesite=lax; domain=example.org' },
    { name: 'rejects an unknown theme', args: ['sepia', 'example.com', true], wantErr: true },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      if (tc.wantErr) {
        assert.throws(() => theme.serializeThemeCookie(...tc.args), TypeError);
      } else {
        assert.equal(theme.serializeThemeCookie(...tc.args), tc.want);
      }
    });
  }
});

test('resolveTheme', async (t) => {
  const tests = [
    { name: 'cookie beats stored and media', input: { cookie: 'theme=light', stored: 'dark', prefersDark: true }, want: 'light' },
    { name: 'stored beats media', input: { cookie: '', stored: 'light', prefersDark: true }, want: 'light' },
    { name: 'invalid stored falls through to media light', input: { cookie: 'a=1', stored: 'sepia', prefersDark: false }, want: 'light' },
    { name: 'media dark', input: { cookie: '', stored: null, prefersDark: true }, want: 'dark' },
    { name: 'unknown media defaults dark', input: { cookie: '', stored: null }, want: 'dark' },
    { name: 'no input defaults dark', input: undefined, want: 'dark' },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      assert.equal(theme.resolveTheme(tc.input), tc.want);
    });
  }
});

test('aerial-tokens.css RGB triplets match their hex colours', () => {
  // Every literal hex primitive has a -rgb twin for rgb(var(--x) / a) consumers; derive the
  // triplet from the hex so the two can never drift apart.
  const hexDecls = [...TOKENS.matchAll(/(--ae-(?:dark|light)-[a-z-]+):\s*#([0-9a-f]{6});/g)];
  assert.ok(hexDecls.length > 0, 'expected hex primitives in aerial-tokens.css');
  for (const [, prop, hex] of hexDecls) {
    const want = [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(' ');
    const m = new RegExp(`${prop}-rgb:\\s*([^;]+);`).exec(TOKENS);
    assert.ok(m, `${prop}-rgb is missing`);
    assert.equal(m[1].trim(), want, `${prop}-rgb should match #${hex}`);
  }
});

test('aerial-tokens.css defines frosted glass, soft surface, and ambient backdrop tokens for dark and light themes', () => {
  const darkBlock = TOKENS.match(/:root,\s*:root\[data-theme="dark"\],\s*html\.dark,\s*\[data-theme="dark"\]\s*\{([^}]*)\}/);
  const lightBlock = TOKENS.match(/:root\[data-theme="light"\],\s*html\.light,\s*\[data-theme="light"\]\s*\{([^}]*)\}/);
  assert.ok(darkBlock, 'expected dark semantic block in aerial-tokens.css');
  assert.ok(lightBlock, 'expected light semantic block in aerial-tokens.css');

  assert.match(TOKENS, /--ae-ease-spring:\s*cubic-bezier\([^)]+\);/, '--ae-ease-spring is missing');

  const requiredTokens = [
    '--ae-accent-solid',
    '--ae-accent-solid-hover',
    '--ae-accent-fg',
    '--ae-accent-soft',
    '--ae-ok-soft',
    '--ae-info-soft',
    '--ae-warn-soft',
    '--ae-danger-soft',
    '--ae-glass-card',
    '--ae-glass-hairline',
    '--ae-glass-inset',
    '--ae-glass-highlight',
    '--ae-glass-shadow',
    '--ae-glass-shadow-sm',
    '--ae-glass-toolbar-bg',
    '--ae-glass-toolbar-border',
    '--ae-glass-toolbar-shadow',
    '--ae-glass-dialog-bg',
    '--ae-glass-dialog-border',
    '--ae-glass-dialog-shadow',
    '--ae-glass-specular-highlight',
    '--ae-control-primary-bg',
    '--ae-control-primary-bg-hover',
    '--ae-control-primary-border',
    '--ae-control-primary-shadow',
    '--ae-control-primary-shadow-hover',
    '--ae-control-danger-bg',
    '--ae-control-danger-border',
    '--ae-control-danger-shadow',
    '--ae-control-secondary-bg',
    '--ae-control-secondary-bg-hover',
    '--ae-control-secondary-border',
    '--ae-control-secondary-border-hover',
    '--ae-control-secondary-shadow',
    '--ae-control-track-bg',
    '--ae-control-track-border',
    '--ae-control-segment-bg',
    '--ae-control-segment-border',
    '--ae-control-segment-shadow',
    '--ae-control-switch-bg',
    '--ae-control-switch-border',
    '--ae-control-switch-checked-bg',
    '--ae-control-switch-checked-border',
    '--ae-control-switch-checked-shadow',
    '--ae-control-thumb-bg',
    '--ae-control-thumb-shadow',
    '--ae-control-slider-thumb-bg',
    '--ae-control-slider-thumb-bg-drag',
    '--ae-control-slider-thumb-border',
    '--ae-control-slider-thumb-shadow',
    '--ae-control-slider-thumb-shadow-drag',
    '--ae-control-well-bg',
    '--ae-control-well-border',
    '--ae-control-well-shadow',
    '--ae-control-fill-rim',
    '--ae-control-fill-sheen',
    '--ae-control-fill-glow-alpha',
    '--ae-control-fill-glow-sm-alpha',
    '--ae-ambient-backdrop',
  ];

  for (const [themeName, block] of [
    ['dark', darkBlock[1]],
    ['light', lightBlock[1]],
  ]) {
    for (const token of requiredTokens) {
      const m = new RegExp(`${token}:\\s*([^;]+);`).exec(block);
      assert.ok(m, `${token} is missing from ${themeName} semantic block`);
      assert.ok(m[1].trim().length > 0, `${token} in ${themeName} semantic block must be non-empty`);
    }
  }
});

const srgbToLin = (c) => {
  const v = c / 255;
  return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
};
const rgbLuminance = ([r, g, b]) => 0.2126 * srgbToLin(r) + 0.7152 * srgbToLin(g) + 0.0722 * srgbToLin(b);
const contrastRatioRgb = (a, b) => {
  const la = rgbLuminance(a);
  const lb = rgbLuminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
};
const blendRgb = (fg, alpha, bg) => fg.map((v, i) => v * alpha + bg[i] * (1 - alpha));
const parseHexRgb = (hex) => [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16));
const resolveHexToken = (name, seen = new Set()) => {
  assert.ok(!seen.has(name), `cyclic CSS variable reference: ${name}`);
  seen.add(name);
  const hexMatch = new RegExp(`${name}:\\s*#([0-9a-f]{6});`, 'i').exec(TOKENS);
  if (hexMatch) return hexMatch[1].toLowerCase();
  const refMatch = new RegExp(`${name}:\\s*var\\((--[a-z0-9-]+)\\);`, 'i').exec(TOKENS);
  assert.ok(refMatch, `${name} token is missing`);
  return resolveHexToken(refMatch[1], seen);
};
const resolveRgbTriplet = (name, seen = new Set()) => {
  assert.ok(!seen.has(name), `cyclic CSS variable reference: ${name}`);
  seen.add(name);
  const literal = new RegExp(`${name}:\\s*([0-9]+)\\s+([0-9]+)\\s+([0-9]+);`).exec(TOKENS);
  if (literal) return [Number(literal[1]), Number(literal[2]), Number(literal[3])];
  const refMatch = new RegExp(`${name}:\\s*var\\((--[a-z0-9-]+)\\);`, 'i').exec(TOKENS);
  assert.ok(refMatch, `${name} token is missing`);
  return resolveRgbTriplet(refMatch[1], seen);
};
const parseColorExpr = (expr, mode) => {
  const hexMatch = /^#([0-9a-f]{6})$/i.exec(expr.trim());
  if (hexMatch) return { rgb: parseHexRgb(hexMatch[1]), alpha: 1 };
  const rgbMatch = /^rgb\(\s*([^/]+?)\s*\/\s*([0-9.]+)\s*\)$/i.exec(expr.trim());
  assert.ok(rgbMatch, `unsupported color expression: ${expr}`);
  const ch = rgbMatch[1].trim();
  const alpha = parseFloat(rgbMatch[2]);
  const varMatch = /^var\(--ae-([a-z-]+)-rgb\)$/.exec(ch);
  if (varMatch) {
    return { rgb: resolveRgbTriplet(`--ae-${mode}-${varMatch[1]}-rgb`), alpha };
  }
  const nums = ch.split(/\s+/).map(Number);
  assert.equal(nums.length, 3, `expected 3 RGB channels in ${expr}`);
  return { rgb: nums, alpha };
};
const semanticBlocks = () => {
  const darkBlock = TOKENS.match(/:root,\s*:root\[data-theme="dark"\],\s*html\.dark,\s*\[data-theme="dark"\]\s*\{([^}]*)\}/);
  const lightBlock = TOKENS.match(/:root\[data-theme="light"\],\s*html\.light,\s*\[data-theme="light"\]\s*\{([^}]*)\}/);
  assert.ok(darkBlock && lightBlock, 'expected dark and light semantic blocks');
  return { dark: darkBlock[1], light: lightBlock[1] };
};
const readBlockProp = (block, prop, mode) => {
  const m = new RegExp(`${prop}:\\s*([^;]+);`).exec(block);
  assert.ok(m, `${prop} is missing from ${mode} semantic block`);
  return m[1].trim();
};

test('aerial-tokens.css text, status, and solid accent pairs meet WCAG AA 4.5:1 contrast', () => {
  const assertAA = (fgName, bgName) => {
    const fg = resolveHexToken(fgName);
    const bg = resolveHexToken(bgName);
    const ratio = contrastRatioRgb(parseHexRgb(fg), parseHexRgb(bg));
    assert.ok(ratio >= 4.5, `${fgName} (#${fg}) on ${bgName} (#${bg}) contrast ${ratio.toFixed(2)}:1 is below 4.5:1`);
  };

  for (const mode of ['dark', 'light']) {
    for (const bgToken of [`--ae-${mode}-accent-solid`, `--ae-${mode}-accent-solid-hover`]) {
      assertAA(`--ae-${mode}-accent-fg`, bgToken);
    }
    for (const textToken of [`--ae-${mode}-ink`, `--ae-${mode}-ink-muted`]) {
      for (const bgToken of [`--ae-${mode}-canvas`, `--ae-${mode}-surface`, `--ae-${mode}-surface-elevated`]) {
        assertAA(textToken, bgToken);
      }
    }
    for (const role of ['accent', 'ok', 'info', 'warn', 'danger']) {
      const bgs = mode === 'light' ? ['canvas', 'surface', 'surface-elevated'] : ['canvas', 'surface'];
      for (const bg of bgs) {
        assertAA(`--ae-${mode}-${role}`, `--ae-${mode}-${bg}`);
      }
    }
  }

  const blocks = semanticBlocks();
  for (const mode of ['dark', 'light']) {
    for (const role of ['accent', 'ok', 'info', 'warn', 'danger']) {
      const fgHex = resolveHexToken(`--ae-${mode}-${role}`);
      const fg = parseHexRgb(fgHex);
      const soft = parseColorExpr(readBlockProp(blocks[mode], `--ae-${role}-soft`, mode), mode);
      for (const bg of ['canvas', 'surface', 'surface-elevated']) {
        const baseHex = resolveHexToken(`--ae-${mode}-${bg}`);
        const composited = blendRgb(soft.rgb, soft.alpha, parseHexRgb(baseHex));
        const ratio = contrastRatioRgb(fg, composited);
        assert.ok(
          ratio >= 4.5,
          `--ae-${mode}-${role} (#${fgHex}) on --ae-${role}-soft over --ae-${mode}-${bg} (#${baseHex}) contrast ${ratio.toFixed(2)}:1 is below 4.5:1`,
        );
      }
    }
  }

  assert.notEqual(
    resolveHexToken('--ae-dark-ink-muted'),
    resolveHexToken('--ae-dark-mauve'),
    'dark muted ink must stay distinct from dark accent so hover states remain visible',
  );
});

test('aerial-tokens.css switch thumb meets WCAG 1.4.11 3:1 contrast against track in all states and themes', () => {
  const blocks = semanticBlocks();

  for (const [mode, block] of Object.entries(blocks)) {
    const thumb = parseColorExpr(readBlockProp(block, '--ae-control-thumb-bg', mode), mode);
    assert.equal(thumb.alpha, 1, `${mode} thumb colour must be opaque`);
    const bgs = {
      canvas: parseHexRgb(resolveHexToken(`--ae-${mode}-canvas`)),
      surface: parseHexRgb(resolveHexToken(`--ae-${mode}-surface`)),
      'surface-elevated': parseHexRgb(resolveHexToken(`--ae-${mode}-surface-elevated`)),
    };
    for (const [state, prop] of [
      ['unchecked', '--ae-control-switch-bg'],
      ['checked', '--ae-control-switch-checked-bg'],
    ]) {
      const trackSpec = parseColorExpr(readBlockProp(block, prop, mode), mode);
      for (const [bgName, bg] of Object.entries(bgs)) {
        const track = blendRgb(trackSpec.rgb, trackSpec.alpha, bg);
        const ratio = contrastRatioRgb(thumb.rgb, track);
        assert.ok(
          ratio >= 3.0,
          `${mode} ${state} switch thumb on ${bgName} contrast ${ratio.toFixed(2)}:1 is below 3.0:1`,
        );
      }
    }
    const sliderBorderSpec = parseColorExpr(readBlockProp(block, '--ae-control-slider-thumb-border', mode), mode);
    for (const [bgName, bg] of Object.entries(bgs)) {
      const border = blendRgb(sliderBorderSpec.rgb, sliderBorderSpec.alpha, bg);
      const ratio = contrastRatioRgb(border, bg);
      assert.ok(
        ratio >= 3.0,
        `${mode} slider thumb border on ${bgName} contrast ${ratio.toFixed(2)}:1 is below 3.0:1`,
      );
    }
  }
});

// A minimal cookie jar: Domain cookies are rejected for public suffixes or foreign hosts, an
// overwrite keeps the original position (Chrome keeps the creation time), and the getter lists
// entries oldest first.
function fakeBrowser(hostname, protocol, preset, publicSuffixes) {
  const jar = [];
  const writes = [];
  const listeners = {};
  const store = new Map();
  const put = (name, value, domain) => {
    const existing = jar.find((c) => c.name === name && c.domain === domain);
    if (existing) existing.value = value;
    else jar.push({ name, value, domain });
  };
  for (const c of preset) put(c.name, c.value, c.domain);
  const document = {
    visibilityState: 'visible',
    get cookie() {
      return jar.map((c) => `${c.name}=${c.value}`).join('; ');
    },
    set cookie(str) {
      writes.push(str);
      const [pair, ...attrs] = str.split(';').map((s) => s.trim());
      const eq = pair.indexOf('=');
      const name = pair.slice(0, eq);
      const value = pair.slice(eq + 1);
      let domain = '';
      let expire = false;
      for (const a of attrs) {
        const [k, v] = a.split('=');
        if (k.toLowerCase() === 'domain') domain = v;
        if (k.toLowerCase() === 'max-age' && v === '0') expire = true;
      }
      if (domain && (publicSuffixes.includes(domain) || !(hostname === domain || hostname.endsWith(`.${domain}`)))) return;
      if (expire) {
        const idx = jar.findIndex((c) => c.name === name && c.domain === domain);
        if (idx !== -1) jar.splice(idx, 1);
        return;
      }
      put(name, value, domain);
    },
    addEventListener(type, fn) {
      (listeners[type] ||= []).push(fn);
    },
    removeEventListener() {},
  };
  const window = {
    document,
    location: { hostname, protocol },
    localStorage: { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, String(v)) },
    matchMedia: () => ({ matches: true }),
    addEventListener(type, fn) {
      (listeners[type] ||= []).push(fn);
    },
    removeEventListener() {},
  };
  vm.runInNewContext(SOURCE, { window });
  return { api: window.AerialTheme, jar, writes, store, listeners, document };
}

test('browser runtime set()', async (t) => {
  const tests = [
    {
      name: 'writes the shared domain cookie and storage signal, then notifies',
      host: 'console.example.com',
      protocol: 'https:',
      preset: [],
      setTo: 'light',
      wantJar: [{ name: 'theme', value: 'light', domain: 'example.com' }],
      wantStored: 'light',
      wantNotified: ['light'],
    },
    {
      name: 'skips a public suffix when discovering the domain',
      host: 'status.home.example.co.uk',
      protocol: 'http:',
      preset: [],
      setTo: 'dark',
      wantJar: [{ name: 'theme', value: 'dark', domain: 'example.co.uk' }],
      wantStored: 'dark',
      wantNotified: ['dark'],
    },
    {
      name: 'unchanged value writes nothing and notifies nobody',
      host: 'console.example.com',
      protocol: 'https:',
      preset: [{ name: 'theme', value: 'dark', domain: 'example.com' }],
      setTo: 'dark',
      wantJar: [{ name: 'theme', value: 'dark', domain: 'example.com' }],
      wantStored: null,
      wantNotified: [],
    },
    {
      name: 'a stale host-only cookie is dropped on load so the shared one wins',
      host: 'status.example.com',
      protocol: 'https:',
      preset: [
        { name: 'theme', value: 'light', domain: '' },
        { name: 'theme', value: 'dark', domain: 'example.com' },
      ],
      setTo: 'dark',
      wantJar: [{ name: 'theme', value: 'dark', domain: 'example.com' }],
      wantStored: null,
      wantNotified: [],
    },
    {
      name: 'host-only fallback on localhost',
      host: 'localhost',
      protocol: 'http:',
      preset: [],
      setTo: 'light',
      wantJar: [{ name: 'theme', value: 'light', domain: '' }],
      wantStored: 'light',
      wantNotified: ['light'],
    },
    {
      name: 'an unknown theme is ignored',
      host: 'console.example.com',
      protocol: 'https:',
      preset: [],
      setTo: 'sepia',
      wantJar: [],
      wantStored: null,
      wantNotified: [],
    },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      const b = fakeBrowser(tc.host, tc.protocol, tc.preset, ['com', 'co.uk', 'uk']);
      const notified = [];
      const unsubscribe = b.api.subscribe((v) => notified.push(v));
      b.api.set(tc.setTo);
      unsubscribe();
      assert.deepEqual(b.jar, tc.wantJar);
      assert.equal(b.store.has('aerial-theme') ? b.store.get('aerial-theme') : null, tc.wantStored);
      assert.deepEqual(notified, tc.wantNotified);
    });
  }
});

test('browser runtime live updates', async (t) => {
  // The shared cookie starts dark; cookieNow is what this tab reads when the event lands (a
  // storage event can arrive before the renderer sees the cookie another tab just wrote).
  const tests = [
    { name: 'storage event for the shared key', event: 'storage', payload: { key: 'aerial-theme', newValue: 'light' }, cookieNow: 'light', want: ['light'] },
    { name: 'storage event trusts its value while the cookie is still stale', event: 'storage', payload: { key: 'aerial-theme', newValue: 'light' }, cookieNow: 'dark', want: ['light'] },
    { name: 'storage event repeating the current theme is ignored', event: 'storage', payload: { key: 'aerial-theme', newValue: 'dark' }, cookieNow: 'dark', want: [] },
    { name: 'storage event without a theme value re-reads the cookie', event: 'storage', payload: { key: 'aerial-theme', newValue: null }, cookieNow: 'light', want: ['light'] },
    { name: 'storage event for another key is ignored', event: 'storage', payload: { key: 'other', newValue: 'light' }, cookieNow: 'light', want: [] },
    { name: 'tab focus re-reads the cookie', event: 'focus', payload: {}, cookieNow: 'light', want: ['light'] },
    { name: 'tab becoming visible re-reads the cookie', event: 'visibilitychange', payload: {}, cookieNow: 'light', want: ['light'] },
  ];
  for (const tc of tests) {
    await t.test(tc.name, () => {
      const b = fakeBrowser('console.example.com', 'https:', [{ name: 'theme', value: 'dark', domain: 'example.com' }], ['com']);
      const notified = [];
      b.api.subscribe((v) => notified.push(v));
      b.document.cookie = `theme=${tc.cookieNow}; path=/; domain=example.com`;
      for (const fn of b.listeners[tc.event] || []) fn(tc.payload);
      assert.deepEqual(notified, tc.want);
    });
  }
});

test('aerial-fonts.css declares all Geist sources and font tokens', () => {
  for (const f of ['geist-latin-400', 'geist-latin-600', 'geist-latin-700', 'geist-mono-latin-400', 'geist-mono-latin-600']) {
    assert.ok(FONTS.includes(`./fonts/${f}.woff2`), f);
  }
  assert.match(FONTS, /--ae-font-sans:/);
  assert.match(FONTS, /--ae-font-mono:/);
});
