import { extractCssVarDefinitions, getExportedCssVars } from './embedded-metadata';

export interface LintViolation {
  readonly file: string;
  readonly line: number;
  readonly rule: string;
  readonly message: string;
}

const TAILWIND_IMPORT_RE = /^@import\s+["']tailwindcss["'];/m;
const LEGACY_ALIAS_RE =
  /(^|[^a-zA-Z0-9_-])(--bg-[a-zA-Z0-9_-]*|--text-[a-zA-Z0-9_-]*|--accent-[a-zA-Z0-9_-]*|--border-glow[a-zA-Z0-9_-]*|--card-elevated|--font-main|--font-heading|--pill-active-[a-zA-Z0-9_-]*|--nav-backdrop|--tab-track-[a-zA-Z0-9_-]*|--mm-[a-zA-Z0-9_-]*|--hud-[a-zA-Z0-9_-]*)(?=[^a-zA-Z0-9_-]|$)/g;
const LEGACY_CLASS_RE = /\.(cyber-input|cat-pill|summary-card)(?=[^a-zA-Z0-9_-]|$)/g;
const IMPORTANT_RE = /!\s*important(?=[^a-z0-9_-]|$)/gi;
const AE_SELECTOR_RE = /\.ae-[a-zA-Z0-9_-]+/g;
const PRIVATE_AE_VAR_RE =
  /var\s*\(\s*(--ae-(?:glass|control|progress)-[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/gi;
const TW_PRIVATE_AE_VAR_RE =
  /-\(\s*(?:[a-z-]+:\s*)?(--ae-(?:glass|control|progress)-[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/gi;
const RAW_PALETTE_VAR_RE =
  /var\s*\(\s*(--ae-(?:dark|light)-[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/gi;
const TW_RAW_PALETTE_VAR_RE =
  /-\(\s*(?:[a-z-]+:\s*)?(--ae-(?:dark|light)-[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/gi;
const UI_SLOT_SELECTOR_RE = /\[\s*data-slot(?=[\s=~|^$*\]])/gi;
const THEME_BRANCH_SELECTOR_RE =
  /\[\s*data-theme\s*[~|^$*]?=|\.(?:dark|light)(?=$|[^a-zA-Z0-9_-])/i;
const CUSTOM_PROP_DECL_RE = /(^|[^a-zA-Z0-9_-])(--[a-zA-Z0-9_-]+)\s*:/g;
const GLANCE_COLOR_ALIAS_NAME_RE = /^--color-[a-z-]+$/i;
const GLANCE_COLOR_ALIAS_VAL_RE = /^\s*var\(\s*--ae-[a-z0-9-]+\s*\)\s*$/i;
const COLOR_FN_RE =
  /(^|[^a-z0-9_-])((?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)\s*\(\s*(?:[0-9]|\.[0-9]))/gi;
const HEX_COLOR_RE = /(^|[^a-zA-Z0-9_-])(#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{4}|[0-9a-fA-F]{3}))(?=[^a-zA-Z0-9_-]|$)/g;
const REDUCED_MOTION_RE = /^@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)$/i;
const DATA_MOTION_REDUCED_SELECTOR_RE =
  /^\[data-motion\s*=\s*(?:["']reduced["']|reduced)\](?:\s+\*?(?:::?(?:before|after))?)?$/i;

interface BlockContext {
  readonly isHtmlOrBody: boolean;
  readonly isHtmlOrBodySubject: boolean;
  readonly isTokenOwnerSelector: boolean;
  readonly isThemeBranchSelector: boolean;
  readonly isReducedMotion: boolean;
  readonly isPropertyRule: boolean;
  readonly isKeyframes: boolean;
  readonly isHiddenPreflight: boolean;
  readonly layerName: string | undefined;
  readonly isGlanceShimScope: boolean;
  readonly overrideClassSelector: string | undefined;
  readonly isSurfaceHackExempt: boolean;
  readonly componentSurfaceHackSelector: string | undefined;
  readonly isRootHtmlOnly: boolean;
  readonly isInlineCodeOnly: boolean;
  readonly isFocusVisibleSelector: boolean;
}

export interface SourceCssLintOptions {
  readonly strictPrimitives?: boolean;
  readonly allowedCssSelectors?: ReadonlySet<string> | readonly string[];
  readonly allowedCssVars?: ReadonlySet<string> | readonly string[];
  readonly requireTailwindImport?: boolean;
  readonly isLibraryCss?: boolean;
  readonly exportedCssVars?: ReadonlySet<string>;
}

const LAYER_BLOCK_RE = /^@layer\s+([a-zA-Z0-9_-]+)\s*$/i;
const CLASS_SELECTOR_RE = /\.[a-zA-Z_-][a-zA-Z0-9_-]*/;
const CSS_CLASS_TOKEN_RE = /\.((?:\\.|[a-zA-Z0-9_-])+)/g;
const TAILWIND_UTILITY_EXACT_CLASSES = new Set([
  'flex',
  'inline-flex',
  'grid',
  'inline-grid',
  'block',
  'inline-block',
  'inline',
  'hidden',
  'contents',
  'flow-root',
  'table',
  'table-row',
  'table-cell',
  'relative',
  'absolute',
  'fixed',
  'sticky',
  'static',
  'grow',
  'shrink',
  'truncate',
  'sr-only',
  'not-sr-only',
  'border',
  'rounded',
  'shadow',
  'uppercase',
  'lowercase',
  'capitalize',
  'italic',
  'underline',
  'line-through',
  'no-underline',
  'flex-row',
  'flex-col',
  'flex-wrap',
  'flex-nowrap',
  'flex-1',
  'flex-auto',
  'flex-none',
]);
const TAILWIND_UTILITY_CLASS_PATTERNS: readonly RegExp[] = [
  /^(?:gap(?:-[xy])?|p[xytrblse]?|m[xytrblse]?|space-[xy])-(?:\d+(?:\.\d+)?|px|auto)$/,
  /^(?:items-(?:start|end|center|baseline|stretch)|justify-(?:normal|start|end|center|between|around|evenly|stretch)|self-(?:auto|start|end|center|stretch|baseline)|place-(?:content|items|self)-[a-z]+|shrink-\d+|grow-\d+|basis-(?:\d+(?:\.\d+)?|auto|full|\d+\/\d+)|order-(?:\d+|first|last|none)|col-(?:span-(?:\d+|full)|start-\d+|end-\d+|auto)|row-(?:span-(?:\d+|full)|start-\d+|end-\d+|auto)|grid-(?:cols|rows)-(?:\d+|none|subgrid))$/,
  /^(?:text-(?:xs|sm|base|lg|xl|[2-9]xl|left|center|right|justify|start|end|wrap|nowrap|balance|pretty|ellipsis|clip|ink|ink-muted|ink-subtle|accent|ok|info|warn|danger|media-ink|white|black)|font-(?:sans|mono|serif|thin|extralight|light|normal|medium|semibold|bold|extrabold|black)|leading-(?:none|tight|snug|normal|relaxed|loose|\d+)|tracking-(?:tighter|tight|normal|wide|wider|widest)|whitespace-(?:normal|nowrap|pre|pre-line|pre-wrap|break-spaces))$/,
  /^(?:(?:min-|max-)?(?:w|h)-(?:\d+(?:\.\d+)?|full|screen|dvh|svh|lvh|auto|fit|min|max|none|px|\d+\/\d+)|size-(?:\d+(?:\.\d+)?|full|auto|px))$/,
  /^(?:(?:inset(?:-[xy])?|top|right|bottom|left|start|end)-(?:\d+(?:\.\d+)?|auto|full|px|\d+\/\d+)|z-(?:\d+|auto)|overflow(?:-[xy])?-(?:auto|hidden|clip|visible|scroll))$/,
  /^(?:rounded-(?:none|xs|sm|md|lg|xl|[2-9]xl|full)|shadow-(?:none|2xs|xs|sm|md|lg|xl|2xl|inner)|opacity-\d+|bg-(?:canvas|surface|surface-elevated|surface-muted|accent|ok|info|warn|danger|media-stage|media-scrim|transparent|current|white|black)|border-(?:border|accent|ok|info|warn|danger|transparent|current|[0248]|t|r|b|l|x|y))$/,
];

function findTailwindUtilityClass(selector: string): string | null {
  const stripped = stripBrackets(selector);
  CSS_CLASS_TOKEN_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = CSS_CLASS_TOKEN_RE.exec(stripped)) !== null) {
    const className = match[1]!.replace(/\\(.)/g, '$1');
    if (
      TAILWIND_UTILITY_EXACT_CLASSES.has(className) ||
      TAILWIND_UTILITY_CLASS_PATTERNS.some((re) => re.test(className))
    ) {
      return className;
    }
  }
  return null;
}
const RADIAL_GRADIENT_RE = /(^|[^a-z0-9_-])radial-gradient\s*\(/i;
const SURFACE_HACK_EXEMPT_SELECTOR_RE = /^(?:\.docs-prose(?:$|[ >+~.:[#_-])|\.hljs-[a-zA-Z0-9_-])/;
const DATA_THEME_ATTR_RE = /^\s*data-theme\s*[~|^$*]?=\s*([\s\S]*)$/i;
const ATTR_VALUE_RE = /^(?:"([^"]*)"|'([^']*)'|([^\s"'=]+))(?:\s+[is])?$/i;
const CSS_EASING_PROP_RE = /^(?:(?:transition|animation)-timing-function|transition|animation)$/;
const CUBIC_BEZIER_RE = /(^|[^a-z0-9_-])(cubic-bezier\s*\()/gi;
const DISALLOWED_EASING_KW_RE = /(^|[^a-z0-9_-])(ease-in|ease)(?=[^a-z0-9_-]|$)/gi;
const ALLOWED_EASING_HINT =
  'ease-out, ease-in-out, linear, step-start, step-end, steps(...), var(--ease-out), var(--ease-in-out), var(--ease-spring), var(--ae-ease-spring), inherit, initial, or unset';
const CSS_RADIUS_PROP_RE = /^border-(?:[a-z-]+-)?radius$/;
const ALLOWED_CSS_RADIUS_TOKEN_RE =
  /^(?:0|0px|inherit|initial|unset|50%|9999px|var\(\s*--ae-radius-(?:md|lg|full)\s*\))$/i;
const CSS_TIME_TOKEN_RE = /^(?:\d+(?:\.\d+)?|\.\d+)(ms|s)$/i;
const CSS_DEFAULT_DURATION_VAR_RE = /^var\(\s*--default-transition-duration\s*\)$/i;
const CSS_OUTLINE_PROP_RE = /^outline(?:-(?:color|width|style|offset))?$/;
const FOCUS_VISIBLE_SELECTOR_RE = /:focus-visible(?=$|[^a-zA-Z0-9_-])/i;
const RELATIVE_EM_RE = /^\s*(?:\d+(?:\.\d+)?|\.\d+)em\s*$/i;
const INLINE_CODE_TAG_RE = /^(?:code|pre|kbd|samp)(?=$|[^a-z0-9_-])/;
const CSS_SURFACE_COLOR_BORDER_PROP_RE =
  /^(?:background(?:-(?:color|image|clip|origin|size|position|repeat|attachment))?|color|border(?:-(?:top|right|bottom|left|inline|block|start|end|width|style|color|radius|spacing))?(?:-(?:width|style|color|radius))?|border-(?:top|bottom)-(?:left|right)-radius|border-(?:start|end)-(?:start|end)-radius|outline(?:-(?:color|width|style|offset))?|box-shadow|text-shadow|backdrop-filter|fill|stroke)$/;
const CSS_APPLY_SURFACE_COLOR_BORDER_RE =
  /^(?:bg-|border(?!-(?:collapse|separate)$)|outline|shadow|drop-shadow|inset-shadow|ring|inset-ring|backdrop-|fill-|stroke-|text-(?!left$|center$|right$|start$|end$|justify$|wrap$|nowrap$|balance$|pretty$|ellipsis$|clip$|truncate$|(?:xs|sm|base|lg|xl|[2-9]xl)(?:\/[a-zA-Z0-9._-]+)?$))/;

function isGlanceShimSelector(selector: string): boolean {
  return /^\.glance-shim(?:$|[ >+~.:[#])/.test(selector.trim());
}

function isExemptSurfaceHackSelector(selector: string): boolean {
  const trimmed = selector.trim();
  if (!trimmed) return false;
  return SURFACE_HACK_EXEMPT_SELECTOR_RE.test(trimmed) || isGlanceShimSelector(trimmed);
}

function isUnlayeredOrUtilitiesLayer(layerName: string | undefined): boolean {
  return layerName === undefined || layerName === 'utilities';
}

function stripBrackets(selector: string): string {
  let out = '';
  let depth = 0;
  for (let i = 0; i < selector.length; i += 1) {
    const ch = selector[i]!;
    if (ch === '[') depth += 1;
    else if (ch === ']' && depth > 0) depth -= 1;
    else if (depth === 0) out += ch;
  }
  return out;
}

function hasClassSelector(selector: string): boolean {
  return CLASS_SELECTOR_RE.test(stripBrackets(selector));
}

function countNewlines(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text[i] === '\n') n += 1;
  }
  return n;
}

/**
 * Strips CSS comments while keeping quoted string interiors in `raw` and
 * stripping them in `clean`, preserving exact newline positions.
 */
function scanCommentsAndStrings(raw: string): { clean: string; commentsStripped: string } {
  const cleanOut: string[] = [];
  const rawOut: string[] = [];
  let i = 0;
  while (i < raw.length) {
    const ch = raw[i]!;
    const next = raw[i + 1] ?? '';
    if (ch === '/' && next === '*') {
      i += 2;
      while (i < raw.length) {
        if (raw[i] === '*' && raw[i + 1] === '/') {
          cleanOut.push(' ');
          rawOut.push(' ');
          i += 2;
          break;
        }
        if (raw[i] === '\n') {
          cleanOut.push('\n');
          rawOut.push('\n');
        }
        i += 1;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      const quote = ch;
      cleanOut.push(quote);
      rawOut.push(quote);
      i += 1;
      while (i < raw.length) {
        const sc = raw[i]!;
        if (sc === '\\' && i + 1 < raw.length) {
          const esc = raw[i + 1]!;
          rawOut.push(sc, esc);
          if (esc === '\n') cleanOut.push('\n');
          i += 2;
          continue;
        }
        if (sc === quote) {
          cleanOut.push(quote);
          rawOut.push(quote);
          i += 1;
          break;
        }
        rawOut.push(sc);
        if (sc === '\n') cleanOut.push('\n');
        i += 1;
      }
      continue;
    }
    cleanOut.push(ch);
    rawOut.push(ch);
    i += 1;
  }
  return { clean: cleanOut.join(''), commentsStripped: rawOut.join('') };
}

function splitTopLevel(input: string, isDelimiter: (ch: string) => boolean): string[] {
  const parts: string[] = [];
  let parenDepth = 0;
  let bracketDepth = 0;
  let quote: string | undefined;
  let start = 0;
  for (let i = 0; i < input.length; i += 1) {
    const ch = input[i]!;
    if (quote) {
      if (ch === '\\') i += 1;
      else if (ch === quote) quote = undefined;
      continue;
    }
    if (ch === '"' || ch === "'") quote = ch;
    else if (ch === '(') parenDepth += 1;
    else if (ch === ')' && parenDepth > 0) parenDepth -= 1;
    else if (ch === '[') bracketDepth += 1;
    else if (ch === ']' && bracketDepth > 0) bracketDepth -= 1;
    else if (parenDepth === 0 && bracketDepth === 0 && isDelimiter(ch)) {
      parts.push(input.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(input.slice(start));
  return parts;
}

function isRootHtmlOnlySelector(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower || lower.startsWith('@')) return false;
  const parts = splitTopLevel(lower, (ch) => ch === ',').map((p) => p.trim()).filter(Boolean);
  return parts.length > 0 && parts.every((part) => part === 'html' || part === ':root');
}

function isInlineCodeOnlySubjectSelector(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower || lower.startsWith('@')) return false;
  const parts = splitTopLevel(lower, (ch) => ch === ',').map((p) => p.trim()).filter(Boolean);
  if (parts.length === 0) return false;
  return parts.every((part) => {
    const compounds = splitTopLevel(
      part,
      (ch) =>
        ch === ' ' ||
        ch === '\t' ||
        ch === '\r' ||
        ch === '\n' ||
        ch === '>' ||
        ch === '+' ||
        ch === '~',
    )
      .map((c) => c.trim())
      .filter(Boolean);
    const subject = compounds[compounds.length - 1];
    return Boolean(subject && INLINE_CODE_TAG_RE.test(subject));
  });
}

function parseTimeMs(token: string): number | null {
  const match = CSS_TIME_TOKEN_RE.exec(token);
  if (!match) return null;
  const numeric = Number.parseFloat(token);
  if (!Number.isFinite(numeric)) return null;
  return match[1]!.toLowerCase() === 's' ? numeric * 1000 : numeric;
}

function isAllowedDurationToken(token: string): boolean {
  if (CSS_DEFAULT_DURATION_VAR_RE.test(token)) return true;
  const ms = parseTimeMs(token);
  if (ms === null) return false;
  return ms === 150 || ms === 250;
}

function checkDisallowedDuration(
  file: string,
  prop: string,
  val: string,
  baseLine: number,
  inReducedMotion: boolean,
  out: LintViolation[],
): void {
  if (inReducedMotion) return;
  if (prop === 'transition-duration') {
    out.push({
      file,
      line: baseLine,
      rule: 'css-disallowed-duration',
      message: 'transition-duration override is forbidden in app CSS (inherit 150ms default from @azylman/aerial-ui theme.css)',
    });
    return;
  }
  const cleaned = val.replace(/!\s*important\s*$/i, '');
  if (prop === 'animation-duration') {
    const items = splitTopLevel(cleaned, (ch) => ch === ',');
    let offset = 0;
    for (const item of items) {
      const leadWs = item.length - item.trimStart().length;
      const tok = item.trim();
      if (tok && !/^(?:inherit|initial|unset)$/i.test(tok) && !isAllowedDurationToken(tok)) {
        out.push({
          file,
          line: baseLine + countNewlines(cleaned.slice(0, offset + leadWs)),
          rule: 'css-disallowed-duration',
          message: `disallowed animation-duration "${tok}" is forbidden in app CSS (use 150ms, 250ms, or var(--default-transition-duration))`,
        });
      }
      offset += item.length + 1;
    }
    return;
  }
  if (prop === 'animation' || prop === 'transition') {
    const items = splitTopLevel(cleaned, (ch) => ch === ',');
    let offset = 0;
    for (const item of items) {
      let i = 0;
      let depth = 0;
      let tokenStart = -1;
      let foundFirstTime = false;
      const inspectToken = (endIdx: number) => {
        if (tokenStart === -1 || foundFirstTime) {
          tokenStart = -1;
          return;
        }
        const tok = item.slice(tokenStart, endIdx).trim();
        const startOffset = offset + tokenStart;
        tokenStart = -1;
        if (!tok) return;
        if (CSS_DEFAULT_DURATION_VAR_RE.test(tok)) {
          foundFirstTime = true;
          return;
        }
        const ms = parseTimeMs(tok);
        if (ms !== null) {
          foundFirstTime = true;
          if (ms !== 150 && ms !== 250) {
            out.push({
              file,
              line: baseLine + countNewlines(cleaned.slice(0, startOffset)),
              rule: 'css-disallowed-duration',
              message: `disallowed ${prop} duration "${tok}" is forbidden in app CSS (use 150ms, 250ms, or var(--default-transition-duration))`,
            });
          }
        }
      };
      while (i < item.length) {
        const ch = item[i]!;
        if (ch === '(') {
          if (tokenStart === -1) tokenStart = i;
          depth += 1;
        } else if (ch === ')') {
          if (depth > 0) depth -= 1;
        } else if (depth === 0 && /\s/.test(ch)) {
          inspectToken(i);
        } else if (tokenStart === -1) {
          tokenStart = i;
        }
        i += 1;
      }
      inspectToken(item.length);
      offset += item.length + 1;
    }
  }
}

function isHtmlOrBodySelector(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower || lower.startsWith('@')) return false;
  return lower.split(',').some((part) => {
    const q = part.trim();
    return /(^|[\s>+~])(html|body)(?=$|[^a-z0-9_-])/.test(q);
  });
}

function isHtmlOrBodySubjectSelector(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower || lower.startsWith('@')) return false;
  return splitTopLevel(lower, (ch) => ch === ',').some((part) => {
    const compounds = splitTopLevel(
      part.trim(),
      (ch) =>
        ch === ' ' ||
        ch === '\t' ||
        ch === '\r' ||
        ch === '\n' ||
        ch === '>' ||
        ch === '+' ||
        ch === '~',
    )
      .map((c) => c.trim())
      .filter(Boolean);
    const subject = compounds[compounds.length - 1];
    return Boolean(subject && /^(html|body)(?=$|[^a-z0-9_-])/.test(subject));
  });
}

function isTokenOwnerSelector(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower) return false;
  if (lower.startsWith('@')) {
    return /^@(?:theme|property)\b/.test(lower) || /^@layer\s+theme\b/.test(lower);
  }
  const parts = lower.split(',').map((p) => p.trim()).filter(Boolean);
  return (
    parts.length > 0 &&
    parts.every(
      (part) =>
        /^:root\b/.test(part) ||
        /^:host\b/.test(part) ||
        /\[data-theme\b/.test(part) ||
        /^html\.(dark|light)\b/.test(part) ||
        /^\.(dark|light)\b/.test(part),
    )
  );
}

const HIDDEN_PREFLIGHT_RE = /\[hidden\]:where\(:not\(\[hidden=until-found\]\)\)/i;

function isReducedMotionPrelude(prelude: string): boolean {
  const normalized = prelude.trim().replace(/\s+/g, ' ');
  if (REDUCED_MOTION_RE.test(normalized)) return true;
  const parts = normalized.split(',').map((part) => part.trim()).filter(Boolean);
  return parts.length > 0 && parts.every((part) => DATA_MOTION_REDUCED_SELECTOR_RE.test(part));
}

function isHiddenPreflightPrelude(prelude: string): boolean {
  return HIDDEN_PREFLIGHT_RE.test(prelude);
}

function isThemeBranchSelectorPrelude(prelude: string): boolean {
  const lower = prelude.trim().toLowerCase();
  if (!lower || lower.startsWith('@')) return false;
  return THEME_BRANCH_SELECTOR_RE.test(lower);
}

function isSafeTailwindZeroHex(
  token: string,
  declProp: string,
  val: string,
  inTokenOrProperty: boolean,
  allowTransparentHex: boolean,
): boolean {
  if (inTokenOrProperty) return true;
  if (token.toLowerCase() === '#0000') {
    if (declProp === 'initial-value') return true;
    if (allowTransparentHex && val.trim().toLowerCase() === '#0000') return true;
  }
  return false;
}

function checkDisallowedRadius(
  file: string,
  prop: string,
  val: string,
  baseLine: number,
  out: LintViolation[],
): void {
  if (!CSS_RADIUS_PROP_RE.test(prop)) return;
  const cleaned = val.replace(/!\s*important\s*$/i, '');
  let buf = '';
  let bufStart = 0;
  let depth = 0;
  const flush = (endIdx: number): void => {
    const raw = buf;
    const leadWs = raw.length - raw.trimStart().length;
    const tok = raw.trim();
    buf = '';
    if (!tok || tok === '/') return;
    if (!ALLOWED_CSS_RADIUS_TOKEN_RE.test(tok)) {
      const line = baseLine + countNewlines(cleaned.slice(0, bufStart + leadWs));
      out.push({
        file,
        line,
        rule: 'css-disallowed-radius',
        message: `disallowed ${prop} value "${tok}" is forbidden (use var(--ae-radius-md), var(--ae-radius-lg), var(--ae-radius-full), 0, 0px, 50%, 9999px, inherit, initial, or unset)`,
      });
    }
    void endIdx;
  };
  for (let i = 0; i < cleaned.length; i += 1) {
    const ch = cleaned[i]!;
    if (ch === '(') depth += 1;
    else if (ch === ')' && depth > 0) depth -= 1;
    if (depth === 0 && (/\s/.test(ch) || ch === '/')) {
      flush(i);
      bufStart = i + 1;
    } else {
      if (buf.length === 0) bufStart = i;
      buf += ch;
    }
  }
  flush(cleaned.length);
}

function checkInvalidThemeSelectors(
  file: string,
  rawPrelude: string,
  baseLine: number,
  out: LintViolation[],
): void {
  let i = 0;
  let quote: string | undefined;
  while (i < rawPrelude.length) {
    const ch = rawPrelude[i]!;
    if (quote) {
      if (ch === '\\') i += 2;
      else {
        if (ch === quote) quote = undefined;
        i += 1;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      i += 1;
      continue;
    }
    if (ch !== '[') {
      i += 1;
      continue;
    }
    const openIdx = i;
    i += 1;
    let attrQuote: string | undefined;
    let closeIdx = -1;
    while (i < rawPrelude.length) {
      const ac = rawPrelude[i]!;
      if (attrQuote) {
        if (ac === '\\') i += 2;
        else {
          if (ac === attrQuote) attrQuote = undefined;
          i += 1;
        }
        continue;
      }
      if (ac === '"' || ac === "'") {
        attrQuote = ac;
        i += 1;
        continue;
      }
      if (ac === ']') {
        closeIdx = i;
        i += 1;
        break;
      }
      i += 1;
    }
    if (closeIdx === -1) break;
    const inner = rawPrelude.slice(openIdx + 1, closeIdx);
    const attrMatch = DATA_THEME_ATTR_RE.exec(inner);
    if (!attrMatch) continue;
    const rawVal = attrMatch[1]!.trim();
    const valMatch = ATTR_VALUE_RE.exec(rawVal);
    const value = valMatch ? (valMatch[1] ?? valMatch[2] ?? valMatch[3] ?? '') : rawVal;
    const normalized = value.trim().toLowerCase();
    if (valMatch && (normalized === 'dark' || normalized === 'light')) continue;
    out.push({
      file,
      line: baseLine + countNewlines(rawPrelude.slice(0, openIdx)),
      rule: 'css-invalid-theme-selector',
      message: `invalid data-theme selector value "${value}" (only "dark" or "light" are allowed)`,
    });
  }
}

function checkDisallowedEasing(
  file: string,
  prop: string,
  val: string,
  baseLine: number,
  out: LintViolation[],
): void {
  if (!CSS_EASING_PROP_RE.test(prop)) return;
  const cleaned = val.replace(/!\s*important\s*$/i, '');

  CUBIC_BEZIER_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = CUBIC_BEZIER_RE.exec(cleaned)) !== null) {
    const lead = match[1]!;
    const startIdx = match.index + lead.length;
    const closeIdx = cleaned.indexOf(')', startIdx);
    const fnCall = (
      closeIdx === -1
        ? `${cleaned.slice(startIdx, startIdx + 32)}...`
        : cleaned.slice(startIdx, closeIdx + 1)
    ).replace(/\s+/g, ' ');
    out.push({
      file,
      line: baseLine + countNewlines(cleaned.slice(0, startIdx)),
      rule: 'css-disallowed-easing',
      message: `disallowed ${prop} easing "${fnCall}" is forbidden (use ${ALLOWED_EASING_HINT})`,
    });
  }

  DISALLOWED_EASING_KW_RE.lastIndex = 0;
  while ((match = DISALLOWED_EASING_KW_RE.exec(cleaned)) !== null) {
    const lead = match[1]!;
    const token = match[2]!;
    const startIdx = match.index + lead.length;
    out.push({
      file,
      line: baseLine + countNewlines(cleaned.slice(0, startIdx)),
      rule: 'css-disallowed-easing',
      message: `disallowed ${prop} easing "${token}" is forbidden (use ${ALLOWED_EASING_HINT})`,
    });
  }
}

function checkColorLiterals(
  file: string,
  val: string,
  baseLine: number,
  rule: string,
  declProp: string,
  allowToken: boolean,
  allowTransparentHex: boolean,
  out: LintViolation[],
): void {
  HEX_COLOR_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = HEX_COLOR_RE.exec(val)) !== null) {
    const lead = match[1]!;
    const token = match[2]!;
    if (!isSafeTailwindZeroHex(token, declProp, val, allowToken, allowTransparentHex)) {
      const line = baseLine + countNewlines(val.slice(0, match.index + lead.length));
      out.push({
        file,
        line,
        rule,
        message: `hardcoded hex color "${token}" is forbidden (use var(--ae-*) tokens)`,
      });
    }
  }

  COLOR_FN_RE.lastIndex = 0;
  while ((match = COLOR_FN_RE.exec(val)) !== null) {
    const lead = match[1]!;
    const startIdx = match.index + lead.length;
    const closeIdx = val.indexOf(')', startIdx);
    const fnCall = (closeIdx === -1 ? `${val.slice(startIdx, startIdx + 24)}...` : val.slice(startIdx, closeIdx + 1)).replace(/\s+/g, ' ');
    const line = baseLine + countNewlines(val.slice(0, startIdx));
    out.push({
      file,
      line,
      rule,
      message: `hardcoded color function "${fnCall}" is forbidden (use var(--ae-*) or rgb(var(--ae-*-rgb) / alpha))`,
    });
  }
}

function checkLegacyAliases(file: string, text: string, baseLine: number, out: LintViolation[]): void {
  LEGACY_ALIAS_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = LEGACY_ALIAS_RE.exec(text)) !== null) {
    const lead = match[1]!;
    const token = match[2]!;
    out.push({
      file,
      line: baseLine + countNewlines(text.slice(0, match.index + lead.length)),
      rule: 'css-legacy-var',
      message: `legacy CSS variable "${token}" is forbidden (use canonical --ae-* tokens)`,
    });
  }
}

function checkLegacyClasses(file: string, text: string, baseLine: number, out: LintViolation[]): void {
  LEGACY_CLASS_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = LEGACY_CLASS_RE.exec(text)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(text.slice(0, match.index)),
      rule: 'css-legacy-class',
      message: `legacy CSS class ".${match[1]}" is forbidden (use Tailwind utilities and @aerial/ui)`,
    });
  }
}

function checkPrivateAeVars(
  file: string,
  text: string,
  baseLine: number,
  out: LintViolation[],
  includeTwShorthand = false,
): void {
  const patterns = includeTwShorthand
    ? [PRIVATE_AE_VAR_RE, TW_PRIVATE_AE_VAR_RE]
    : [PRIVATE_AE_VAR_RE];
  for (const re of patterns) {
    re.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = re.exec(text)) !== null) {
      const token = match[1]!;
      out.push({
        file,
        line: baseLine + countNewlines(text.slice(0, match.index)),
        rule: 'css-private-ae-var',
        message: `private @aerial/ui CSS variable "${token}" is forbidden in app CSS (use public semantic --ae-* tokens)`,
      });
    }
  }
}

function checkRawPaletteVars(
  file: string,
  text: string,
  baseLine: number,
  out: LintViolation[],
): void {
  for (const re of [RAW_PALETTE_VAR_RE, TW_RAW_PALETTE_VAR_RE]) {
    re.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = re.exec(text)) !== null) {
      const token = match[1]!;
      out.push({
        file,
        line: baseLine + countNewlines(text.slice(0, match.index)),
        rule: 'css-raw-palette-var',
        message: `raw palette CSS variable "${token}" is forbidden in app CSS (use adaptive semantic --ae-* tokens, or --ae-media-* tokens for photo/video overlays)`,
      });
    }
  }
}

function checkUiSlotSelectors(file: string, prelude: string, baseLine: number, out: LintViolation[]): void {
  UI_SLOT_SELECTOR_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = UI_SLOT_SELECTOR_RE.exec(prelude)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(prelude.slice(0, match.index)),
      rule: 'css-ui-slot-override',
      message: 'selector targeting internal "[data-slot...]" is forbidden in app CSS (use @aerial/ui props/variants)',
    });
  }
}

function checkImportant(file: string, text: string, baseLine: number, rule: string, out: LintViolation[]): void {
  IMPORTANT_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = IMPORTANT_RE.exec(text)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(text.slice(0, match.index)),
      rule,
      message: '!important is forbidden (web/ui/src/styles/theme.css owns reduced-motion globally)',
    });
  }
}

function walkCssBlocks(
  raw: string,
  onPrelude: (
    prelude: string,
    line: number,
    stack: readonly BlockContext[],
    rawPrelude: string,
  ) => BlockContext,
  onDeclaration: (stmt: string, line: number, stack: readonly BlockContext[]) => void,
): void {
  const { clean, commentsStripped } = scanCommentsAndStrings(raw);
  const stack: BlockContext[] = [];
  let curLine = 1;
  let stmt = '';
  let rawStmt = '';
  let stmtLine = 1;
  let rawIdx = 0;

  const advanceLine = (ch: string) => {
    if (ch === '\n') curLine += 1;
  };

  for (let i = 0; i < clean.length; i += 1) {
    const ch = clean[i]!;
    if (ch === '{') {
      const ctx = onPrelude(stmt, stmtLine, stack, rawStmt);
      stack.push(ctx);
      stmt = '';
      rawStmt = '';
      stmtLine = curLine;
      rawIdx += 1;
    } else if (ch === '}') {
      onDeclaration(stmt, stmtLine, stack);
      stack.pop();
      stmt = '';
      rawStmt = '';
      stmtLine = curLine;
      rawIdx += 1;
    } else if (ch === ';') {
      onDeclaration(stmt, stmtLine, stack);
      stmt = '';
      rawStmt = '';
      stmtLine = curLine;
      rawIdx += 1;
    } else if (ch === '"' || ch === "'") {
      const quote = ch;
      stmt += quote;
      rawStmt += commentsStripped[rawIdx]!;
      rawIdx += 1;
      // Copy original quoted string interior into rawStmt while clean holds only newlines.
      while (rawIdx < commentsStripped.length) {
        const rc = commentsStripped[rawIdx]!;
        if (rc === '\\' && rawIdx + 1 < commentsStripped.length) {
          const esc = commentsStripped[rawIdx + 1]!;
          rawStmt += rc + esc;
          rawIdx += 2;
          if (esc === '\n') {
            i += 1;
            stmt += '\n';
            curLine += 1;
          }
          continue;
        }
        rawStmt += rc;
        rawIdx += 1;
        if (rc === quote) {
          i += 1;
          stmt += quote;
          break;
        }
        if (rc === '\n') {
          i += 1;
          stmt += '\n';
          curLine += 1;
        }
      }
    } else {
      if (stmt.length === 0 && (ch === ' ' || ch === '\t' || ch === '\r' || ch === '\n')) {
        advanceLine(ch);
        stmtLine = curLine;
        rawIdx += 1;
        continue;
      }
      stmt += ch;
      rawStmt += ch;
      advanceLine(ch);
      rawIdx += 1;
    }
  }
  if (stmt.trim() !== '') {
    onDeclaration(stmt, stmtLine, stack);
  }
}

function nextContext(
  prelude: string,
  stack: readonly BlockContext[],
  isGlanceShimScope = false,
  overrideClassSelector?: string,
  rawPrelude?: string,
  isSurfaceHackExempt = false,
  componentSurfaceHackSelector?: string,
): BlockContext {
  const trimmed = prelude.trim();
  const parent = stack[stack.length - 1];
  const isAtRule = trimmed.startsWith('@');
  const layerMatch = LAYER_BLOCK_RE.exec(trimmed);
  const layerName = layerMatch ? layerMatch[1]!.toLowerCase() : parent?.layerName;
  const isReducedMotion =
    Boolean(parent?.isReducedMotion) || isReducedMotionPrelude(rawPrelude ?? trimmed);
  const isTokenOwner =
    Boolean(parent?.isTokenOwnerSelector) || isTokenOwnerSelector(trimmed);
  const isThemeBranchSelector =
    Boolean(parent?.isThemeBranchSelector) || isThemeBranchSelectorPrelude(trimmed);
  const isPropertyRule =
    Boolean(parent?.isPropertyRule) || /^@property\b/i.test(trimmed);
  const isKeyframes =
    Boolean(parent?.isKeyframes) || /^@keyframes\b/i.test(trimmed);
  const isHiddenPreflight =
    Boolean(parent?.isHiddenPreflight) || isHiddenPreflightPrelude(trimmed);
  const isHtmlOrBody = isAtRule
    ? Boolean(parent?.isHtmlOrBody)
    : isHtmlOrBodySelector(trimmed);
  const isHtmlOrBodySubject = isAtRule
    ? Boolean(parent?.isHtmlOrBodySubject)
    : isHtmlOrBodySubjectSelector(trimmed);
  const isRootHtmlOnly = isAtRule
    ? Boolean(parent?.isRootHtmlOnly)
    : isRootHtmlOnlySelector(trimmed);
  const isInlineCodeOnly = isAtRule
    ? Boolean(parent?.isInlineCodeOnly)
    : isInlineCodeOnlySubjectSelector(trimmed);
  const isFocusVisibleSelector = isAtRule
    ? Boolean(parent?.isFocusVisibleSelector)
    : Boolean(parent?.isFocusVisibleSelector) || FOCUS_VISIBLE_SELECTOR_RE.test(trimmed);

  return {
    isHtmlOrBody,
    isHtmlOrBodySubject,
    isTokenOwnerSelector: isTokenOwner,
    isThemeBranchSelector,
    isReducedMotion,
    isPropertyRule,
    isKeyframes,
    isHiddenPreflight,
    layerName,
    isGlanceShimScope: isAtRule
      ? Boolean(parent?.isGlanceShimScope)
      : isGlanceShimScope,
    overrideClassSelector: isAtRule
      ? parent?.overrideClassSelector
      : overrideClassSelector,
    isSurfaceHackExempt: isAtRule
      ? Boolean(parent?.isSurfaceHackExempt)
      : isSurfaceHackExempt,
    componentSurfaceHackSelector: isAtRule
      ? parent?.componentSurfaceHackSelector
      : componentSurfaceHackSelector,
    isRootHtmlOnly,
    isInlineCodeOnly,
    isFocusVisibleSelector,
  };
}

function stripTailwindModifiers(tok: string): string {
  const segments = splitTopLevel(tok, (ch) => ch === ':');
  const utility = segments[segments.length - 1] ?? tok;
  return utility.replace(/^!+|!+$/g, '').replace(/^-/, '');
}

const CSS_VAR_REF_RE = /var\s*\(\s*(--[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/g;
const VIEWPORT_VH_RE = /(?:^|[^0-9a-zA-Z_.])(100vh)(?=[^a-zA-Z0-9_-]|$)/gi;

function checkViewportVhCss(
  file: string,
  text: string,
  baseLine: number,
  out: LintViolation[],
): void {
  VIEWPORT_VH_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = VIEWPORT_VH_RE.exec(text)) !== null) {
    const startIdx = match.index + match[0].indexOf(match[1]!);
    out.push({
      file,
      line: baseLine + countNewlines(text.slice(0, startIdx)),
      rule: 'css-layout-viewport-vh',
      message: 'raw "100vh" is forbidden in CSS (use "100dvh" for mobile browser chrome safety)',
    });
  }
}

function checkUndefinedCssVars(
  file: string,
  text: string,
  baseLine: number,
  locallyDefinedVars: ReadonlySet<string>,
  exportedCssVars: ReadonlySet<string>,
  allowedCssVars: ReadonlySet<string>,
  out: LintViolation[],
): void {
  CSS_VAR_REF_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = CSS_VAR_REF_RE.exec(text)) !== null) {
    const token = match[1]!;
    if (token.startsWith('--tw-')) continue;
    if (
      locallyDefinedVars.has(token) ||
      exportedCssVars.has(token) ||
      allowedCssVars.has(token)
    ) {
      continue;
    }
    out.push({
      file,
      line: baseLine + countNewlines(text.slice(0, match.index)),
      rule: 'css-undefined-var',
      message: `CSS custom property "${token}" is neither defined locally in ${file} nor exported by @azylman/aerial-ui`,
    });
  }
}

function checkApply(
  file: string,
  text: string,
  baseLine: number,
  inHtmlOrBodySubject: boolean,
  locallyDefinedVars: ReadonlySet<string>,
  exportedCssVars: ReadonlySet<string>,
  allowedCssVars: ReadonlySet<string>,
  out: LintViolation[],
): void {
  const applyMatch = /^\s*@apply\s+/i.exec(text);
  if (!applyMatch) return;
  const body = text.slice(applyMatch[0].length);
  const bodyLine = baseLine + countNewlines(applyMatch[0]);
  const colorBody = body.replace(/_/g, ' ');

  checkLegacyAliases(file, body, bodyLine, out);
  checkPrivateAeVars(file, body, bodyLine, out, true);
  checkRawPaletteVars(file, body, bodyLine, out);
  checkUndefinedCssVars(
    file,
    body,
    bodyLine,
    locallyDefinedVars,
    exportedCssVars,
    allowedCssVars,
    out,
  );
  checkColorLiterals(file, colorBody, bodyLine, 'css-color-literal', '@apply', false, false, out);
  checkViewportVhCss(file, body, bodyLine, out);
  checkImportant(file, body, bodyLine, 'css-important', out);

  const tokenRe = /\S+/g;
  let match: RegExpExecArray | null;
  while ((match = tokenRe.exec(body)) !== null) {
    const tok = match[0];
    const tokLine = bodyLine + countNewlines(body.slice(0, match.index));
    const baseTok = stripTailwindModifiers(tok);
    if (baseTok === 'h-screen' || baseTok === 'min-h-screen') {
      const replacement = baseTok === 'h-screen' ? 'h-dvh' : 'min-h-dvh';
      out.push({
        file,
        line: tokLine,
        rule: 'css-layout-viewport-vh',
        message: `viewport utility "${tok}" in @apply is forbidden (use "${replacement}" for mobile browser chrome safety)`,
      });
    }
    if (baseTok === 'cyber-input' || baseTok === 'cat-pill' || baseTok === 'summary-card') {
      out.push({
        file,
        line: tokLine,
        rule: 'css-legacy-class',
        message: `legacy CSS class "${baseTok}" is forbidden in @apply (use Tailwind utilities and @aerial/ui)`,
      });
    }
    if (inHtmlOrBodySubject && baseTok.startsWith('tracking-')) {
      out.push({
        file,
        line: tokLine,
        rule: 'css-body-typography-override',
        message: `body/html tracking utility "${tok}" in @apply is forbidden (owned globally by @aerial/ui theme.css)`,
      });
    }
    if (tok.toLowerCase() !== '!important' && tok !== '!' && (tok.endsWith('!') || /(^|:)!/.test(tok))) {
      out.push({
        file,
        line: tokLine,
        rule: 'css-important',
        message: `Tailwind important modifier "${tok}" in @apply is forbidden`,
      });
    }
  }
}

export function lintSourceCss(
  file: string,
  content: string,
  options: SourceCssLintOptions = {},
): LintViolation[] {
  const isLibraryCss = options.isLibraryCss === true;
  const strictPrimitives = options.strictPrimitives === true && !isLibraryCss;
  const requireTailwindImport = options.requireTailwindImport !== false;
  const allowedCssSelectors = new Set(
    Array.from(options.allowedCssSelectors ?? [], (s) => s.trim()).filter(Boolean),
  );
  const allowedCssVars = new Set(
    Array.from(options.allowedCssVars ?? [], (s) => s.trim()).filter(Boolean),
  );
  const exportedCssVars = options.exportedCssVars ?? getExportedCssVars();
  const locallyDefinedVars = new Set(extractCssVarDefinitions(scanCommentsAndStrings(content).clean));
  const out: LintViolation[] = [];
  let rootFontSizeCount = 0;
  if (requireTailwindImport && !TAILWIND_IMPORT_RE.test(content)) {
    out.push({
      file,
      line: 1,
      rule: 'css-tailwind-import',
      message: `${file} must include @import "tailwindcss";`,
    });
  }

  walkCssBlocks(
    content,
    (prelude, line, stack, rawPrelude) => {
      const trimmed = prelude.trim();
      const parent = stack[stack.length - 1];
      let isGlanceShimScope = Boolean(parent?.isGlanceShimScope);
      let overrideClassSelector: string | undefined;
      let isSurfaceHackExempt = Boolean(parent?.isSurfaceHackExempt);
      let componentSurfaceHackSelector: string | undefined;
      if (trimmed && !trimmed.startsWith('@')) {
        AE_SELECTOR_RE.lastIndex = 0;
        let match: RegExpExecArray | null;
        while ((match = AE_SELECTOR_RE.exec(prelude)) !== null) {
          out.push({
            file,
            line: line + countNewlines(prelude.slice(0, match.index)),
            rule: 'css-ae-override',
            message: `custom ".ae-*" selector "${match[0]}" is forbidden in app CSS (owned by @aerial/ui)`,
          });
        }
        checkUiSlotSelectors(file, prelude, line, out);
        checkInvalidThemeSelectors(file, rawPrelude, line, out);
        checkLegacyClasses(file, prelude, line, out);

        const cleanParts = splitTopLevel(prelude, (ch) => ch === ',');
        const rawParts = splitTopLevel(rawPrelude, (ch) => ch === ',');
        if (!isGlanceShimScope) {
          const nonEmptyRaw = rawParts.map((p) => p.trim()).filter(Boolean);
          if (nonEmptyRaw.length > 0 && nonEmptyRaw.every((p) => isGlanceShimSelector(p))) {
            isGlanceShimScope = true;
          }
        }

        if (!parent?.isKeyframes && isUnlayeredOrUtilitiesLayer(parent?.layerName)) {
          if (!isGlanceShimScope) {
            for (let i = 0; i < cleanParts.length; i += 1) {
              const cleanPart = cleanParts[i]!;
              const rawPart = rawParts[i]!.trim();
              if (hasClassSelector(cleanPart) && !isGlanceShimSelector(rawPart)) {
                overrideClassSelector = rawPart;
                break;
              }
            }
            if (!overrideClassSelector) {
              overrideClassSelector = parent?.overrideClassSelector;
            }
          }
        }

        if (!parent?.isKeyframes && parent?.layerName === 'components') {
          const nonEmptyRaw = rawParts.map((p) => p.trim()).filter(Boolean);
          if (nonEmptyRaw.length > 0 && nonEmptyRaw.every((p) => isExemptSurfaceHackSelector(p))) {
            isSurfaceHackExempt = true;
          } else if (!isSurfaceHackExempt) {
            const firstNonExempt = nonEmptyRaw.find((p) => !isExemptSurfaceHackSelector(p));
            componentSurfaceHackSelector = parent?.componentSurfaceHackSelector ?? firstNonExempt;
          }
        }

        if (!parent?.isKeyframes && parent?.layerName !== 'theme' && !isGlanceShimScope) {
          let offset = 0;
          for (let i = 0; i < cleanParts.length; i += 1) {
            const cleanPart = cleanParts[i]!;
            const rawPart = rawParts[i]!.trim();
            if (!isGlanceShimSelector(rawPart)) {
              const twUtil = findTailwindUtilityClass(cleanPart);
              if (twUtil) {
                const partLine =
                  line +
                  countNewlines(
                    prelude.slice(0, offset + (cleanPart.length - cleanPart.trimStart().length)),
                  );
                out.push({
                  file,
                  line: partLine,
                  rule: 'css-tailwind-utility-override',
                  message: `redefining Tailwind utility selector ".${twUtil}" in app CSS is forbidden (use Tailwind utilities directly instead of overriding "${rawPart}")`,
                });
              }
            }
            offset += cleanPart.length + 1;
          }
        }

        if (strictPrimitives && !parent?.isKeyframes && parent?.layerName !== 'theme') {
          let offset = 0;
          for (let i = 0; i < cleanParts.length; i += 1) {
            const cleanPart = cleanParts[i]!;
            const rawPart = rawParts[i]!.trim();
            if (hasClassSelector(cleanPart) && !allowedCssSelectors.has(rawPart)) {
              const partLine =
                line +
                countNewlines(
                  prelude.slice(0, offset + (cleanPart.length - cleanPart.trimStart().length)),
                );
              out.push({
                file,
                line: partLine,
                rule: 'css-app-component-class',
                message: `custom component class selector "${rawPart}" is forbidden in strictPrimitives mode (use @aerial/ui primitives and Tailwind utilities, or add an exact match to allowedCssSelectors)`,
              });
            }
            offset += cleanPart.length + 1;
          }
        }
      }
      checkLegacyAliases(file, prelude, line, out);
      checkImportant(file, prelude, line, 'css-important', out);
      return nextContext(
        prelude,
        stack,
        isGlanceShimScope,
        overrideClassSelector,
        undefined,
        isSurfaceHackExempt,
        componentSurfaceHackSelector,
      );
    },
    (stmt, line, stack) => {
      const trimmed = stmt.trim();
      if (!trimmed) return;
      const top = stack[stack.length - 1];
      if (trimmed.startsWith('@')) {
        if (top?.isThemeBranchSelector && /^\s*@apply\b/i.test(stmt)) {
          out.push({
            file,
            line,
            rule: 'css-theme-selector-override',
            message: '@apply inside a manual theme selector ("[data-theme=...]", ".dark", ".light") is forbidden (only color-scheme is allowed; use semantic --ae-* tokens)',
          });
        }
        if (top?.overrideClassSelector && /^\s*@apply\b/i.test(stmt)) {
          const scopeLabel = top.layerName === 'utilities' ? '@layer utilities' : 'unlayered';
          const applyBody = stmt.replace(/^\s*@apply\s+/i, '');
          const tokenRe = /\S+/g;
          let tokMatch: RegExpExecArray | null;
          while ((tokMatch = tokenRe.exec(applyBody)) !== null) {
            const tok = tokMatch[0];
            const baseTok = stripTailwindModifiers(tok);
            if (CSS_APPLY_SURFACE_COLOR_BORDER_RE.test(baseTok)) {
              out.push({
                file,
                line: line + countNewlines(stmt.slice(0, stmt.indexOf(tok))),
                rule: 'css-surface-override',
                message: `${scopeLabel} @apply "${tok}" on "${top.overrideClassSelector}" is forbidden (use @azylman/aerial-ui props and semantic tokens instead of overriding component surfaces/colors/borders in CSS)`,
              });
            }
          }
        }
        checkApply(
          file,
          stmt,
          line,
          Boolean(top?.isHtmlOrBodySubject),
          locallyDefinedVars,
          exportedCssVars,
          allowedCssVars,
          out,
        );
        return;
      }

      CUSTOM_PROP_DECL_RE.lastIndex = 0;
      let match: RegExpExecArray | null;
      while ((match = CUSTOM_PROP_DECL_RE.exec(stmt)) !== null) {
        const lead = match[1]!;
        const token = match[2]!;
        const declVal = stmt.slice(match.index + match[0].length);
        if (
          top?.isGlanceShimScope &&
          GLANCE_COLOR_ALIAS_NAME_RE.test(token) &&
          GLANCE_COLOR_ALIAS_VAL_RE.test(declVal)
        ) {
          continue;
        }
        out.push({
          file,
          line: line + countNewlines(stmt.slice(0, match.index + lead.length)),
          rule: 'css-custom-prop',
          message: `custom CSS property declaration "${token}:" is forbidden in app CSS (tokens live in web/theme/ and web/ui/)`,
        });
      }

      checkLegacyAliases(file, stmt, line, out);
      checkPrivateAeVars(file, stmt, line, out);
      checkRawPaletteVars(file, stmt, line, out);
      checkUndefinedCssVars(
        file,
        stmt,
        line,
        locallyDefinedVars,
        exportedCssVars,
        allowedCssVars,
        out,
      );
      checkLegacyClasses(file, stmt, line, out);
      checkImportant(file, stmt, line, 'css-important', out);

      const colonIdx = stmt.indexOf(':');
      if (colonIdx !== -1) {
        const prop = stmt.slice(0, colonIdx).trim().toLowerCase();
        const val = stmt.slice(colonIdx + 1);
        const valLine = line + countNewlines(stmt.slice(0, colonIdx + 1));
        checkColorLiterals(file, val, valLine, 'css-color-literal', prop, false, false, out);
        checkViewportVhCss(file, val, valLine, out);
        checkDisallowedRadius(file, prop, val, valLine, out);
        checkDisallowedEasing(file, prop, val, valLine, out);
        if (!(isLibraryCss && prop === 'transition-duration' && CSS_DEFAULT_DURATION_VAR_RE.test(val.trim()))) {
          checkDisallowedDuration(file, prop, val, valLine, Boolean(top?.isReducedMotion), out);
        }

        if (prop === 'font-size' && !top?.isGlanceShimScope && !isLibraryCss) {
          const cleanedVal = val.replace(/!\s*important\s*$/i, '');
          if (top?.isRootHtmlOnly) {
            if (rootFontSizeCount === 0) {
              rootFontSizeCount += 1;
            } else {
              out.push({
                file,
                line,
                rule: 'css-disallowed-font-size',
                message: 'at most one font-size declaration is allowed on html or :root per app CSS entrypoint',
              });
            }
          } else if (!(top?.isInlineCodeOnly && RELATIVE_EM_RE.test(cleanedVal))) {
            out.push({
              file,
              line,
              rule: 'css-disallowed-font-size',
              message: 'font-size override is forbidden on body or other app CSS selectors (only a single root html/:root scale or relative em on code/pre/kbd/samp is allowed)',
            });
          }
        }

        if (top?.isFocusVisibleSelector && CSS_OUTLINE_PROP_RE.test(prop)) {
          out.push({
            file,
            line,
            rule: 'css-disallowed-focus-visible',
            message: `:focus-visible "${prop}" override is forbidden in app CSS (owned by @azylman/aerial-ui components and theme.css)`,
          });
        }

        if (top?.overrideClassSelector && CSS_SURFACE_COLOR_BORDER_PROP_RE.test(prop)) {
          const scopeLabel = top.layerName === 'utilities' ? '@layer utilities' : 'unlayered';
          out.push({
            file,
            line,
            rule: 'css-surface-override',
            message: `${scopeLabel} declaration "${prop}" on "${top.overrideClassSelector}" is forbidden (use @azylman/aerial-ui props and semantic tokens instead of overriding component surfaces/colors/borders in CSS)`,
          });
        }

        if (top?.isThemeBranchSelector && prop !== 'color-scheme') {
          out.push({
            file,
            line,
            rule: 'css-theme-selector-override',
            message: `declaration "${prop}" inside a manual theme selector ("[data-theme=...]", ".dark", ".light") is forbidden (only color-scheme is allowed; use semantic --ae-* tokens)`,
          });
        }

        if (top?.isHtmlOrBodySubject && prop === 'letter-spacing') {
          out.push({
            file,
            line,
            rule: 'css-body-typography-override',
            message: 'body/html "letter-spacing" override is forbidden (owned globally by @aerial/ui theme.css)',
          });
        }

        if (top?.componentSurfaceHackSelector) {
          if (prop === 'text-shadow' || prop === 'box-shadow') {
            out.push({
              file,
              line,
              rule: 'css-allowlisted-surface-hack',
              message: `@layer components declaration "${prop}" on "${top.componentSurfaceHackSelector}" is forbidden even if allowlisted (use standard Tailwind utilities such as bg-linear-to-* from-media-scrim to-transparent, text-shadow-sm, ring-*, shadow-*, or @azylman/aerial-ui components)`,
            });
          }
          const gradMatch = RADIAL_GRADIENT_RE.exec(val);
          if (gradMatch) {
            out.push({
              file,
              line: valLine + countNewlines(val.slice(0, gradMatch.index + gradMatch[1]!.length)),
              rule: 'css-allowlisted-surface-hack',
              message: `@layer components "radial-gradient(...)" on "${top.componentSurfaceHackSelector}" is forbidden even if allowlisted (use standard Tailwind utilities such as bg-linear-to-* from-media-scrim to-transparent, text-shadow-sm, ring-*, shadow-*, or @azylman/aerial-ui components)`,
            });
          }
        }

        if (top?.isHtmlOrBody && (prop === 'background-image' || prop === 'background')) {
          const ambMatch = /var\s*\(\s*--ae-ambient-backdrop(?=[^a-z0-9_-]|$)/i.exec(val);
          if (ambMatch) {
            out.push({
              file,
              line: valLine + countNewlines(val.slice(0, ambMatch.index)),
              rule: 'css-body-backdrop',
              message: 'redundant body/html "var(--ae-ambient-backdrop)" override is forbidden (owned by @aerial/ui)',
            });
          }
          const gradMatch = RADIAL_GRADIENT_RE.exec(val);
          if (gradMatch) {
            out.push({
              file,
              line: valLine + countNewlines(val.slice(0, gradMatch.index + gradMatch[1]!.length)),
              rule: 'css-body-backdrop',
              message: 'redundant body/html "radial-gradient(...)" backdrop override is forbidden (owned by @aerial/ui)',
            });
          }
        }
      }
    },
  );

  return out;
}

/**
 * Compiled-output CSS gate: parses built CSS bundles and asserts zero raw color
 * literals outside :root/[data-theme]/@theme/@property token blocks and zero
 * !important outside @media (prefers-reduced-motion: reduce).
 */
export function lintCompiledCss(file: string, content: string): LintViolation[] {
  const out: LintViolation[] = [];
  walkCssBlocks(
    content,
    (prelude, _line, stack, rawPrelude) => nextContext(prelude, stack, false, undefined, rawPrelude),
    (stmt, line, stack) => {
      const trimmed = stmt.trim();
      if (!trimmed || trimmed.startsWith('@')) return;
      const top = stack[stack.length - 1];
      const inReducedMotion = Boolean(top?.isReducedMotion);
      const inTokenBlock = Boolean(top?.isTokenOwnerSelector || top?.isPropertyRule);
      const inHiddenPreflight = Boolean(top?.isHiddenPreflight);

      if (!inReducedMotion && !inHiddenPreflight) {
        checkImportant(file, stmt, line, 'dist-css-important', out);
      }

      const colonIdx = stmt.indexOf(':');
      if (colonIdx === -1) return;
      const prop = stmt.slice(0, colonIdx).trim().toLowerCase();
      // Token blocks and Tailwind v4's internal --tw-* reset defaults are exempt from raw color checks.
      if (inTokenBlock || prop.startsWith('--tw-')) return;
      const val = stmt.slice(colonIdx + 1);
      const valLine = line + countNewlines(stmt.slice(0, colonIdx + 1));
      checkColorLiterals(file, val, valLine, 'dist-css-color-literal', prop, false, true, out);
    },
  );
  return out;
}
