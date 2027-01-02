import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { BAR_INDICATOR_TRANSITION_CLASSES } from './barStyles';
import {
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SECONDARY_SURFACE_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
} from './buttonStyles';
import {
  MODAL_BACKDROP_ANIMATED_CLASSES,
  MODAL_CENTERED_POPUP_CLASSES,
  MODAL_CLOSE_ICON_BASE_CLASSES,
  MODAL_CLOSE_TEXT_BASE_CLASSES,
} from './modalStyles';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_ITEM_BASE_CLASSES,
  POPUP_LIST_ITEM_CLASSES,
} from './popupStyles';

type Rgb = readonly [number, number, number];

function parseRgbTriplet(raw: string): Rgb {
  const parts = raw.trim().split(/\s+/).map(Number);
  if (parts.length !== 3 || parts.some((n) => !Number.isFinite(n))) {
    throw new Error(`Invalid RGB triplet: ${raw}`);
  }
  return [parts[0]!, parts[1]!, parts[2]!];
}

function blend(fg: Rgb, bg: Rgb, alpha: number): Rgb {
  return [
    fg[0] * alpha + bg[0] * (1 - alpha),
    fg[1] * alpha + bg[1] * (1 - alpha),
    fg[2] * alpha + bg[2] * (1 - alpha),
  ];
}

function relativeLuminance(rgb: Rgb): number {
  const channels = rgb.map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * channels[0]! + 0.7152 * channels[1]! + 0.0722 * channels[2]!;
}

function contrastRatio(a: Rgb, b: Rgb): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

describe('shared style constants', () => {
  it('rely on theme default transition duration without raw duration-150/duration-250 overrides', () => {
    for (const classes of [
      BAR_INDICATOR_TRANSITION_CLASSES,
      CONTROL_SPRING_TRANSITION_CLASSES,
      MODAL_BACKDROP_ANIMATED_CLASSES,
      MODAL_CLOSE_ICON_BASE_CLASSES,
      MODAL_CLOSE_TEXT_BASE_CLASSES,
      POPUP_ANIMATED_CLASSES,
      POPUP_LIST_ITEM_CLASSES,
    ]) {
      expect(classes).not.toMatch(/\bduration-(?:150|250)\b/);
    }
  });

  it('pair motion-reduce guards with [data-motion=reduced] selectors', () => {
    for (const classes of [
      BAR_INDICATOR_TRANSITION_CLASSES,
      CONTROL_INTERACTIVE_BASE_CLASSES,
      CONTROL_SPRING_TRANSITION_CLASSES,
      MODAL_BACKDROP_ANIMATED_CLASSES,
      MODAL_CLOSE_ICON_BASE_CLASSES,
      MODAL_CLOSE_TEXT_BASE_CLASSES,
      POPUP_ANIMATED_CLASSES,
      POPUP_ITEM_BASE_CLASSES,
      POPUP_LIST_ITEM_CLASSES,
    ]) {
      expect(classes).toContain('motion-reduce:transition-none');
      expect(classes).toContain('[[data-motion=reduced]_&]:transition-none');
    }
    expect(CONTROL_SECONDARY_SURFACE_CLASSES).toContain('[[data-motion=reduced]_&]:hover:scale-100');
    expect(CONTROL_SECONDARY_SURFACE_CLASSES).toContain('[[data-motion=reduced]_&]:active:scale-100');
  });

  it('use dynamic viewport height on centered modals and high contrast on selected+highlighted popup items', () => {
    expect(MODAL_CENTERED_POPUP_CLASSES).toContain('max-h-[85dvh]');
    expect(MODAL_CENTERED_POPUP_CLASSES).not.toContain('max-h-[85vh]');
    expect(POPUP_LIST_ITEM_CLASSES).toContain('data-[selected]:data-[highlighted]:text-ink');
  });
});

describe('token and stylesheet invariants', () => {
  const tokensCss = readFileSync(
    resolve(import.meta.dirname, '../../../../theme/aerial-tokens.css'),
    'utf8',
  );
  const themeCss = readFileSync(resolve(import.meta.dirname, '../../styles/theme.css'), 'utf8');
  const proseCss = readFileSync(resolve(import.meta.dirname, '../../styles/prose.css'), 'utf8');

  it('keeps --ae-ink-subtle at >= 4.5:1 composited contrast in both dark and light themes', () => {
    const extractBlock = (marker: string) => {
      const start = tokensCss.indexOf(marker);
      expect(start).toBeGreaterThan(-1);
      const end = tokensCss.indexOf('}', start);
      return tokensCss.slice(start, end);
    };
    const darkBlock = extractBlock(':root[data-theme="dark"]');
    const lightBlock = extractBlock(':root[data-theme="light"]');
    const extractAlpha = (block: string) => {
      const match = /--ae-ink-subtle:\s*rgb\(var\(--ae-ink-muted-rgb\)\s*\/\s*([0-9.]+)\)/.exec(
        block,
      );
      expect(match).not.toBeNull();
      return Number(match![1]);
    };
    const extractRgb = (name: string) => {
      const match = new RegExp(`--${name}:\\s*([0-9]+\\s+[0-9]+\\s+[0-9]+);`).exec(tokensCss);
      expect(match).not.toBeNull();
      return parseRgbTriplet(match![1]!);
    };

    for (const [theme, block] of [
      ['dark', darkBlock],
      ['light', lightBlock],
    ] as const) {
      const alpha = extractAlpha(block);
      const muted = extractRgb(`ae-${theme}-ink-muted-rgb`);
      for (const surface of ['canvas', 'surface', 'surface-elevated'] as const) {
        const bg = extractRgb(`ae-${theme}-${surface}-rgb`);
        const fg = blend(muted, bg, alpha);
        expect(
          contrastRatio(fg, bg),
          `${theme} --ae-ink-subtle on --ae-${surface}`,
        ).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  it('scopes [data-glass="off"] across nested theme islands and uses default specular transition duration', () => {
    expect(themeCss).toContain('[data-glass="off"] [data-theme="dark"]');
    expect(themeCss).toContain('[data-glass="off"] [data-theme="light"]');
    expect(themeCss).toContain('[data-glass="off"] .dark');
    expect(themeCss).toContain('[data-glass="off"] .light');
    expect(themeCss).toContain('transition-duration: var(--default-transition-duration);');
    expect(themeCss).not.toContain('transition-duration: 250ms;');
  });

  it('keeps .docs-heading-anchor higher specificity than .docs-prose a and visible on touch devices', () => {
    expect(proseCss).toContain('.docs-prose a.docs-heading-anchor');
    expect(proseCss).toContain(':focus-within .docs-heading-anchor');
    expect(proseCss).toMatch(/@media\s*\(hover:\s*none\),\s*\(pointer:\s*coarse\)[\s\S]*opacity:\s*1/);
  });
});
