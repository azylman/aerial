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

test('aerial-tokens.css defines radius and z-index scale tokens on :root', () => {
  const rootBlock = TOKENS.match(/:root\s*\{([^}]*)\}/);
  assert.ok(rootBlock, 'expected :root block in aerial-tokens.css');

  const scaleTokens = [
    '--ae-radius-xs',
    '--ae-radius-sm',
    '--ae-radius-md',
    '--ae-radius-lg',
    '--ae-radius-xl',
    '--ae-radius-2xl',
    '--ae-radius-full',
    '--ae-z-sticky',
    '--ae-z-header',
    '--ae-z-popover',
    '--ae-z-drawer',
    '--ae-z-dialog',
    '--ae-z-toast',
    '--ae-z-tooltip',
  ];

  for (const token of scaleTokens) {
    const m = new RegExp(`${token}:\\s*([^;]+);`).exec(rootBlock[1]);
    assert.ok(m, `${token} is missing from :root block`);
    assert.ok(m[1].trim().length > 0, `${token} in :root block must be non-empty`);
  }
});

test('aerial-tokens.css text, status, and solid accent pairs meet WCAG AA 4.5:1 contrast', () => {
  const luminance = (hex) => {
    const [r, g, b] = [0, 2, 4]
      .map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
      .map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const contrastRatio = (a, b) => {
    const la = luminance(a);
    const lb = luminance(b);
    return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
  };
  const resolveToken = (name, seen = new Set()) => {
    assert.ok(!seen.has(name), `cyclic CSS variable reference: ${name}`);
    seen.add(name);
    const hexMatch = new RegExp(`${name}:\\s*#([0-9a-f]{6});`, 'i').exec(TOKENS);
    if (hexMatch) return hexMatch[1].toLowerCase();
    const refMatch = new RegExp(`${name}:\\s*var\\((--[a-z0-9-]+)\\);`, 'i').exec(TOKENS);
    assert.ok(refMatch, `${name} token is missing`);
    return resolveToken(refMatch[1], seen);
  };
  const assertAA = (fgName, bgName) => {
    const fg = resolveToken(fgName);
    const bg = resolveToken(bgName);
    const ratio = contrastRatio(fg, bg);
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

  assert.notEqual(
    resolveToken('--ae-dark-ink-muted'),
    resolveToken('--ae-dark-mauve'),
    'dark muted ink must stay distinct from dark accent so hover states remain visible',
  );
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
