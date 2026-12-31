import type { LintViolation } from './css-ast';

const ALLOWED_THEME_COLORS = new Set(['#171324', '#eff1f5']);
const ALLOWED_FAVICON_HEXES = new Set([
  '#171324',
  '#36304c',
  '#423b5c',
  '#f8f8f2',
  '#b4acc9',
  '#c5a3ff',
  '#d4bcff',
  '#c2ffdf',
  '#84fff8',
  '#fff352',
  '#ff857f',
  '#eff1f5',
  '#ffffff',
  '#fff',
  '#000000',
  '#000',
  '#e6e9ef',
  '#ccd0da',
  '#4c4f69',
  '#5c5f77',
  '#1655d6',
  '#1145b3',
  '#236d19',
  '#7a2ede',
  '#895300',
  '#ba0d32',
]);
const EXTERNAL_FONT_HOSTS = [
  'fonts.googleapis.com',
  'fonts.gstatic.com',
  'use.typekit.net',
  'fonts.bunny.net',
];
const CANONICAL_FOUC_STYLES = new Set([
  ':root { color-scheme: dark; background: #171324; } :root[data-theme="light"] { color-scheme: light; background: #eff1f5; }',
  ':root { color-scheme: dark; background: #171324; }',
]);
const HEX_RE = /#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{4}|[0-9a-fA-F]{3})(?![a-zA-Z0-9_-])/g;

interface HtmlAttr {
  readonly name: string;
  readonly value: string | undefined;
  readonly valueLine: number;
}

interface HtmlTag {
  readonly name: string;
  readonly line: number;
  readonly attrs: readonly HtmlAttr[];
}

function countNewlines(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text[i] === '\n') n += 1;
  }
  return n;
}

function parseAttributes(rawAttrs: string, startLine: number): HtmlAttr[] {
  const attrs: HtmlAttr[] = [];
  let i = 0;
  let line = startLine;

  while (i < rawAttrs.length) {
    const ch = rawAttrs[i]!;
    if (/[\s/]/.test(ch)) {
      if (ch === '\n') line += 1;
      i += 1;
      continue;
    }
    const nameStart = i;
    while (i < rawAttrs.length && !/[\s=/>]/.test(rawAttrs[i]!)) {
      i += 1;
    }
    const name = rawAttrs.slice(nameStart, i).toLowerCase();
    if (!name) {
      i += 1;
      continue;
    }
    while (i < rawAttrs.length && /\s/.test(rawAttrs[i]!)) {
      if (rawAttrs[i] === '\n') line += 1;
      i += 1;
    }
    let value: string | undefined;
    let valueLine = line;
    if (rawAttrs[i] === '=') {
      i += 1;
      while (i < rawAttrs.length && /\s/.test(rawAttrs[i]!)) {
        if (rawAttrs[i] === '\n') line += 1;
        i += 1;
      }
      valueLine = line;
      const quote = rawAttrs[i];
      if (quote === '"' || quote === "'") {
        i += 1;
        valueLine = line;
        const valStart = i;
        while (i < rawAttrs.length && rawAttrs[i] !== quote) {
          if (rawAttrs[i] === '\n') line += 1;
          i += 1;
        }
        value = rawAttrs.slice(valStart, i);
        if (i < rawAttrs.length) i += 1;
      } else {
        const valStart = i;
        while (i < rawAttrs.length && !/[\s>]/.test(rawAttrs[i]!)) {
          i += 1;
        }
        value = rawAttrs.slice(valStart, i);
      }
    }
    attrs.push({ name, value, valueLine });
  }
  return attrs;
}

function getAttr(tag: HtmlTag, name: string): HtmlAttr | undefined {
  return tag.attrs.find((attr) => attr.name === name);
}

function normalizeFoucCss(raw: string): string {
  return raw
    .trim()
    .replace(/\s+/g, ' ')
    .replace(/\s*\{\s*/g, ' { ')
    .replace(/\s*\}\s*/g, ' } ')
    .replace(/\s*;\s*/g, '; ')
    .replace(/([a-z-])\s*:\s*/gi, '$1: ')
    .trim()
    .replace(/'/g, '"')
    .toLowerCase();
}

function decodeSvgDataUri(href: string): string {
  const commaIdx = href.indexOf(',');
  if (commaIdx === -1) return '';
  const payload = href.slice(commaIdx + 1);
  if (/;base64,/i.test(href.slice(0, commaIdx + 1))) {
    try {
      return Buffer.from(payload, 'base64').toString('utf8');
    } catch {
      return '';
    }
  }
  try {
    return decodeURIComponent(payload);
  } catch {
    return payload;
  }
}

export function lintHtml(file: string, content: string): LintViolation[] {
  const out: LintViolation[] = [];
  let i = 0;
  let line = 1;

  while (i < content.length) {
    const ch = content[i]!;
    if (ch !== '<') {
      if (ch === '\n') line += 1;
      i += 1;
      continue;
    }

    if (content.startsWith('<!--', i)) {
      const end = content.indexOf('-->', i + 4);
      const stop = end === -1 ? content.length : end + 3;
      line += countNewlines(content.slice(i, stop));
      i = stop;
      continue;
    }

    // Ignore closing tags and doctype/processing instructions.
    const next = content[i + 1] ?? '';
    if (next === '/' || next === '!' || next === '?') {
      i += 1;
      continue;
    }

    const nameMatch = /^([a-zA-Z][a-zA-Z0-9:-]*)/.exec(content.slice(i + 1));
    if (!nameMatch) {
      i += 1;
      continue;
    }

    const tagName = nameMatch[1]!.toLowerCase();
    const tagStartLine = line;
    let j = i + 1 + tagName.length;
    let quote = '';
    while (j < content.length) {
      const tc = content[j]!;
      if (tc === '\n') line += 1;
      if (quote) {
        if (tc === quote) quote = '';
      } else if (tc === '"' || tc === "'") {
        quote = tc;
      } else if (tc === '>') {
        break;
      }
      j += 1;
    }

    const rawAttrs = content.slice(i + 1 + tagName.length, j);
    const attrs = parseAttributes(rawAttrs, tagStartLine);
    const tag: HtmlTag = { name: tagName, line: tagStartLine, attrs };
    i = j + 1;

    if (tagName === 'script') {
      const closeRe = /<\/script\s*>/gi;
      closeRe.lastIndex = i;
      const closeMatch = closeRe.exec(content);
      const stop = closeMatch ? closeMatch.index + closeMatch[0].length : content.length;
      line += countNewlines(content.slice(i, stop));
      i = stop;
      continue;
    }

    if (tagName === 'style') {
      const closeRe = /<\/style\s*>/gi;
      closeRe.lastIndex = i;
      const closeMatch = closeRe.exec(content);
      const innerEnd = closeMatch ? closeMatch.index : content.length;
      const inner = content.slice(i, innerEnd);
      const stop = closeMatch ? closeMatch.index + closeMatch[0].length : content.length;
      line += countNewlines(content.slice(i, stop));
      i = stop;

      const isSingleLine = !inner.includes('\n');
      const normalized = normalizeFoucCss(inner);
      if (!isSingleLine || !CANONICAL_FOUC_STYLES.has(normalized)) {
        out.push({
          file,
          line: tagStartLine,
          rule: 'html-style-tag',
          message:
            '<style> block is forbidden except the canonical 1-line FOUC :root background rule (#171324 / #eff1f5)',
        });
      }
      continue;
    }

    if (tagName === 'link') {
      const hrefAttr = getAttr(tag, 'href');
      const hrefVal = hrefAttr?.value ?? '';
      const lowerHref = hrefVal.toLowerCase();
      for (const host of EXTERNAL_FONT_HOSTS) {
        if (lowerHref.includes(host)) {
          out.push({
            file,
            line: hrefAttr?.valueLine ?? tagStartLine,
            rule: 'html-external-font',
            message: `external font host "${host}" is forbidden (use self-hosted Geist and Geist Mono from @aerial/ui)`,
          });
        }
      }
      const relVal = (getAttr(tag, 'rel')?.value ?? '').toLowerCase();
      if (relVal.includes('icon') && lowerHref.startsWith('data:image/svg+xml')) {
        const svgText = decodeSvgDataUri(hrefVal);
        HEX_RE.lastIndex = 0;
        let hexMatch: RegExpExecArray | null;
        while ((hexMatch = HEX_RE.exec(svgText)) !== null) {
          const hex = hexMatch[0].toLowerCase();
          if (!ALLOWED_FAVICON_HEXES.has(hex)) {
            out.push({
              file,
              line: hrefAttr?.valueLine ?? tagStartLine,
              rule: 'html-favicon-hex',
              message: `stale hex color "${hexMatch[0]}" in inline SVG favicon is forbidden (use canonical Aerial palette tokens)`,
            });
          }
        }
      }
    } else if (tagName === 'meta') {
      const metaName = (getAttr(tag, 'name')?.value ?? '').trim().toLowerCase();
      if (metaName === 'theme-color') {
        const contentAttr = getAttr(tag, 'content');
        if (!contentAttr || contentAttr.value === undefined) {
          out.push({
            file,
            line: tagStartLine,
            rule: 'html-theme-color',
            message:
              'theme-color <meta> is missing content attribute (must be #171324 for dark or #eff1f5 for light)',
          });
        } else {
          const norm = contentAttr.value.trim().toLowerCase();
          if (!ALLOWED_THEME_COLORS.has(norm)) {
            out.push({
              file,
              line: contentAttr.valueLine,
              rule: 'html-theme-color',
              message: `invalid theme-color "${contentAttr.value}" is forbidden (must be #171324 for dark or #eff1f5 for light)`,
            });
          }
        }
      }
    } else if (tagName === 'body') {
      const clsAttr = getAttr(tag, 'class');
      if (clsAttr?.value) {
        const classes = clsAttr.value.split(/\s+/).filter(Boolean);
        if (classes.includes('ae-ambient-backdrop')) {
          out.push({
            file,
            line: clsAttr.valueLine,
            rule: 'html-body-backdrop',
            message:
              'redundant "ae-ambient-backdrop" class on <body> is forbidden (@aerial/ui/styles/theme.css applies it globally)',
          });
        }
      }
    }
  }

  return out;
}
