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
const COLOR_FN_RE =
  /(^|[^a-z0-9_-])((?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)\s*\(\s*(?:[0-9]|\.[0-9]))/gi;
const HEX_COLOR_RE = /(^|[^a-zA-Z0-9_-])(#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{4}|[0-9a-fA-F]{3}))(?=[^a-zA-Z0-9_-]|$)/g;
const REDUCED_MOTION_RE = /^@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)$/i;

interface BlockContext {
  readonly isHtmlOrBody: boolean;
  readonly isHtmlOrBodySubject: boolean;
  readonly isTokenOwnerSelector: boolean;
  readonly isThemeBranchSelector: boolean;
  readonly isReducedMotion: boolean;
  readonly isPropertyRule: boolean;
  readonly isKeyframes: boolean;
  readonly isHiddenPreflight: boolean;
}

function countNewlines(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text[i] === '\n') n += 1;
  }
  return n;
}

/**
 * Strips CSS comments and quoted string interiors while preserving exact
 * newline positions so reported line numbers match the original file.
 */
function stripCommentsAndStrings(raw: string): string {
  const out: string[] = [];
  let i = 0;
  while (i < raw.length) {
    const ch = raw[i]!;
    const next = raw[i + 1] ?? '';
    if (ch === '/' && next === '*') {
      i += 2;
      while (i < raw.length) {
        if (raw[i] === '*' && raw[i + 1] === '/') {
          out.push(' ');
          i += 2;
          break;
        }
        if (raw[i] === '\n') out.push('\n');
        i += 1;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      const quote = ch;
      out.push(quote);
      i += 1;
      while (i < raw.length) {
        const sc = raw[i]!;
        if (sc === '\\' && i + 1 < raw.length) {
          if (raw[i + 1] === '\n') out.push('\n');
          i += 2;
          continue;
        }
        if (sc === quote) {
          out.push(quote);
          i += 1;
          break;
        }
        if (sc === '\n') out.push('\n');
        i += 1;
      }
      continue;
    }
    out.push(ch);
    i += 1;
  }
  return out.join('');
}

function splitTopLevel(input: string, isDelimiter: (ch: string) => boolean): string[] {
  const parts: string[] = [];
  let parenDepth = 0;
  let bracketDepth = 0;
  let start = 0;
  for (let i = 0; i < input.length; i += 1) {
    const ch = input[i]!;
    if (ch === '(') parenDepth += 1;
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
  return REDUCED_MOTION_RE.test(prelude.trim().replace(/\s+/g, ' '));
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
  onPrelude: (prelude: string, line: number, stack: readonly BlockContext[]) => BlockContext,
  onDeclaration: (stmt: string, line: number, stack: readonly BlockContext[]) => void,
): void {
  const clean = stripCommentsAndStrings(raw);
  const stack: BlockContext[] = [];
  let curLine = 1;
  let stmt = '';
  let stmtLine = 1;

  const advanceLine = (ch: string) => {
    if (ch === '\n') curLine += 1;
  };

  for (let i = 0; i < clean.length; i += 1) {
    const ch = clean[i]!;
    if (ch === '{') {
      const ctx = onPrelude(stmt, stmtLine, stack);
      stack.push(ctx);
      stmt = '';
      stmtLine = curLine;
    } else if (ch === '}') {
      onDeclaration(stmt, stmtLine, stack);
      stack.pop();
      stmt = '';
      stmtLine = curLine;
    } else if (ch === ';') {
      onDeclaration(stmt, stmtLine, stack);
      stmt = '';
      stmtLine = curLine;
    } else {
      if (stmt.length === 0 && (ch === ' ' || ch === '\t' || ch === '\r' || ch === '\n')) {
        advanceLine(ch);
        stmtLine = curLine;
        continue;
      }
      stmt += ch;
      advanceLine(ch);
    }
  }
  if (stmt.trim() !== '') {
    onDeclaration(stmt, stmtLine, stack);
  }
}

function nextContext(prelude: string, stack: readonly BlockContext[]): BlockContext {
  const trimmed = prelude.trim();
  const parent = stack[stack.length - 1];
  const isAtRule = trimmed.startsWith('@');
  const isReducedMotion =
    Boolean(parent?.isReducedMotion) || isReducedMotionPrelude(trimmed);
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

  return {
    isHtmlOrBody,
    isHtmlOrBodySubject,
    isTokenOwnerSelector: isTokenOwner,
    isThemeBranchSelector,
    isReducedMotion,
    isPropertyRule,
    isKeyframes,
    isHiddenPreflight,
  };
}

function stripTailwindModifiers(tok: string): string {
  const segments = splitTopLevel(tok, (ch) => ch === ':');
  const utility = segments[segments.length - 1] ?? tok;
  return utility.replace(/^!+|!+$/g, '').replace(/^-/, '');
}

function checkApply(
  file: string,
  text: string,
  baseLine: number,
  inHtmlOrBodySubject: boolean,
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
  checkColorLiterals(file, colorBody, bodyLine, 'css-color-literal', '@apply', false, false, out);
  checkImportant(file, body, bodyLine, 'css-important', out);

  const tokenRe = /\S+/g;
  let match: RegExpExecArray | null;
  while ((match = tokenRe.exec(body)) !== null) {
    const tok = match[0];
    const tokLine = bodyLine + countNewlines(body.slice(0, match.index));
    const baseTok = stripTailwindModifiers(tok);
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

export function lintSourceCss(file: string, content: string): LintViolation[] {
  const out: LintViolation[] = [];
  if (!TAILWIND_IMPORT_RE.test(content)) {
    out.push({
      file,
      line: 1,
      rule: 'css-tailwind-import',
      message: `${file} must include @import "tailwindcss";`,
    });
  }

  walkCssBlocks(
    content,
    (prelude, line, stack) => {
      const trimmed = prelude.trim();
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
        checkLegacyClasses(file, prelude, line, out);
      }
      checkLegacyAliases(file, prelude, line, out);
      checkImportant(file, prelude, line, 'css-important', out);
      return nextContext(prelude, stack);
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
        checkApply(file, stmt, line, Boolean(top?.isHtmlOrBodySubject), out);
        return;
      }

      CUSTOM_PROP_DECL_RE.lastIndex = 0;
      let match: RegExpExecArray | null;
      while ((match = CUSTOM_PROP_DECL_RE.exec(stmt)) !== null) {
        const lead = match[1]!;
        const token = match[2]!;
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
      checkLegacyClasses(file, stmt, line, out);
      checkImportant(file, stmt, line, 'css-important', out);

      const colonIdx = stmt.indexOf(':');
      if (colonIdx !== -1) {
        const prop = stmt.slice(0, colonIdx).trim().toLowerCase();
        const val = stmt.slice(colonIdx + 1);
        const valLine = line + countNewlines(stmt.slice(0, colonIdx + 1));
        checkColorLiterals(file, val, valLine, 'css-color-literal', prop, false, false, out);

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
          const gradMatch = /(^|[^a-z0-9_-])radial-gradient\s*\(/i.exec(val);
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
    (prelude, _line, stack) => nextContext(prelude, stack),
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
