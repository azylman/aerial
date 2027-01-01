import type { LintViolation } from './css-ast';

const ALLOWED_FAVICON_HEXES = new Set([
  '#181825',
  '#1e1e2e',
  '#313244',
  '#cdd6f4',
  '#a6adc8',
  '#cba6f7',
  '#d8bdfa',
  '#a6e3a1',
  '#74c7ec',
  '#f9e2af',
  '#f38ba8',
  '#eff1f5',
  '#ffffff',
  '#fff',
  '#000000',
  '#000',
  '#e6e9ef',
  '#ccd0da',
  '#4c4f69',
  '#5c5f77',
  '#6544c6',
  '#5638b3',
  '#236d19',
  '#145fa4',
  '#895300',
  '#ba0d32',
]);
const EXTERNAL_FONT_HOSTS = [
  'fonts.googleapis.com',
  'fonts.gstatic.com',
  'use.typekit.net',
  'fonts.bunny.net',
];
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

interface InlineScript {
  readonly body: string;
  readonly line: number;
}

function findCanonicalThemeInitScript(
  scripts: readonly InlineScript[],
): InlineScript | undefined {
  const modeAutoRe = /aerial-theme-mode['"]?\s*\)?\s*===?\s*['"]auto['"]/;
  const storeKeyRe = /(?:^|[^a-zA-Z0-9_-])aerial-theme(?![a-zA-Z0-9_-])/;
  for (const script of scripts) {
    const { body } = script;
    if (!modeAutoRe.test(body)) continue;
    const autoIdx = body.indexOf('aerial-theme-mode');
    const cookieIdx = body.indexOf('document.cookie');
    const storeMatch = storeKeyRe.exec(body);
    const storeIdx = storeMatch ? storeMatch.index : -1;
    const osIdx = body.lastIndexOf('prefers-color-scheme');
    if (
      autoIdx !== -1 &&
      cookieIdx !== -1 &&
      storeIdx !== -1 &&
      osIdx !== -1 &&
      autoIdx < cookieIdx &&
      cookieIdx < storeIdx &&
      storeIdx < osIdx
    ) {
      return script;
    }
  }
  return undefined;
}

function hasColorSchemeSyncInScript(body: string): boolean {
  return /(?:\.style\.colorScheme\b|\.style\[\s*['"]colorScheme['"]\s*\]|\.style\.setProperty\(\s*['"]color-scheme['"])/.test(
    body,
  );
}

export function lintHtml(file: string, content: string): LintViolation[] {
  const out: LintViolation[] = [];
  let i = 0;
  let line = 1;
  let hasHead = false;
  let hasColorSchemeMeta = false;
  let hasModuleScript = false;
  let referencesTheme = false;
  let viewportMeta: { line: number; hasViewportFitCover: boolean } | undefined;
  const inlineScripts: InlineScript[] = [];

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

    if (tagName === 'head') {
      hasHead = true;
    }

    if (tagName === 'html') {
      const themeAttr = getAttr(tag, 'data-theme');
      if (themeAttr) {
        out.push({
          file,
          line: themeAttr.valueLine,
          rule: 'html-static-theme',
          message:
            'static data-theme attribute on <html> is forbidden (let the pre-paint theme init script set data-theme dynamically)',
        });
      }
    } else {
      for (const attr of attrs) {
        if (
          attr.name === 'data-theme' ||
          ((tagName === 'script' || tagName === 'link') &&
            (attr.name === 'src' || attr.name === 'href') &&
            /aerial-theme/i.test(attr.value ?? ''))
        ) {
          referencesTheme = true;
        }
      }
    }

    if (tagName === 'script') {
      const typeAttr = (getAttr(tag, 'type')?.value ?? '').trim().toLowerCase();
      const srcAttr = getAttr(tag, 'src');
      if (typeAttr === 'module') {
        hasModuleScript = true;
      }
      const closeRe = /<\/script\s*>/gi;
      closeRe.lastIndex = i;
      const closeMatch = closeRe.exec(content);
      const bodyEnd = closeMatch ? closeMatch.index : content.length;
      if (!srcAttr) {
        const body = content.slice(i, bodyEnd);
        inlineScripts.push({ body, line: tagStartLine });
        if (/(?:data-theme|aerial-theme|dataset\.theme)/.test(body)) {
          referencesTheme = true;
        }
      }
      const stop = closeMatch ? closeMatch.index + closeMatch[0].length : content.length;
      line += countNewlines(content.slice(i, stop));
      i = stop;
      continue;
    }

    if (tagName === 'style') {
      const closeRe = /<\/style\s*>/gi;
      closeRe.lastIndex = i;
      const closeMatch = closeRe.exec(content);
      const stop = closeMatch ? closeMatch.index + closeMatch[0].length : content.length;
      line += countNewlines(content.slice(i, stop));
      i = stop;

      out.push({
        file,
        line: tagStartLine,
        rule: 'html-style-tag',
        message: 'inline <style> block is forbidden in HTML entrypoints (use external design-system stylesheets)',
      });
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
      if (metaName === 'color-scheme') {
        hasColorSchemeMeta = true;
      } else if (metaName === 'viewport') {
        const contentAttr = getAttr(tag, 'content');
        const viewportLine = contentAttr?.valueLine ?? tagStartLine;
        const directives = (contentAttr?.value ?? '')
          .split(',')
          .map((d) => d.trim())
          .filter(Boolean);
        let hasViewportFitCover = false;
        for (const directive of directives) {
          const eqIdx = directive.indexOf('=');
          if (eqIdx === -1) continue;
          const key = directive.slice(0, eqIdx).trim().toLowerCase();
          const rawVal = directive.slice(eqIdx + 1).trim();
          const val = rawVal.toLowerCase();
          if (key === 'user-scalable' && (val === 'no' || val === '0')) {
            out.push({
              file,
              line: viewportLine,
              rule: 'html-viewport',
              message:
                'viewport meta must not disable zoom with user-scalable=no',
            });
          } else if (key === 'maximum-scale') {
            const scale = Number.parseFloat(val);
            if (Number.isFinite(scale) && scale <= 1) {
              out.push({
                file,
                line: viewportLine,
                rule: 'html-viewport',
                message: `viewport meta must not restrict zoom with maximum-scale=${rawVal}`,
              });
            }
          } else if (key === 'viewport-fit' && val === 'cover') {
            hasViewportFitCover = true;
          }
        }
        viewportMeta = { line: viewportLine, hasViewportFitCover };
      } else if (metaName === 'theme-color') {
        const contentAttr = getAttr(tag, 'content');
        if (!contentAttr || contentAttr.value === undefined) {
          out.push({
            file,
            line: tagStartLine,
            rule: 'html-theme-color',
            message:
              'theme-color <meta> is forbidden in HTML entrypoints (remove hardcoded theme-color meta tags)',
          });
        } else {
          out.push({
            file,
            line: contentAttr.valueLine,
            rule: 'html-theme-color',
            message: `hardcoded theme-color "${contentAttr.value}" is forbidden in HTML entrypoints (remove <meta name="theme-color"> tags)`,
          });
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

  if (hasHead && viewportMeta && !viewportMeta.hasViewportFitCover) {
    out.push({
      file,
      line: viewportMeta.line,
      rule: 'html-viewport',
      message:
        'full HTML document <meta name="viewport"> must include viewport-fit=cover',
    });
  }

  if (hasHead && !hasColorSchemeMeta) {
    out.push({
      file,
      line: 1,
      rule: 'html-missing-color-scheme',
      message:
        'full HTML document is missing <meta name="color-scheme" content="dark light">',
    });
  }

  if (hasHead && (hasModuleScript || referencesTheme)) {
    const initScript = findCanonicalThemeInitScript(inlineScripts);
    if (!initScript) {
      out.push({
        file,
        line: 1,
        rule: 'html-missing-theme-init',
        message:
          'app index.html is missing canonical pre-paint theme init script (priority: aerial-theme-mode === "auto" -> theme cookie -> aerial-theme -> prefers-color-scheme)',
      });
    } else if (!hasColorSchemeSyncInScript(initScript.body)) {
      out.push({
        file,
        line: initScript.line,
        rule: 'html-theme-color-scheme-sync',
        message:
          'pre-paint theme init script must sync document.documentElement.style.colorScheme with data-theme',
      });
    }
  }

  return out;
}
