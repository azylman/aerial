import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import type { LintViolation } from './css-ast';

/**
 * Minimal structural AST interface shared by both classic TypeScript (5.x/6.x)
 * `createSourceFile` and TypeScript 7.x (`typescript/sync` + `typescript/ast`).
 */
interface AstNode {
  readonly kind: number;
  readonly pos: number;
  readonly end: number;
  readonly text?: string;
  readonly name?: AstNode;
  readonly initializer?: AstNode;
  readonly expression?: AstNode;
  readonly left?: AstNode;
  readonly right?: AstNode;
  readonly operatorToken?: AstNode;
  readonly arguments?: readonly AstNode[];
  readonly properties?: readonly AstNode[];
  readonly body?: AstNode;
  readonly whenTrue?: AstNode;
  readonly whenFalse?: AstNode;
  readonly head?: AstNode;
  readonly templateSpans?: readonly AstNode[];
  readonly literal?: AstNode;
  readonly argumentExpression?: AstNode;
  readonly getStart?: (sourceFile?: AstSourceFile) => number;
  readonly forEachChild?: (visitor: (node: AstNode) => void) => void;
}

interface AstSourceFile extends AstNode {
  readonly fileName: string;
  readonly getLineAndCharacterOfPosition: (pos: number) => { line: number; character: number };
  readonly dispose?: () => void;
  readonly [Symbol.dispose]?: () => void;
}

interface SyntaxKindMap {
  readonly StringLiteral: number;
  readonly NoSubstitutionTemplateLiteral: number;
  readonly TemplateExpression: number;
  readonly TemplateHead: number;
  readonly TemplateMiddle: number;
  readonly TemplateTail: number;
  readonly JsxText: number;
  readonly JsxAttribute: number;
  readonly JsxExpression: number;
  readonly ObjectLiteralExpression: number;
  readonly PropertyAssignment: number;
  readonly ShorthandPropertyAssignment: number;
  readonly SpreadAssignment: number;
  readonly ComputedPropertyName: number;
  readonly BinaryExpression: number;
  readonly EqualsToken: number;
  readonly PropertyAccessExpression: number;
  readonly ElementAccessExpression: number;
  readonly CallExpression: number;
  readonly VariableDeclaration: number;
  readonly FunctionDeclaration: number;
  readonly ArrowFunction: number;
  readonly FunctionExpression: number;
  readonly ReturnStatement: number;
  readonly ConditionalExpression: number;
  readonly ParenthesizedExpression: number;
  readonly AsExpression: number;
  readonly SatisfiesExpression: number;
  readonly NonNullExpression: number;
  readonly TypeAssertionExpression: number;
  readonly Identifier: number;
}

export interface TsParserSession {
  readonly syntaxKind: SyntaxKindMap;
  parse(fileName: string, content: string): { sourceFile: AstSourceFile; release: () => void };
  forEachChild(node: AstNode, visitor: (child: AstNode) => void): void;
  close(): void;
}

const LAYOUT_STYLE_PROPS = new Set([
  'width',
  'height',
  'minWidth',
  'maxWidth',
  'minHeight',
  'maxHeight',
  'top',
  'right',
  'bottom',
  'left',
  'inset',
  'transform',
  'transition',
  'transitionDelay',
  'animationDelay',
  'opacity',
  'display',
  'gridTemplateColumns',
  'gridTemplateRows',
  'gridColumn',
  'gridRow',
  'flex',
  'flexBasis',
  'aspectRatio',
  'zIndex',
  'pointerEvents',
  'overflow',
  'gap',
  'rowGap',
  'columnGap',
  'order',
  'willChange',
  'objectPosition',
  'clipPath',
  'colorScheme',
]);

const SVG_COLOR_ATTRS = new Set(['fill', 'stroke', 'stopColor', 'floodColor', 'lightingColor']);
const ALLOWED_SVG_COLOR_VALUES = new Set(['none', 'currentcolor', 'transparent', 'inherit']);
const TAILWIND_PALETTES =
  '(slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)';
const TAILWIND_UTILITY_RE = new RegExp(
  `(^|[^a-zA-Z0-9_-])((?:bg|text|border|border-[tblrxyse]|ring|ring-offset|outline|fill|stroke|from|via|to|decoration|accent|caret|divide|placeholder|shadow|drop-shadow|inset-ring|inset-shadow)-${TAILWIND_PALETTES}-(?:50|100|200|300|400|500|600|700|800|900|950))(?=[^a-zA-Z0-9_-]|$)`,
  'g',
);
const TAILWIND_VAR_RE = new RegExp(
  `var\\s*\\(\\s*(--color-${TAILWIND_PALETTES}-[a-zA-Z0-9_-]*)(?=[^a-zA-Z0-9_-]|$)`,
  'g',
);
const LEGACY_VAR_RE =
  /var\s*\(\s*(--bg-[a-zA-Z0-9_-]*|--text-[a-zA-Z0-9_-]*|--accent-[a-zA-Z0-9_-]*|--border-glow[a-zA-Z0-9_-]*|--card-elevated|--font-main|--font-heading|--pill-active-[a-zA-Z0-9_-]*|--nav-backdrop|--tab-track-[a-zA-Z0-9_-]*|--mm-[a-zA-Z0-9_-]*|--hud-[a-zA-Z0-9_-]*|--ae-inset-fill|--ae-subtle-ink|--ae-segmented-[a-zA-Z0-9_-]*)(?=[^a-zA-Z0-9_-]|$)/g;
const FONT_ARBITRARY_RE = /font-\[["']/g;
const ARBITRARY_RADIUS_RE =
  /(^|[^a-zA-Z0-9_-])(rounded(?:-(?:t|r|b|l|tl|tr|br|bl|s|e|ss|se|es|ee))?-\[([^\]]+)\])/g;
const HEX_COLOR_RE =
  /(^|[^a-zA-Z0-9_.-])(#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{4}|[0-9a-fA-F]{3}))(?=[^a-zA-Z0-9_-]|$)/g;
const COLOR_FN_RE =
  /(^|[^a-z0-9_-])((?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)\s*\(\s*(?:[0-9]|\.[0-9]))/gi;
const PROSE_REF_RE =
  /(^|[^a-z0-9_-])(pr|order|issue|ticket|task|run|build|step|chunk|item|case|ref|no\.?)\s+$/i;
const DEFAULT_CANONICAL_HEX_FILES = new Set(['web/ui/src/lib/useAerialTheme.ts']);
const CANONICAL_THEME_HEXES = new Set(['#171324', '#ebe5da']);

function kebabToCamel(prop: string): string {
  return prop.replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
}

export function isAllowedStyleProp(rawProp: string): boolean {
  const prop = rawProp.trim();
  if (!prop) return true;
  if (prop.startsWith('--')) return true;
  const camel = kebabToCamel(prop);
  if (LAYOUT_STYLE_PROPS.has(camel)) return true;
  if (camel === 'padding' || camel.startsWith('padding')) return true;
  if (camel === 'margin' || camel.startsWith('margin')) return true;
  return false;
}

function countNewlines(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text[i] === '\n') n += 1;
  }
  return n;
}

function normalizeTailwindBrackets(text: string): string {
  const out: string[] = [];
  let depth = 0;
  let inTwBracket = false;
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i]!;
    if (ch === '[') {
      const prev = i > 0 ? text[i - 1] : '';
      if (depth === 0 && (prev === '-' || prev === ':')) {
        inTwBracket = true;
      }
      depth += 1;
      out.push(ch);
    } else if (ch === ']') {
      if (depth > 0) depth -= 1;
      if (depth === 0) inTwBracket = false;
      out.push(ch);
    } else if (inTwBracket && ch === '_') {
      out.push(' ');
    } else {
      out.push(ch);
    }
  }
  return out.join('');
}

function nodeLine(sf: AstSourceFile, node: AstNode): number {
  const pos = typeof node.getStart === 'function' ? node.getStart(sf) : node.pos;
  return sf.getLineAndCharacterOfPosition(Math.max(0, pos)).line + 1;
}

function getPropertyNameText(node: AstNode | undefined, k: SyntaxKindMap): string | undefined {
  if (!node) return undefined;
  if (node.kind === k.Identifier || node.kind === k.StringLiteral || node.kind === k.NoSubstitutionTemplateLiteral) {
    return node.text;
  }
  if (node.kind === k.ComputedPropertyName) {
    return getPropertyNameText(node.expression, k);
  }
  return undefined;
}

function unwrapExpr(node: AstNode | undefined, k: SyntaxKindMap): AstNode | undefined {
  let cur = node;
  while (
    cur &&
    (cur.kind === k.ParenthesizedExpression ||
      cur.kind === k.AsExpression ||
      cur.kind === k.SatisfiesExpression ||
      cur.kind === k.NonNullExpression ||
      cur.kind === k.TypeAssertionExpression)
  ) {
    cur = cur.expression;
  }
  return cur;
}

function checkTextValue(
  file: string,
  rawText: string,
  baseLine: number,
  isCanonicalThemeFile: boolean,
  isFragmentAttr: boolean,
  out: LintViolation[],
): void {
  const norm = normalizeTailwindBrackets(rawText);

  if (!isFragmentAttr) {
    HEX_COLOR_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = HEX_COLOR_RE.exec(norm)) !== null) {
      const lead = match[1]!;
      const token = match[2]!;
      const startIdx = match.index + lead.length;
      const before = norm.slice(Math.max(0, startIdx - 24), startIdx);
      const digits = token.slice(1);
      if (/url\s*\(\s*$/i.test(before)) continue;
      if ((digits.length === 3 || digits.length === 4) && /^[0-9]+$/.test(digits) && PROSE_REF_RE.test(before)) {
        continue;
      }
      if (isCanonicalThemeFile && CANONICAL_THEME_HEXES.has(token.toLowerCase())) {
        continue;
      }
      out.push({
        file,
        line: baseLine + countNewlines(norm.slice(0, startIdx)),
        rule: 'tsx-hex-color',
        message: `hardcoded hex color "${token}" is forbidden in TSX/TS (use Tailwind theme tokens or .svg assets)`,
      });
    }
  }

  COLOR_FN_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = COLOR_FN_RE.exec(norm)) !== null) {
    const lead = match[1]!;
    const startIdx = match.index + lead.length;
    const closeIdx = norm.indexOf(')', startIdx);
    const fnCall = (closeIdx === -1 ? `${norm.slice(startIdx, startIdx + 24)}...` : norm.slice(startIdx, closeIdx + 1)).replace(/\s+/g, ' ');
    out.push({
      file,
      line: baseLine + countNewlines(norm.slice(0, startIdx)),
      rule: 'tsx-color-fn',
      message: `hardcoded color function "${fnCall}" is forbidden in TSX/TS (use Tailwind theme tokens or var(--ae-*-rgb))`,
    });
  }

  FONT_ARBITRARY_RE.lastIndex = 0;
  while ((match = FONT_ARBITRARY_RE.exec(rawText)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(rawText.slice(0, match.index)),
      rule: 'tsx-font-arbitrary',
      message: `hardcoded Tailwind arbitrary font override "${match[0]}...]" is forbidden (use font-sans or font-mono)`,
    });
  }

  ARBITRARY_RADIUS_RE.lastIndex = 0;
  while ((match = ARBITRARY_RADIUS_RE.exec(rawText)) !== null) {
    const lead = match[1]!;
    const tok = match[2]!;
    const inner = match[3]!;
    if (inner !== 'inherit') {
      out.push({
        file,
        line: baseLine + countNewlines(rawText.slice(0, match.index + lead.length)),
        rule: 'tsx-arbitrary-radius',
        message: `arbitrary border-radius utility "${tok}" is forbidden in TSX/TS (use Tailwind rounded-* scale tokens or rounded-[inherit])`,
      });
    }
  }

  TAILWIND_UTILITY_RE.lastIndex = 0;
  while ((match = TAILWIND_UTILITY_RE.exec(rawText)) !== null) {
    const lead = match[1]!;
    const tok = match[2]!;
    out.push({
      file,
      line: baseLine + countNewlines(rawText.slice(0, match.index + lead.length)),
      rule: 'tsx-tailwind-palette',
      message: `raw Tailwind palette color utility "${tok}" is forbidden in TSX/TS (use semantic @aerial/ui theme tokens)`,
    });
  }

  TAILWIND_VAR_RE.lastIndex = 0;
  while ((match = TAILWIND_VAR_RE.exec(rawText)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(rawText.slice(0, match.index)),
      rule: 'tsx-tailwind-palette-var',
      message: `raw Tailwind palette CSS variable "var(${match[1]})" is forbidden in TSX/TS (use semantic --ae-* tokens)`,
    });
  }

  LEGACY_VAR_RE.lastIndex = 0;
  while ((match = LEGACY_VAR_RE.exec(rawText)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(rawText.slice(0, match.index)),
      rule: 'tsx-legacy-var',
      message: `legacy CSS variable reference "var(${match[1]})" is forbidden in TSX/TS (use canonical --ae-* tokens)`,
    });
  }
}

function isStyleMemberAccess(node: AstNode, k: SyntaxKindMap): boolean {
  if (node.kind === k.PropertyAccessExpression && node.name?.kind === k.Identifier) {
    return node.name.text === 'style';
  }
  return false;
}

function checkSvgNamedColor(
  file: string,
  attrName: string,
  value: string,
  line: number,
  out: LintViolation[],
): void {
  const trimmed = value.trim();
  const lower = trimmed.toLowerCase();
  if (!trimmed || ALLOWED_SVG_COLOR_VALUES.has(lower)) return;
  if (lower.startsWith('var(') || lower.startsWith('url(#')) return;
  // Raw hex / color functions are reported by checkTextValue too; only emit named color rule for CSS color keywords.
  if (/^[a-z]+$/i.test(trimmed)) {
    out.push({
      file,
      line,
      rule: 'tsx-svg-named-color',
      message: `named SVG color "${attrName}="${trimmed}"" is forbidden (use "none", "currentColor", or a semantic var(--ae-*) token)`,
    });
  }
}

function collectReturnExprs(
  node: AstNode | undefined,
  k: SyntaxKindMap,
  forEachChild: (n: AstNode, fn: (c: AstNode) => void) => void,
  acc: AstNode[],
): void {
  if (!node) return;
  if (node.kind === k.ReturnStatement) {
    if (node.expression) acc.push(node.expression);
    return;
  }
  if (node.kind === k.FunctionDeclaration || node.kind === k.FunctionExpression || node.kind === k.ArrowFunction) {
    return;
  }
  forEachChild(node, (child) => collectReturnExprs(child, k, forEachChild, acc));
}

export interface TsxLintOptions {
  readonly canonicalThemeHexFiles?: ReadonlySet<string>;
}

export function lintTsxSource(
  session: TsParserSession,
  file: string,
  content: string,
  options: TsxLintOptions = {},
): LintViolation[] {
  const canonicalFiles = options.canonicalThemeHexFiles ?? DEFAULT_CANONICAL_HEX_FILES;
  const isCanonicalThemeFile = canonicalFiles.has(file);
  const k = session.syntaxKind;
  const out: LintViolation[] = [];
  const { sourceFile, release } = session.parse(file, content);

  try {
    const localBindings = new Map<string, AstNode[]>();
    const checkedStyleNodes = new WeakSet<AstNode>();
    const fragmentNodes = new WeakSet<AstNode>();

    const recordBinding = (name: string, expr: AstNode) => {
      const existing = localBindings.get(name);
      if (existing) {
        existing.push(expr);
      } else {
        localBindings.set(name, [expr]);
      }
    };

    const indexWalk = (node: AstNode) => {
      if (node.kind === k.VariableDeclaration && node.name?.kind === k.Identifier && node.name.text && node.initializer) {
        const init = unwrapExpr(node.initializer, k);
        if (init) {
          if (init.kind === k.ArrowFunction || init.kind === k.FunctionExpression) {
            if (init.body) {
              if (init.body.kind === k.ObjectLiteralExpression || init.body.kind === k.ParenthesizedExpression) {
                recordBinding(node.name.text, init.body);
              } else {
                const returns: AstNode[] = [];
                collectReturnExprs(init.body, k, session.forEachChild, returns);
                for (const ret of returns) recordBinding(node.name.text, ret);
              }
            }
          } else {
            recordBinding(node.name.text, init);
          }
        }
      } else if (node.kind === k.FunctionDeclaration && node.name?.kind === k.Identifier && node.name.text && node.body) {
        const returns: AstNode[] = [];
        collectReturnExprs(node.body, k, session.forEachChild, returns);
        for (const ret of returns) recordBinding(node.name.text, ret);
      } else if (node.kind === k.JsxAttribute && node.name?.kind === k.Identifier) {
        const attrName = node.name.text!;
        if (attrName === 'href' || attrName === 'id' || attrName === 'htmlFor') {
          if (node.initializer) {
            const mark = (n: AstNode) => {
              fragmentNodes.add(n);
              session.forEachChild(n, mark);
            };
            mark(node.initializer);
          }
        }
      }
      session.forEachChild(node, indexWalk);
    };
    indexWalk(sourceFile);

    const resolveMemberBinding = (objNode: AstNode, propKey: string, visited: Set<AstNode | string>) => {
      const targets = collectStyleTargets(objNode, new Set());
      for (const target of targets) {
        const unwrapped = unwrapExpr(target, k);
        if (unwrapped?.kind === k.ObjectLiteralExpression && unwrapped.properties) {
          for (const prop of unwrapped.properties) {
            if (prop.kind === k.PropertyAssignment && getPropertyNameText(prop.name, k) === propKey) {
              checkStyleExpr(prop.initializer, visited);
            } else if (prop.kind === k.ShorthandPropertyAssignment && getPropertyNameText(prop.name, k) === propKey) {
              checkStyleExpr(prop.name, visited);
            }
          }
        }
      }
    };

    const collectStyleTargets = (rawNode: AstNode | undefined, seen: Set<AstNode | string>): AstNode[] => {
      const node = unwrapExpr(rawNode, k);
      if (!node || seen.has(node)) return [];
      seen.add(node);
      if (node.kind === k.ObjectLiteralExpression) return [node];
      if (node.kind === k.Identifier && node.text && !seen.has(node.text)) {
        seen.add(node.text);
        return (localBindings.get(node.text) ?? []).flatMap((t) => collectStyleTargets(t, seen));
      }
      return [];
    };

    const extractUseMemoBody = (callNode: AstNode): AstNode[] => {
      const callee = unwrapExpr(callNode.expression, k);
      const isUseMemo =
        (callee?.kind === k.Identifier && callee.text === 'useMemo') ||
        (callee?.kind === k.PropertyAccessExpression &&
          callee.name?.kind === k.Identifier &&
          callee.name.text === 'useMemo');
      if (!isUseMemo) return [];
      const cb = unwrapExpr(callNode.arguments?.[0], k);
      if (!cb || (cb.kind !== k.ArrowFunction && cb.kind !== k.FunctionExpression) || !cb.body) {
        return [];
      }
      if (cb.body.kind === k.ObjectLiteralExpression || cb.body.kind === k.ParenthesizedExpression) {
        return [cb.body];
      }
      const returns: AstNode[] = [];
      collectReturnExprs(cb.body, k, session.forEachChild, returns);
      return returns;
    };

    const checkStyleExpr = (rawNode: AstNode | undefined, visited: Set<AstNode | string>) => {
      const node = unwrapExpr(rawNode, k);
      if (!node || visited.has(node)) return;
      visited.add(node);

      if (node.kind === k.ObjectLiteralExpression && node.properties) {
        if (checkedStyleNodes.has(node)) return;
        checkedStyleNodes.add(node);
        for (const prop of node.properties) {
          if (prop.kind === k.PropertyAssignment || prop.kind === k.ShorthandPropertyAssignment) {
            const propName = getPropertyNameText(prop.name, k);
            if (propName && !isAllowedStyleProp(propName)) {
              out.push({
                file,
                line: nodeLine(sourceFile, prop.name!),
                rule: 'tsx-inline-style-prop',
                message: `CSS property "${propName}" is not in the layout/geometry style allowlist (use Tailwind utilities and @aerial/ui tokens)`,
              });
            }
          } else if (prop.kind === k.SpreadAssignment) {
            checkStyleExpr(prop.expression, visited);
          }
        }
        return;
      }

      if (node.kind === k.ConditionalExpression) {
        checkStyleExpr(node.whenTrue, visited);
        checkStyleExpr(node.whenFalse, visited);
        return;
      }

      if (node.kind === k.BinaryExpression) {
        checkStyleExpr(node.left, visited);
        checkStyleExpr(node.right, visited);
        return;
      }

      if (node.kind === k.PropertyAccessExpression && node.expression && node.name?.kind === k.Identifier && node.name.text) {
        resolveMemberBinding(node.expression, node.name.text, visited);
        return;
      }

      if (node.kind === k.ElementAccessExpression && node.expression) {
        const keyNode = unwrapExpr(node.argumentExpression, k);
        if (keyNode && (keyNode.kind === k.StringLiteral || keyNode.kind === k.NoSubstitutionTemplateLiteral) && keyNode.text) {
          resolveMemberBinding(node.expression, keyNode.text, visited);
        }
        return;
      }

      if (node.kind === k.CallExpression) {
        const memoReturns = extractUseMemoBody(node);
        if (memoReturns.length > 0) {
          for (const ret of memoReturns) checkStyleExpr(ret, visited);
          return;
        }
      }

      const targetIdent =
        node.kind === k.Identifier
          ? node
          : node.kind === k.CallExpression
            ? unwrapExpr(node.expression, k)
            : undefined;
      if (targetIdent?.kind === k.Identifier && targetIdent.text && !visited.has(targetIdent.text)) {
        visited.add(targetIdent.text);
        for (const target of localBindings.get(targetIdent.text) ?? []) {
          checkStyleExpr(target, visited);
        }
      }
    };

    const walk = (node: AstNode) => {
      if (
        node.kind === k.StringLiteral ||
        node.kind === k.NoSubstitutionTemplateLiteral ||
        node.kind === k.TemplateHead ||
        node.kind === k.TemplateMiddle ||
        node.kind === k.TemplateTail ||
        node.kind === k.JsxText
      ) {
        if (node.text) {
          checkTextValue(
            file,
            node.text,
            nodeLine(sourceFile, node),
            isCanonicalThemeFile,
            fragmentNodes.has(node),
            out,
          );
        }
      }

      if (node.kind === k.JsxAttribute && node.name?.kind === k.Identifier) {
        const attrName = node.name.text!;
        if (attrName === 'style' && node.initializer?.kind === k.JsxExpression) {
          checkStyleExpr(node.initializer.expression, new Set());
        } else if (SVG_COLOR_ATTRS.has(attrName) && node.initializer) {
          const valNode =
            node.initializer.kind === k.JsxExpression
              ? unwrapExpr(node.initializer.expression, k)
              : node.initializer;
          if (
            valNode &&
            (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) &&
            valNode.text
          ) {
            checkSvgNamedColor(file, attrName, valNode.text, nodeLine(sourceFile, valNode), out);
          }
        }
      }

      // Check `el.style.<prop> = ...` and `el.style['<prop>'] = ...`
      if (
        node.kind === k.BinaryExpression &&
        node.operatorToken?.kind === k.EqualsToken &&
        node.left
      ) {
        const lhs = node.left;
        if (
          lhs.kind === k.PropertyAccessExpression &&
          isStyleMemberAccess(lhs.expression!, k) &&
          lhs.name?.kind === k.Identifier &&
          lhs.name.text
        ) {
          if (!isAllowedStyleProp(lhs.name.text)) {
            out.push({
              file,
              line: nodeLine(sourceFile, lhs.name),
              rule: 'tsx-dom-style-mutation',
              message: `imperative DOM style mutation "style.${lhs.name.text} = ..." is not in the layout/geometry allowlist`,
            });
          }
        } else if (
          lhs.kind === k.ElementAccessExpression &&
          isStyleMemberAccess(lhs.expression!, k)
        ) {
          const arg = unwrapExpr(lhs.argumentExpression, k);
          if (
            arg &&
            (arg.kind === k.StringLiteral || arg.kind === k.NoSubstitutionTemplateLiteral) &&
            arg.text &&
            !isAllowedStyleProp(arg.text)
          ) {
            out.push({
              file,
              line: nodeLine(sourceFile, arg),
              rule: 'tsx-dom-style-mutation',
              message: `imperative DOM style mutation "style['${arg.text}'] = ..." is not in the layout/geometry allowlist`,
            });
          }
        }
      }

      // Check `el.style.setProperty(prop, value)`
      if (
        node.kind === k.CallExpression &&
        node.expression?.kind === k.PropertyAccessExpression &&
        node.expression.name?.kind === k.Identifier &&
        node.expression.name.text === 'setProperty' &&
        node.expression.expression &&
        isStyleMemberAccess(node.expression.expression, k)
      ) {
        const firstArg = unwrapExpr(node.arguments?.[0], k);
        if (
          firstArg &&
          (firstArg.kind === k.StringLiteral || firstArg.kind === k.NoSubstitutionTemplateLiteral) &&
          firstArg.text &&
          !isAllowedStyleProp(firstArg.text)
        ) {
          out.push({
            file,
            line: nodeLine(sourceFile, firstArg),
            rule: 'tsx-dom-style-set-property',
            message: `imperative DOM "style.setProperty('${firstArg.text}', ...)" is not in the layout/geometry allowlist`,
          });
        }
      }

      session.forEachChild(node, walk);
    };
    walk(sourceFile);
  } finally {
    release();
  }

  return out;
}

interface DynamicModuleLoader {
  load(specifier: string): Promise<Record<string, unknown>>;
}

function createModuleLoader(root: string): DynamicModuleLoader {
  const req = createRequire(resolve(root, 'package.json'));
  const selfReq = createRequire(import.meta.url);
  return {
    async load(specifier: string): Promise<Record<string, unknown>> {
      for (const candidate of [req, selfReq]) {
        try {
          const resolved = candidate.resolve(specifier);
          return (await import(resolved)) as Record<string, unknown>;
        } catch {
          // Try next resolution root.
        }
      }
      return (await import(specifier)) as Record<string, unknown>;
    },
  };
}

export function createClassicTsSession(tsCandidate: Record<string, unknown>): TsParserSession {
  const createSourceFile = tsCandidate.createSourceFile as (
    fileName: string,
    text: string,
    scriptTarget: number,
    setParentNodes: boolean,
    scriptKind: number,
  ) => AstSourceFile;
  const forEachChild = tsCandidate.forEachChild as (
    node: AstNode,
    visitor: (child: AstNode) => void,
  ) => void;
  const scriptTarget = (tsCandidate.ScriptTarget as { Latest: number }).Latest;
  const scriptKindMap = tsCandidate.ScriptKind as { TS: number; TSX: number };
  const syntaxKind = tsCandidate.SyntaxKind as SyntaxKindMap;

  return {
    syntaxKind,
    parse(fileName: string, content: string) {
      const kind = fileName.endsWith('.tsx') ? scriptKindMap.TSX : scriptKindMap.TS;
      const sf = createSourceFile(fileName, content, scriptTarget, true, kind);
      return { sourceFile: sf, release: () => {} };
    },
    forEachChild(node, visitor) {
      forEachChild(node, visitor);
    },
    close() {},
  };
}

/**
 * Loads TypeScript dynamically from `root` (or the CLI's own installation),
 * supporting both classic TypeScript (5.x/6.x `createSourceFile`) and native
 * TypeScript 7.x (`typescript/sync` + `typescript/ast`).
 */
export async function createTsParserSession(root: string): Promise<TsParserSession> {
  const loader = createModuleLoader(root);
  let tsMod: Record<string, unknown>;
  try {
    tsMod = await loader.load('typescript');
  } catch (err: unknown) {
    const detail = err instanceof Error ? err.message : String(err);
    throw new Error(
      `aerial-ui-lint requires "typescript" to lint TS/TSX files (install typescript >=5.0.0 as a devDependency): ${detail}`,
    );
  }
  const tsCandidate = (tsMod.default ?? tsMod) as Record<string, unknown>;

  if (typeof tsCandidate.createSourceFile === 'function') {
    return createClassicTsSession(tsCandidate);
  }

  // TypeScript 7.x native API (`typescript/sync` + `typescript/ast`).
  const [syncMod, astMod] = await Promise.all([
    loader.load('typescript/sync'),
    loader.load('typescript/ast'),
  ]);
  const ApiCtor = syncMod.API as new () => {
    createSourceFile: (
      fileName: string,
      text: string,
      options?: { scriptKind?: number; languageVersion?: number },
    ) => { sourceFile: AstSourceFile; dispose?: () => void; [Symbol.dispose]?: () => void };
    close: () => void;
  };
  const syntaxKind = astMod.SyntaxKind as SyntaxKindMap;
  const scriptKindMap = astMod.ScriptKind as { TS: number; TSX: number };
  const api = new ApiCtor();

  return {
    syntaxKind,
    parse(fileName: string, content: string) {
      const kind = fileName.endsWith('.tsx') ? scriptKindMap.TSX : scriptKindMap.TS;
      const retained = api.createSourceFile(fileName, content, { scriptKind: kind });
      return {
        sourceFile: retained.sourceFile,
        release: () => {
          retained.dispose?.();
        },
      };
    },
    forEachChild(node, visitor) {
      node.forEachChild?.(visitor);
    },
    close() {
      api.close();
    },
  };
}
