#!/usr/bin/env node
/**
 * Generate third-party dashboard theme blocks (Gatus shadcn/ui HSL variables
 * and Home Assistant aerial.yaml) from web/theme/aerial-tokens.css and
 * web/theme/aerial-fonts.css using Node.js built-ins only.
 */

import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { pathToFileURL } from 'node:url';

export const GATUS_BEGIN_MARKER = '/* BEGIN GENERATED: aerial-theme gatus-hsl */';
export const GATUS_END_MARKER = '/* END GENERATED: aerial-theme gatus-hsl */';
export const HA_BEGIN_MARKER = '# BEGIN GENERATED: aerial-theme home-assistant';
export const HA_END_MARKER = '# END GENERATED: aerial-theme home-assistant';

const DEFAULT_TOKENS_PATH = 'web/theme/aerial-tokens.css';
const DEFAULT_FONTS_PATH = 'web/theme/aerial-fonts.css';

const SCALE_STOPS = [5, 10, 20, 30, 40, 50, 60, 70, 80, 90, 95];

function stripCssComments(cssText) {
  return cssText.replace(/\/\*[\s\S]*?\*\//g, '');
}

function splitCssDeclarations(body) {
  const decls = [];
  let current = '';
  let parenDepth = 0;
  let quote = null;

  for (let i = 0; i < body.length; i += 1) {
    const ch = body[i];
    if (quote) {
      current += ch;
      if (ch === '\\' && i + 1 < body.length) {
        current += body[i + 1];
        i += 1;
      } else if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      current += ch;
      continue;
    }
    if (ch === '(') {
      parenDepth += 1;
      current += ch;
      continue;
    }
    if (ch === ')' && parenDepth > 0) {
      parenDepth -= 1;
      current += ch;
      continue;
    }
    if (ch === ';' && parenDepth === 0) {
      if (current.trim()) decls.push(current.trim());
      current = '';
      continue;
    }
    current += ch;
  }
  if (current.trim()) decls.push(current.trim());
  return decls;
}

function parseRuleBlocks(cssText) {
  const stripped = stripCssComments(cssText);
  const blocks = [];
  let cursor = 0;

  while (cursor < stripped.length) {
    const openIdx = stripped.indexOf('{', cursor);
    if (openIdx === -1) break;
    const selector = stripped.slice(cursor, openIdx).trim();

    let depth = 1;
    let closeIdx = openIdx + 1;
    while (closeIdx < stripped.length && depth > 0) {
      const ch = stripped[closeIdx];
      if (ch === '{') depth += 1;
      else if (ch === '}') depth -= 1;
      closeIdx += 1;
    }
    if (depth !== 0) {
      throw new Error(`Malformed CSS: unclosed block for selector "${selector}"`);
    }

    const body = stripped.slice(openIdx + 1, closeIdx - 1);
    cursor = closeIdx;

    if (selector.startsWith('@')) continue;

    const declarations = {};
    for (const decl of splitCssDeclarations(body)) {
      const colonIdx = decl.indexOf(':');
      if (colonIdx === -1) continue;
      const prop = decl.slice(0, colonIdx).trim();
      const value = decl.slice(colonIdx + 1).trim();
      if (prop.startsWith('--') && value) {
        declarations[prop] = value;
      }
    }
    blocks.push({ selector, declarations });
  }

  return blocks;
}

function classifySelector(selector) {
  const parts = selector.split(',').map((s) => s.trim()).filter(Boolean);
  const isBaseRoot = parts.some((p) => p === ':root');
  const isDark = parts.some((p) => /data-theme\s*=\s*["']?dark["']?/.test(p) || /\.dark\b/.test(p));
  const isLight = parts.some((p) => /data-theme\s*=\s*["']?light["']?/.test(p) || /\.light\b/.test(p));
  return { isBaseRoot, isDark, isLight };
}

function resolveVarValue(rawValue, scope, stack = new Set()) {
  let result = '';
  let cursor = 0;

  while (cursor < rawValue.length) {
    const varIdx = rawValue.indexOf('var(', cursor);
    if (varIdx === -1) {
      result += rawValue.slice(cursor);
      break;
    }

    if (varIdx > 0 && /[a-zA-Z0-9_-]/.test(rawValue[varIdx - 1])) {
      result += rawValue.slice(cursor, varIdx + 4);
      cursor = varIdx + 4;
      continue;
    }

    result += rawValue.slice(cursor, varIdx);

    let depth = 1;
    let endIdx = varIdx + 4;
    while (endIdx < rawValue.length && depth > 0) {
      const ch = rawValue[endIdx];
      if (ch === '(') depth += 1;
      else if (ch === ')') depth -= 1;
      endIdx += 1;
    }
    if (depth !== 0) {
      throw new Error(`Malformed CSS var() expression: "${rawValue.slice(varIdx)}"`);
    }

    const inner = rawValue.slice(varIdx + 4, endIdx - 1);
    const commaIdx = inner.indexOf(',');
    const name = (commaIdx === -1 ? inner : inner.slice(0, commaIdx)).trim();
    const fallback = commaIdx === -1 ? undefined : inner.slice(commaIdx + 1).trim();

    if (!/^--[a-zA-Z0-9_-]+$/.test(name)) {
      result += rawValue.slice(varIdx, endIdx);
      cursor = endIdx;
      continue;
    }

    if (stack.has(name)) {
      throw new Error(`Circular CSS custom property reference detected: ${[...stack, name].join(' -> ')}`);
    }
    if (Object.prototype.hasOwnProperty.call(scope, name)) {
      const nextStack = new Set(stack);
      nextStack.add(name);
      result += resolveVarValue(scope[name], scope, nextStack);
    } else if (fallback !== undefined) {
      result += resolveVarValue(fallback, scope, stack);
    } else {
      throw new Error(`Unresolved CSS custom property reference: ${name}`);
    }

    cursor = endIdx;
  }

  return result;
}

function resolveScope(rawMap, baseMap = {}) {
  const combined = { ...baseMap, ...rawMap };
  const resolved = {};
  for (const [name, value] of Object.entries(rawMap)) {
    resolved[name] = resolveVarValue(value, combined, new Set([name]));
  }
  return resolved;
}

/**
 * Parse CSS custom properties from a stylesheet, resolving var() references.
 * Base :root declarations populate the returned map directly. Scoped dark/light
 * overrides that do not already exist as raw :root --ae-dark-* / --ae-light-*
 * properties (such as --ae-card-shadow and --ae-ambient-backdrop) are exposed
 * under --ae-dark-<suffix> and --ae-light-<suffix>.
 */
export function parseCssTokens(cssText) {
  if (typeof cssText !== 'string') {
    throw new Error('parseCssTokens expected CSS text string');
  }

  const blocks = parseRuleBlocks(cssText);
  const rawBase = {};
  const rawDark = {};
  const rawLight = {};

  for (const block of blocks) {
    const { isBaseRoot, isDark, isLight } = classifySelector(block.selector);
    if (isBaseRoot && !isDark && !isLight) {
      Object.assign(rawBase, block.declarations);
    } else if (isDark && !isLight) {
      Object.assign(rawDark, block.declarations);
    } else if (isLight && !isDark) {
      Object.assign(rawLight, block.declarations);
    } else if (isBaseRoot) {
      Object.assign(rawBase, block.declarations);
    }
  }

  const resolvedBase = resolveScope(rawBase);
  const resolvedDark = resolveScope(rawDark, rawBase);
  const resolvedLight = resolveScope(rawLight, rawBase);

  const tokens = { ...resolvedBase };

  for (const [mode, modeTokens] of [['dark', resolvedDark], ['light', resolvedLight]]) {
    for (const [name, value] of Object.entries(modeTokens)) {
      if (!name.startsWith('--ae-')) continue;
      if (name.startsWith('--ae-dark-') || name.startsWith('--ae-light-')) continue;
      const scopedName = `--ae-${mode}-${name.slice('--ae-'.length)}`;
      if (!Object.prototype.hasOwnProperty.call(tokens, scopedName)) {
        tokens[scopedName] = value;
      }
    }
  }

  return tokens;
}

function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value));
}

function parseHexToRgb(hex) {
  if (typeof hex !== 'string') {
    throw new Error(`Invalid hex color: ${String(hex)}`);
  }
  const clean = hex.trim().replace(/^#/, '');
  let full;
  if (/^[0-9a-fA-F]{3}$/.test(clean)) {
    full = clean.split('').map((c) => c + c).join('');
  } else if (/^[0-9a-fA-F]{6}$/.test(clean)) {
    full = clean;
  } else {
    throw new Error(`Invalid hex color: "${hex}"`);
  }
  return [
    Number.parseInt(full.slice(0, 2), 16),
    Number.parseInt(full.slice(2, 4), 16),
    Number.parseInt(full.slice(4, 6), 16),
  ];
}

function parseRgbTriplet(triplet) {
  const match = String(triplet).trim().match(/^(\d{1,3})\s+(\d{1,3})\s+(\d{1,3})$/);
  if (!match) return null;
  const nums = [Number(match[1]), Number(match[2]), Number(match[3])];
  if (nums.some((n) => n < 0 || n > 255)) return null;
  return nums;
}

function rgbToHex([r, g, b]) {
  return `#${[r, g, b]
    .map((channel) => clamp(Math.round(channel), 0, 255).toString(16).padStart(2, '0'))
    .join('')}`;
}

function mixHex(hexA, hexB, t) {
  const a = parseHexToRgb(hexA);
  const b = parseHexToRgb(hexB);
  const weight = clamp(t, 0, 1);
  return rgbToHex([
    a[0] + (b[0] - a[0]) * weight,
    a[1] + (b[1] - a[1]) * weight,
    a[2] + (b[2] - a[2]) * weight,
  ]);
}

function rgbToHsl([r8, g8, b8]) {
  const r = r8 / 255;
  const g = g8 / 255;
  const b = b8 / 255;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const d = max - min;
  const l = (max + min) / 2;
  let h = 0;
  let s = 0;

  if (d !== 0) {
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    switch (max) {
      case r:
        h = ((g - b) / d + (g < b ? 6 : 0)) / 6;
        break;
      case g:
        h = ((b - r) / d + 2) / 6;
        break;
      case b:
        h = ((r - g) / d + 4) / 6;
        break;
      default:
        break;
    }
  }
  return [h * 360, s * 100, l * 100];
}

function hslToRgb(hDeg, sPct, lPct) {
  const h = (((hDeg % 360) + 360) % 360) / 360;
  const s = clamp(sPct, 0, 100) / 100;
  const l = clamp(lPct, 0, 100) / 100;

  if (s === 0) {
    const v = Math.round(l * 255);
    return [v, v, v];
  }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s;
  const p = 2 * l - q;
  const hue2rgb = (tRaw) => {
    let t = tRaw;
    if (t < 0) t += 1;
    if (t > 1) t -= 1;
    if (t < 1 / 6) return p + (q - p) * 6 * t;
    if (t < 1 / 2) return q;
    if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6;
    return p;
  };
  return [
    Math.round(hue2rgb(h + 1 / 3) * 255),
    Math.round(hue2rgb(h) * 255),
    Math.round(hue2rgb(h - 1 / 3) * 255),
  ];
}

function hslToHex(h, s, l) {
  return rgbToHex(hslToRgb(h, s, l));
}

/**
 * Convert a #rgb or #rrggbb hex color string to an HSL triplet formatted
 * for shadcn/ui CSS variables: "H.d S.d% L.d%".
 */
export function hexToHslTriplet(hex) {
  const [h, s, l] = rgbToHsl(parseHexToRgb(hex));
  return `${h.toFixed(1)} ${s.toFixed(1)}% ${l.toFixed(1)}%`;
}

function requireToken(tokens, name) {
  if (!tokens || typeof tokens !== 'object') {
    throw new Error(`Missing token map while resolving required token "${name}"`);
  }
  const value = tokens[name];
  if (typeof value !== 'string' || value.trim() === '') {
    throw new Error(`Missing required CSS token: ${name}`);
  }
  return value.trim();
}

function requireColorHex(tokens, name) {
  const raw = requireToken(tokens, name);
  if (/^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(raw)) {
    return rgbToHex(parseHexToRgb(raw));
  }
  const rgbTwinName = `${name}-rgb`;
  if (typeof tokens[rgbTwinName] === 'string') {
    const parsed = parseRgbTriplet(tokens[rgbTwinName]);
    if (parsed) return rgbToHex(parsed);
  }
  throw new Error(`Token ${name} ("${raw}") is not a valid hex color and has no valid ${rgbTwinName} triplet`);
}

function requireRgbTriplet(tokens, name) {
  const rgbName = name.endsWith('-rgb') ? name : `${name}-rgb`;
  if (tokens && typeof tokens[rgbName] === 'string') {
    const parsed = parseRgbTriplet(tokens[rgbName]);
    if (parsed) return parsed.join(' ');
  }
  const hex = requireColorHex(tokens, name.endsWith('-rgb') ? name.slice(0, -4) : name);
  return parseHexToRgb(hex).join(' ');
}

function adjustRgbaAlpha(colorValue, alpha, fallbackRgb) {
  const rgbaMatch = colorValue.match(/^rgba\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*[\d.]+\s*\)$/);
  if (rgbaMatch) {
    return `rgba(${rgbaMatch[1]}, ${rgbaMatch[2]}, ${rgbaMatch[3]}, ${alpha})`;
  }
  return `rgb(${fallbackRgb} / ${alpha})`;
}

function interpolateStops(anchors) {
  const sorted = [...anchors].sort((a, b) => a[0] - b[0]);
  const result = {};

  for (const stop of SCALE_STOPS) {
    let exact = null;
    for (const [anchorStop, anchorHex] of sorted) {
      if (anchorStop === stop) {
        exact = anchorHex.toLowerCase();
        break;
      }
    }
    if (exact) {
      result[stop] = exact;
      continue;
    }

    let low = sorted[0];
    let high = sorted[sorted.length - 1];
    for (let i = 0; i < sorted.length - 1; i += 1) {
      if (stop > sorted[i][0] && stop < sorted[i + 1][0]) {
        low = sorted[i];
        high = sorted[i + 1];
        break;
      }
    }
    const t = (stop - low[0]) / (high[0] - low[0]);
    result[stop] = mixHex(low[1], high[1], t);
  }

  return result;
}

function buildPrimaryScale(accentSolid, accentSolidHover, mode) {
  const [h, s, l] = rgbToHsl(parseHexToRgb(accentSolid));
  const darkAnchor = hslToHex(h, Math.min(s, 72), mode === 'dark' ? 12 : 17);
  const lightAnchor = hslToHex(h, Math.min(s, 100), 96);

  if (mode === 'dark') {
    return interpolateStops([
      [5, darkAnchor],
      [60, accentSolid],
      [70, accentSolidHover],
      [95, lightAnchor],
    ]);
  }
  return interpolateStops([
    [5, darkAnchor],
    [30, accentSolidHover],
    [40, accentSolid],
    [95, lightAnchor],
  ]);
}

function buildNeutralScale(palette, mode) {
  if (mode === 'dark') {
    return interpolateStops([
      [5, palette.canvas],
      [20, palette.surface],
      [30, palette.surfaceElevated],
      [40, palette.borderHex],
      [80, palette.inkMuted],
      [95, palette.ink],
    ]);
  }
  return interpolateStops([
    [5, palette.ink],
    [30, palette.inkMuted],
    [80, palette.borderHex],
    [90, palette.canvas],
    [95, palette.surfaceElevated],
  ]);
}

function formatStopKey(stop) {
  return String(stop).padStart(2, '0');
}

function yamlSingleQuote(value) {
  return `'${String(value).replace(/'/g, "''")}'`;
}

function yamlDoubleQuote(value) {
  return `"${String(value).replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
}

/**
 * Render the Gatus shadcn/ui HSL CSS variable block for dark and light modes.
 */
export function renderGatusHslBlock(tokens) {
  const buildModeEntries = (mode) => {
    const p = (suffix) => `--ae-${mode}-${suffix}`;
    const canvas = requireColorHex(tokens, p('canvas'));
    const surface = requireColorHex(tokens, p('surface'));
    const surfaceElevated = requireColorHex(tokens, p('surface-elevated'));
    const border = requireColorHex(tokens, p('border'));
    const ink = requireColorHex(tokens, p('ink'));
    const inkMuted = requireColorHex(tokens, p('ink-muted'));
    const accentSolid = requireColorHex(tokens, p('accent-solid'));
    const accentFg = requireColorHex(tokens, p('accent-fg'));
    const danger = requireColorHex(tokens, p('danger'));

    return [
      ['--background', hexToHslTriplet(canvas)],
      ['--foreground', hexToHslTriplet(ink)],
      ['--card', hexToHslTriplet(surface)],
      ['--card-foreground', hexToHslTriplet(ink)],
      ['--popover', hexToHslTriplet(surface)],
      ['--popover-foreground', hexToHslTriplet(ink)],
      ['--primary', hexToHslTriplet(accentSolid)],
      ['--primary-foreground', hexToHslTriplet(accentFg)],
      ['--secondary', hexToHslTriplet(surfaceElevated)],
      ['--secondary-foreground', hexToHslTriplet(ink)],
      ['--muted', hexToHslTriplet(surfaceElevated)],
      ['--muted-foreground', hexToHslTriplet(inkMuted)],
      ['--accent', hexToHslTriplet(surfaceElevated)],
      ['--accent-foreground', hexToHslTriplet(ink)],
      ['--destructive', hexToHslTriplet(danger)],
      ['--destructive-foreground', hexToHslTriplet(accentFg)],
      ['--border', hexToHslTriplet(border)],
      ['--input', hexToHslTriplet(border)],
      ['--ring', hexToHslTriplet(accentSolid)],
    ];
  };

  const renderSection = (selector, entries) => {
    const body = entries.map(([name, value]) => `  ${name}: ${value};`).join('\n');
    return `${selector} {\n${body}\n}`;
  };

  return [
    renderSection('html:root.dark', buildModeEntries('dark')),
    renderSection('html:root:not(.dark)', buildModeEntries('light')),
  ].join('\n');
}

function buildStatusEntries(name, hex, rgb, onLoud) {
  return [
    [`ha-color-fill-${name}-quiet-resting`, `rgb(${rgb} / 0.12)`],
    [`ha-color-fill-${name}-quiet-hover`, `rgb(${rgb} / 0.18)`],
    [`ha-color-fill-${name}-quiet-active`, `rgb(${rgb} / 0.14)`],
    [`ha-color-fill-${name}-normal-resting`, `rgb(${rgb} / 0.18)`],
    [`ha-color-fill-${name}-normal-hover`, `rgb(${rgb} / 0.26)`],
    [`ha-color-fill-${name}-normal-active`, `rgb(${rgb} / 0.22)`],
    [`ha-color-fill-${name}-loud-resting`, hex],
    [`ha-color-fill-${name}-loud-hover`, hex],
    [`ha-color-fill-${name}-loud-active`, hex],
    [`ha-color-border-${name}-quiet`, `rgb(${rgb} / 0.35)`],
    [`ha-color-border-${name}-normal`, `rgb(${rgb} / 0.35)`],
    [`ha-color-border-${name}-loud`, hex],
    [`ha-color-on-${name}-quiet`, hex],
    [`ha-color-on-${name}-normal`, hex],
    [`ha-color-on-${name}-loud`, onLoud],
  ];
}

function buildHomeAssistantModeEntries(tokens, mode) {
  const isDark = mode === 'dark';
  const p = (suffix) => `--ae-${mode}-${suffix}`;

  const palette = {
    canvas: requireColorHex(tokens, p('canvas')),
    surface: requireColorHex(tokens, p('surface')),
    surfaceElevated: requireColorHex(tokens, p('surface-elevated')),
    border: requireToken(tokens, p('border')),
    borderHex: requireColorHex(tokens, p('border')),
    borderRgb: requireRgbTriplet(tokens, p('border')),
    ink: requireColorHex(tokens, p('ink')),
    inkMuted: requireColorHex(tokens, p('ink-muted')),
    accent: requireColorHex(tokens, p('accent')),
    accentRgb: requireRgbTriplet(tokens, p('accent')),
    accentSolid: requireColorHex(tokens, p('accent-solid')),
    accentSolidHover: requireColorHex(tokens, p('accent-solid-hover')),
    accentFg: requireColorHex(tokens, p('accent-fg')),
    ok: requireColorHex(tokens, p('ok')),
    okRgb: requireRgbTriplet(tokens, p('ok')),
    info: requireColorHex(tokens, p('info')),
    warn: requireColorHex(tokens, p('warn')),
    warnRgb: requireRgbTriplet(tokens, p('warn')),
    danger: requireColorHex(tokens, p('danger')),
    dangerRgb: requireRgbTriplet(tokens, p('danger')),
    ambientBackdrop: requireToken(tokens, p('ambient-backdrop')),
    cardShadow: requireToken(tokens, p('card-shadow')),
  };

  const primary = buildPrimaryScale(palette.accentSolid, palette.accentSolidHover, mode);
  const neutral = buildNeutralScale(palette, mode);
  const panelBackground = `${palette.ambientBackdrop}, ${palette.canvas}`;
  const secondaryBg = isDark ? neutral[10] : palette.surfaceElevated;
  const disabledText = isDark ? neutral[60] : neutral[50];
  const borderNeutralNormal = isDark
    ? adjustRgbaAlpha(palette.border, '0.22', palette.borderRgb)
    : palette.border;
  const onPrimaryQuiet = isDark ? palette.accent : palette.accentSolidHover;

  const entries = [
    ['ha-panel-background', panelBackground],
    ['text-accent-color', palette.accentFg],
  ];

  for (const stop of SCALE_STOPS) {
    entries.push([`ha-color-primary-${formatStopKey(stop)}`, primary[stop]]);
  }
  for (const stop of SCALE_STOPS) {
    entries.push([`ha-color-neutral-${formatStopKey(stop)}`, neutral[stop]]);
  }

  entries.push(
    ['ha-color-surface-default', palette.surface],
    ['ha-color-surface-low', secondaryBg],
    ['ha-color-surface-lower', palette.canvas],
    ['ha-color-surface-default-inverted', palette.ink],
    ['ha-color-surface-low-inverted', isDark ? neutral[90] : neutral[10]],
    ['ha-color-surface-lower-inverted', isDark ? palette.inkMuted : mixHex(palette.ink, '#000000', 0.18)],
    ['ha-color-text-primary', palette.ink],
    ['ha-color-text-secondary', palette.inkMuted],
    ['ha-color-text-disabled', disabledText],
    ['ha-color-text-link', palette.accent],
    ['ha-color-text-primary-inverted', palette.accentFg],
    ['ha-color-text-secondary-inverted', isDark ? palette.surfaceElevated : palette.canvas],
    ['ha-color-focus', palette.accent],
    ['ha-color-border-neutral-quiet', isDark ? palette.border : palette.canvas],
    ['ha-color-border-neutral-normal', borderNeutralNormal],
    ['ha-color-border-neutral-loud', disabledText],
    ['ha-color-border-primary-quiet', `rgb(${palette.accentRgb} / ${isDark ? '0.25' : '0.20'})`],
    ['ha-color-border-primary-normal', `rgb(${palette.accentRgb} / ${isDark ? '0.45' : '0.40'})`],
    ['ha-color-border-primary-loud', palette.accent],
    ['ha-color-on-primary-quiet', onPrimaryQuiet],
    ['ha-color-on-primary-normal', onPrimaryQuiet],
    ['ha-color-on-primary-loud', palette.accentFg],
    ['ha-color-on-neutral-quiet', palette.inkMuted],
    ['ha-color-on-neutral-normal', palette.ink],
    ['ha-color-on-neutral-loud', palette.ink],
    ['ha-color-fill-primary-quiet-resting', `rgb(${palette.accentRgb} / ${isDark ? '0.10' : '0.08'})`],
    ['ha-color-fill-primary-quiet-hover', `rgb(${palette.accentRgb} / ${isDark ? '0.18' : '0.14'})`],
    ['ha-color-fill-primary-quiet-active', `rgb(${palette.accentRgb} / ${isDark ? '0.14' : '0.11'})`],
    ['ha-color-fill-primary-normal-resting', `rgb(${palette.accentRgb} / ${isDark ? '0.16' : '0.14'})`],
    ['ha-color-fill-primary-normal-hover', `rgb(${palette.accentRgb} / ${isDark ? '0.24' : '0.20'})`],
    ['ha-color-fill-primary-normal-active', `rgb(${palette.accentRgb} / ${isDark ? '0.20' : '0.17'})`],
    ['ha-color-fill-primary-loud-resting', palette.accentSolid],
    ['ha-color-fill-primary-loud-hover', palette.accentSolidHover],
    ['ha-color-fill-primary-loud-active', palette.accentSolid],
    ['ha-color-fill-neutral-quiet-resting', secondaryBg],
    ['ha-color-fill-neutral-quiet-hover', isDark ? palette.surface : palette.canvas],
    ['ha-color-fill-neutral-quiet-active', secondaryBg],
    ['ha-color-fill-neutral-normal-resting', isDark ? palette.surface : palette.canvas],
    ['ha-color-fill-neutral-normal-hover', isDark ? palette.surfaceElevated : palette.border],
    ['ha-color-fill-neutral-normal-active', isDark ? palette.surface : palette.canvas],
    ['ha-color-fill-neutral-loud-resting', isDark ? palette.surfaceElevated : palette.border],
    ['ha-color-fill-neutral-loud-hover', isDark ? palette.borderHex : neutral[70]],
    ['ha-color-fill-neutral-loud-active', isDark ? palette.surfaceElevated : palette.border],
    ...buildStatusEntries('success', palette.ok, palette.okRgb, palette.accentFg),
    ...buildStatusEntries('warning', palette.warn, palette.warnRgb, palette.accentFg),
    ...buildStatusEntries('danger', palette.danger, palette.dangerRgb, palette.accentFg),
    ['primary-background-color', palette.canvas],
    ['secondary-background-color', secondaryBg],
    ['card-background-color', palette.surface],
    ['ha-card-background', palette.surface],
    ['ha-card-border-color', palette.border],
    ['ha-card-box-shadow', palette.cardShadow],
    ['lovelace-background', panelBackground],
    ['primary-text-color', palette.ink],
    ['secondary-text-color', palette.inkMuted],
    ['text-primary-color', palette.accentFg],
    ['disabled-text-color', disabledText],
    ['primary-color', palette.accent],
    ['accent-color', palette.accent],
    ['dark-primary-color', palette.accentSolidHover],
    ['light-primary-color', palette.surfaceElevated],
    ['divider-color', palette.border],
    ['outline-color', palette.border],
    ['app-header-background-color', palette.canvas],
    ['app-header-text-color', palette.ink],
    ['sidebar-background-color', secondaryBg],
    ['sidebar-text-color', palette.ink],
    ['sidebar-icon-color', palette.inkMuted],
    ['sidebar-selected-background-color', palette.surface],
    ['sidebar-selected-text-color', palette.accent],
    ['sidebar-selected-icon-color', palette.accent],
    ['mdc-theme-surface', palette.surface],
    ['input-fill-color', palette.surfaceElevated],
    ['input-ink-color', palette.ink],
    ['input-label-ink-color', palette.inkMuted],
    ['state-active-color', palette.accent],
    ['state-icon-color', palette.inkMuted],
    ['state-icon-active-color', palette.accent],
    ['success-color', palette.ok],
    ['info-color', palette.info],
    ['warning-color', palette.warn],
    ['error-color', palette.danger],
  );

  return entries;
}

/**
 * Render the complete Home Assistant Aerial theme YAML block from parsed
 * design tokens and font tokens.
 */
export function renderHomeAssistantTheme(tokens, fonts) {
  const fontSans = requireToken(fonts, '--ae-font-sans');
  const fontMono = requireToken(fonts, '--ae-font-mono');

  const lines = [
    'Aerial:',
    '  ha-card-border-radius: "12px"',
    '  ha-card-border-width: "1px"',
    '  ha-dialog-border-radius: "16px"',
    `  ha-font-family-body: ${yamlSingleQuote(fontSans)}`,
    `  ha-font-family-heading: ${yamlSingleQuote('var(--ha-font-family-body)')}`,
    `  ha-font-family-longform: ${yamlSingleQuote('var(--ha-font-family-body)')}`,
    `  ha-font-family-code: ${yamlSingleQuote(fontMono)}`,
    '  modes:',
  ];

  for (const mode of ['dark', 'light']) {
    lines.push(`    ${mode}:`);
    for (const [key, value] of buildHomeAssistantModeEntries(tokens, mode)) {
      lines.push(`      ${key}: ${yamlDoubleQuote(value)}`);
    }
  }

  return lines.join('\n');
}

function applyIndent(text, indentPrefix) {
  return text
    .replace(/\r\n/g, '\n')
    .replace(/\n$/, '')
    .split('\n')
    .map((line) => (line === '' ? '' : `${indentPrefix}${line}`))
    .join('\n');
}

function findMarkerLines(lines, marker, label) {
  const matches = [];
  for (let i = 0; i < lines.length; i += 1) {
    if (lines[i].trim() === marker) {
      matches.push(i);
    }
  }
  if (matches.length === 0) {
    throw new Error(`Missing required ${label} marker: ${marker}`);
  }
  if (matches.length > 1) {
    throw new Error(`Duplicate ${label} marker found (${matches.length} occurrences): ${marker}`);
  }
  return matches[0];
}

/**
 * Replace the content strictly between beginMarker and endMarker lines.
 * Preserves the marker lines themselves and applies indent to rendered lines.
 */
export function syncMarkedBlock(content, beginMarker, endMarker, rendered, indent) {
  if (typeof content !== 'string') {
    throw new Error('syncMarkedBlock expected content string');
  }
  if (typeof rendered !== 'string') {
    throw new Error('syncMarkedBlock expected rendered string');
  }

  const newline = content.includes('\r\n') ? '\r\n' : '\n';
  const lines = content.split(/\r?\n/);

  const beginIdx = findMarkerLines(lines, beginMarker.trim(), 'begin');
  const endIdx = findMarkerLines(lines, endMarker.trim(), 'end');
  if (endIdx <= beginIdx) {
    throw new Error(`End marker appears before begin marker: ${endMarker}`);
  }

  let indentPrefix;
  if (typeof indent === 'number') {
    indentPrefix = ' '.repeat(indent);
  } else if (typeof indent === 'string') {
    indentPrefix = indent;
  } else {
    const match = lines[beginIdx].match(/^(\s*)/);
    indentPrefix = match ? match[1] : '';
  }

  const indentedLines = applyIndent(rendered, indentPrefix).split('\n');
  const updated = [
    ...lines.slice(0, beginIdx + 1),
    ...indentedLines,
    ...lines.slice(endIdx),
  ];

  return updated.join(newline);
}

function summarizeDiff(filePath, before, after) {
  const oldLines = before.split(/\r?\n/);
  const newLines = after.split(/\r?\n/);
  const maxLen = Math.max(oldLines.length, newLines.length);
  const diffs = [];

  for (let i = 0; i < maxLen; i += 1) {
    if (oldLines[i] !== newLines[i]) {
      diffs.push({ line: i + 1, oldText: oldLines[i], newText: newLines[i] });
    }
  }

  const sampleLimit = 6;
  const lines = [`DRIFT: ${filePath} (${diffs.length} line(s) differ)`];
  for (const d of diffs.slice(0, sampleLimit)) {
    if (d.oldText !== undefined) lines.push(`  - L${d.line}: ${d.oldText}`);
    if (d.newText !== undefined) lines.push(`  + L${d.line}: ${d.newText}`);
  }
  if (diffs.length > sampleLimit) {
    lines.push(`  ... (${diffs.length - sampleLimit} more line(s) differ)`);
  }
  return lines.join('\n');
}

function parseArgs(argv) {
  const opts = {
    tokensPath: DEFAULT_TOKENS_PATH,
    fontsPath: DEFAULT_FONTS_PATH,
    target: null,
    syncGatus: null,
    syncHa: null,
    check: false,
  };

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    const nextValue = () => {
      if (i + 1 >= argv.length || argv[i + 1].startsWith('--')) {
        throw new Error(`Missing value for flag ${arg}`);
      }
      i += 1;
      return argv[i];
    };

    switch (arg) {
      case '--tokens':
        opts.tokensPath = nextValue();
        break;
      case '--fonts':
        opts.fontsPath = nextValue();
        break;
      case '--target':
        opts.target = nextValue();
        break;
      case '--sync-gatus':
        opts.syncGatus = nextValue();
        break;
      case '--sync-ha':
        opts.syncHa = nextValue();
        break;
      case '--check':
        opts.check = true;
        break;
      default:
        throw new Error(`Unknown flag: ${arg}`);
    }
  }

  if (opts.target !== null && opts.target !== 'gatus-hsl' && opts.target !== 'home-assistant') {
    throw new Error(`Invalid --target "${opts.target}". Expected "gatus-hsl" or "home-assistant".`);
  }
  if (!opts.target && !opts.syncGatus && !opts.syncHa) {
    throw new Error('Specify at least one of --target <gatus-hsl|home-assistant>, --sync-gatus <path>, or --sync-ha <path>.');
  }
  if (opts.check && !opts.syncGatus && !opts.syncHa) {
    throw new Error('--check requires --sync-gatus <path> and/or --sync-ha <path>.');
  }

  return opts;
}

/**
 * CLI entry point. Returns 0 when up-to-date/succeeded and 1 when --check finds drift.
 */
export function main(argv = process.argv.slice(2), io = {}) {
  const stdout = io.stdout ?? ((msg) => process.stdout.write(msg));
  const stderr = io.stderr ?? ((msg) => process.stderr.write(msg));

  const opts = parseArgs(argv);
  const tokensCss = fs.readFileSync(path.resolve(opts.tokensPath), 'utf8');
  const tokens = parseCssTokens(tokensCss);

  const needsFonts = opts.target === 'home-assistant' || Boolean(opts.syncHa);
  const fonts = needsFonts
    ? parseCssTokens(fs.readFileSync(path.resolve(opts.fontsPath), 'utf8'))
    : null;

  if (opts.target === 'gatus-hsl') {
    stdout(`${renderGatusHslBlock(tokens)}\n`);
  } else if (opts.target === 'home-assistant') {
    stdout(`${renderHomeAssistantTheme(tokens, fonts)}\n`);
  }

  const syncJobs = [];
  if (opts.syncGatus) {
    syncJobs.push({
      filePath: opts.syncGatus,
      beginMarker: GATUS_BEGIN_MARKER,
      endMarker: GATUS_END_MARKER,
      rendered: renderGatusHslBlock(tokens),
    });
  }
  if (opts.syncHa) {
    syncJobs.push({
      filePath: opts.syncHa,
      beginMarker: HA_BEGIN_MARKER,
      endMarker: HA_END_MARKER,
      rendered: renderHomeAssistantTheme(tokens, fonts),
    });
  }

  let drifted = false;
  for (const job of syncJobs) {
    const absPath = path.resolve(job.filePath);
    const current = fs.readFileSync(absPath, 'utf8');
    const updated = syncMarkedBlock(
      current,
      job.beginMarker,
      job.endMarker,
      job.rendered,
    );
    if (updated === current) continue;

    if (opts.check) {
      drifted = true;
      stderr(`${summarizeDiff(job.filePath, current, updated)}\n`);
    } else {
      fs.writeFileSync(absPath, updated, 'utf8');
    }
  }

  return drifted ? 1 : 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (err) {
    process.stderr.write(`Error: ${err instanceof Error ? err.message : String(err)}\n`);
    process.exitCode = 1;
  }
}
