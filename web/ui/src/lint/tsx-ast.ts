import { createRequire } from 'node:module';
import { posix, resolve } from 'node:path';
import type { LintViolation } from './css-ast';
import { getBuiltInIconNames } from './embedded-metadata';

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
  readonly importClause?: AstNode;
  readonly moduleSpecifier?: AstNode;
  readonly isTypeOnly?: boolean;
  readonly namedBindings?: AstNode;
  readonly elements?: readonly AstNode[];
  readonly propertyName?: AstNode;
  readonly tagName?: AstNode;
  readonly attributes?: AstNode;
  readonly openingElement?: AstNode;
  readonly children?: readonly AstNode[];
  readonly parameters?: readonly AstNode[];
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
  readonly JsxSpreadAttribute: number;
  readonly JsxExpression: number;
  readonly JsxElement: number;
  readonly JsxFragment: number;
  readonly JsxOpeningElement: number;
  readonly JsxSelfClosingElement: number;
  readonly ImportDeclaration: number;
  readonly ImportClause: number;
  readonly NamedImports: number;
  readonly ImportSpecifier: number;
  readonly NamespaceImport: number;
  readonly ObjectLiteralExpression: number;
  readonly ArrayLiteralExpression: number;
  readonly PropertyAssignment: number;
  readonly ShorthandPropertyAssignment: number;
  readonly SpreadAssignment: number;
  readonly ComputedPropertyName: number;
  readonly BinaryExpression: number;
  readonly EqualsToken: number;
  readonly AmpersandAmpersandToken: number;
  readonly BarBarToken: number;
  readonly QuestionQuestionToken: number;
  readonly PlusToken: number;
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
  readonly NumericLiteral: number;
  readonly NullKeyword: number;
  readonly TrueKeyword: number;
  readonly FalseKeyword: number;
  readonly Identifier: number;
  readonly Block: number;
  readonly ObjectBindingPattern: number;
  readonly ArrayBindingPattern: number;
  readonly BindingElement: number;
  readonly CatchClause: number;
  readonly ForStatement: number;
  readonly ForInStatement: number;
  readonly ForOfStatement: number;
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
const ANY_CSS_VAR_RE = /var\s*\(\s*(--[a-zA-Z0-9_-]+)(?=[^a-zA-Z0-9_-]|$)/g;
const TW_CSS_VAR_SHORTHAND_RE =
  /(?:^|[^a-zA-Z0-9_-])[a-zA-Z][a-zA-Z0-9-]*-\((?:[a-zA-Z0-9_-]+:)?(--[a-zA-Z0-9_-]+)\)/g;
const TAILWIND_FONT_SIZE_RE = /^(?:xs|sm|base|lg|xl|[2-9]xl)$/;
const COLOR_UTILITY_PREFIX =
  '(?:bg|text|border(?:-(?:t|r|b|l|x|y|s|e|bs|be))?|ring(?:-offset)?|inset-ring|outline|divide|fill|stroke|from|via|to|decoration|accent|caret|shadow|drop-shadow|inset-shadow|placeholder)';
const COLOR_OPACITY_PREFIX_RE = new RegExp(
  `^${COLOR_UTILITY_PREFIX}-([a-zA-Z][a-zA-Z0-9_-]*|\\[[^\\]]+\\]|\\([^)]+\\))\\/(\\d+(?:\\.\\d+)?|\\[[^\\]]+\\])$`,
);
const RAW_BW_COLOR_RE = new RegExp(`^${COLOR_UTILITY_PREFIX}-(?:white|black)$`);
const ARBITRARY_COLOR_INNER_RE =
  /^\[(?:#|(?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)\s*\(|var\s*\(|color:)/i;
const PAREN_COLOR_INNER_RE = /^\((?:color:)?--[a-zA-Z0-9_-]+\)$/i;
const FONT_ARBITRARY_RE = /font-\[["']/g;
const ARBITRARY_RADIUS_RE =
  /(^|[^a-zA-Z0-9_-])(rounded(?:-(?:t|r|b|l|tl|tr|br|bl|s|e|ss|se|es|ee))?-\[([^\]]+)\])/g;
const ARBITRARY_TYPOGRAPHY_RE =
  /^(?:text|leading|tracking)-\[[^\]]+\](?:\/(?:[a-zA-Z0-9._-]+|\[[^\]]+\]|\([^)]+\)))?$/;
const ARBITRARY_BORDER_WIDTH_RE = /^border(?:-(?:t|r|b|l|x|y|s|e|bs|be))?-\[[^\]]+\]$/;
const ARBITRARY_SHADOW_RE =
  /^(?:inset-|drop-)?shadow-\[[^\]]+\](?:\/(?:[a-zA-Z0-9._-]+|\[[^\]]+\]|\([^)]+\)))?$/;
const ARBITRARY_BACKDROP_RE =
  /^backdrop-(?:blur|brightness|contrast|grayscale|hue-rotate|invert|opacity|saturate|sepia)-\[[^\]]+\]$/;
const ARBITRARY_OPACITY_RE = /^opacity-\[[^\]]+\]$/;
const ARBITRARY_STROKE_RE = /^stroke-\[[^\]]+\]$/;
const ARBITRARY_OUTLINE_RE = /^-?outline(?:-offset)?-\[[^\]]+\]$/;
const ARBITRARY_FILTER_RE =
  /^-?(?:blur|brightness|contrast|grayscale|hue-rotate|invert|saturate|sepia)-\[[^\]]+\]$/;
const ARBITRARY_SPACING_RE =
  /^-?(?:gap(?:-[xy])?|p[xytrblse]?|m[xytrblse]?)-\[[^\]]+\]$/;
const ARBITRARY_INSET_RE =
  /^-?(?:top|bottom|left|right|inset(?:-[xy])?|start|end)-\[([^\]]+)\]$/;
const FIXED_INSET_LENGTH_RE = /^[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:px|rem|em)$/i;
const ARBITRARY_Z_INDEX_RE = /^-?z-\[[^\]]+\]$/;
const AE_Z_VAR_RE = /^z-\[var\(--ae-z-[a-z0-9-]+\)\]$/;
const AE_Z_CSS_VAR_RE = /^--ae-z-[a-z0-9-]+$/;
const DISALLOWED_Z_INDEX_RE = /^-?z-(?:[2-9]|1[0-9]|20|30|40|50)$/;
const HEADING_ELEMENTS = new Set(['h1', 'h2', 'h3', 'h4', 'h5', 'h6']);
const PROSE_RENDERER_FILE_RE = /(?:^|\/)(?:markdown|prose|docs-?content|[^/]*rich-?text)(?:[._/-]|$)/i;
const TEST_FIXTURE_FILE_RE = /(?:^|\/)test\//;
const RAW_TEXT_TYPOGRAPHY_RE =
  /^(?:text-(?:xs|sm|base|lg|xl|[2-9]xl)(?:\/[a-zA-Z0-9._-]+)?|font-(?:thin|extralight|light|normal|medium|semibold|bold|extrabold|black)|uppercase|lowercase|capitalize|italic|(?:leading|tracking)-.+)$/;
const RAW_ICON_SVG_EXEMPT_UI_FILES = new Set([
  'web/ui/src/components/Icon/Icon.tsx',
  'web/ui/src/components/BrandMark/BrandMark.tsx',
  // Geometric primitives that cannot be represented as a 24x24 single-path <Icon>:
  'web/ui/src/components/Spinner/Spinner.tsx',
  'web/ui/src/components/Popover/Popover.tsx',
  'web/ui/src/components/NumberField/NumberField.tsx',
]);
const AERIAL_UI_EXPORTED_COMPONENTS = new Set([
  'Accordion',
  'AlertDialog',
  'AppHeader',
  'Badge',
  'Banner',
  'BrandMark',
  'Button',
  'Card',
  'Checkbox',
  'CheckboxGroup',
  'CodeBlock',
  'Combobox',
  'CopyButton',
  'Dialog',
  'Drawer',
  'Field',
  'Heading',
  'Icon',
  'IconBadge',
  'InlineCode',
  'Kbd',
  'Link',
  'MaskIcon',
  'Menu',
  'Meter',
  'NumberField',
  'PasswordField',
  'Popover',
  'Progress',
  'Radio',
  'RadioGroup',
  'SearchInput',
  'Select',
  'Separator',
  'Sidebar',
  'Skeleton',
  'Slider',
  'Spinner',
  'StatusDot',
  'Switch',
  'Table',
  'Tabs',
  'Text',
  'ThemeToggle',
  'Toast',
  'Toggle',
  'ToggleGroup',
  'Toolbar',
  'Tooltip',
]);
const SQUARE_SIZE_RE = /^size-(?:\d+(?:\.\d+)?|\[[^\]]+\])$/;
const ARBITRARY_MOTION_RE = /^(?:duration|animate|ease)-\[[^\]]+\]$/;
const MOTION_UTILITY_RE = /^(?:transition(?:-[a-z0-9-]+)?|animate-[a-z0-9-]+)$/;
const UNICODE_UI_ICON_RE = /[←→↗↓✓✕⚠▾▲▼➔⏮⏸▶⏭🔉🔊]/u;
const UNICODE_ICON_CONTAINER_COMPONENTS = new Set(['Button', 'Link', 'Banner']);
const TRACKING_UTILITY_RE = /^tracking-.+/;
const CODE_CONTAINER_COMPONENTS = new Set(['CodeBlock', 'InlineCode']);
const CODE_CONTAINER_HTML_TAGS = new Set(['code', 'pre']);
const UI_COPY_ATTRS = new Set([
  'placeholder',
  'label',
  'title',
  'description',
  'aria-label',
  'emptyText',
  'loadingText',
]);
const ELLIPSIS_TEST_FILE_RE =
  /(?:^|\/)(?:test|__tests__|e2e)\/|\.test\.[tj]sx?$|\.stories\.[tj]sx?$/;
const ICON_ONLY_LABEL_COMPONENTS = new Set(['Button', 'Toggle', 'Link']);
const INPUT_LABEL_COMPONENTS = new Set(['Input', 'SearchInput', 'Textarea']);
const INTERACTIVE_ROLES = new Set([
  'button',
  'link',
  'menuitem',
  'menuitemcheckbox',
  'menuitemradio',
  'option',
  'tab',
  'checkbox',
  'radio',
  'switch',
  'treeitem',
  'gridcell',
  'row',
  'combobox',
  'listbox',
  'textbox',
  'slider',
]);
const VIEWPORT_VH_RE = /(?:^|[^0-9a-zA-Z_.])(100vh)(?=[^a-zA-Z0-9_-]|$)/gi;
const DISALLOWED_RADIUS_RE =
  /^rounded(?:-(?:t|r|b|l|tl|tr|br|bl|s|e|ss|se|es|ee))?-(?:xs|sm|xl|[2-9]xl)$/;
const DISALLOWED_SHADOW_RE = /^shadow-(?:2xs|xs|xl|2xl)$/;
const DISALLOWED_BLUR_RE = /^(?:backdrop-blur-(?:xs|lg|xl|2xl|3xl)|blur-(?:xs|lg|xl|3xl))$/;
const DISALLOWED_EASE_RE = /^ease-(?:linear|in|\[var\(--ae-ease-spring\)\])$/;
const DURATION_UTILITY_RE = /^duration-(?:\d+|\[[^\]]+\]|initial)$/;
const ARBITRARY_PX_REM_TYPOGRAPHY_RE =
  /^text-\[[^\]]*\d(?:px|rem)\b[^\]]*\](?:\/(?:[a-zA-Z0-9._-]+|\[[^\]]+\]|\([^)]+\)))?$/i;
const RAW_AE_RGB_VAR_RE =
  /\[.*rgb\s*\(\s*var\s*\(\s*--ae-[a-z0-9-]+-rgb\s*\)/i;
const DISABLED_OPACITY_RE = /^opacity-(?:\d+|\[[^\]]+\])$/;
const RAW_GLASS_UTILITY_RE =
  /^(?:(?:bg|border(?:-(?:t|r|b|l|x|y|s|e|bs|be))?|ring|outline|divide)-glass-(?:card|inset|hairline)|shadow-glass(?:-sm)?|ae-glass-specular)$/;
const HEX_COLOR_RE =
  /(^|[^a-zA-Z0-9_.-])(#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{4}|[0-9a-fA-F]{3}))(?=[^a-zA-Z0-9_-]|$)/g;
const COLOR_FN_RE =
  /(^|[^a-z0-9_-])((?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)\s*\(\s*(?:[0-9]|\.[0-9]))/gi;
const PROSE_REF_RE =
  /(^|[^a-z0-9_-])(pr|order|issue|ticket|task|run|build|step|chunk|item|case|ref|no\.?)\s+$/i;
const DEFAULT_CANONICAL_HEX_FILES = new Set(['web/ui/src/lib/useAerialTheme.ts']);
const CANONICAL_THEME_HEXES = new Set(['#181825', '#eff1f5']);
const AERIAL_UI_IMPORT_RE = /^@(?:aerial\/ui|azylman\/aerial-ui)(?:\/|$)/;
const SVG_ELEMENTS = new Set([
  'svg',
  'g',
  'path',
  'rect',
  'circle',
  'ellipse',
  'line',
  'polyline',
  'polygon',
  'defs',
  'linearGradient',
  'radialGradient',
  'stop',
  'marker',
  'pattern',
  'clipPath',
  'mask',
  'text',
  'tspan',
  'textPath',
  'title',
  'desc',
  'symbol',
  'use',
  'image',
  'foreignObject',
  'filter',
  'feBlend',
  'feColorMatrix',
  'feComponentTransfer',
  'feComposite',
  'feConvolveMatrix',
  'feDiffuseLighting',
  'feDisplacementMap',
  'feDistantLight',
  'feDropShadow',
  'feFlood',
  'feFuncA',
  'feFuncB',
  'feFuncG',
  'feFuncR',
  'feGaussianBlur',
  'feImage',
  'feMerge',
  'feMergeNode',
  'feMorphology',
  'feOffset',
  'fePointLight',
  'feSpecularLighting',
  'feSpotLight',
  'feTile',
  'feTurbulence',
  'animate',
  'animateMotion',
  'animateTransform',
  'mpath',
  'set',
  'switch',
  'view',
]);
const ALLOWED_INTRINSIC_ELEMENTS = new Set([
  // Layout / landmarks (header -> <AppHeader>, aside -> <Sidebar>)
  'div',
  'span',
  'main',
  'footer',
  'nav',
  'section',
  'article',
  'form',
  // Prose / lists
  'h1',
  'h2',
  'h3',
  'h4',
  'h5',
  'h6',
  'p',
  'strong',
  'em',
  'blockquote',
  'mark',
  'br',
  'small',
  'time',
  'sub',
  'sup',
  'abbr',
  'ul',
  'ol',
  'li',
  'dl',
  'dt',
  'dd',
  // Native media / embeds
  'img',
  'picture',
  'source',
  'track',
  'video',
  'audio',
  'canvas',
  'iframe',
  // SVG primitives
  ...SVG_ELEMENTS,
]);
const DISALLOWED_ELEMENT_SUGGESTIONS: Readonly<Record<string, string>> = {
  button: 'use <Button>, <Button iconOnly>, <Toggle>, or <Card render={<button />}> from @azylman/aerial-ui',
  input: 'use @azylman/aerial-ui form primitives (only type="hidden" is exempt)',
  select: 'use <Select> or <Combobox> from @azylman/aerial-ui',
  textarea: 'use <Field.Control render={<textarea />} /> from @azylman/aerial-ui',
  label: 'use <Field.Root><Field.Label> from @azylman/aerial-ui',
  details: 'use <Accordion.Root> from @azylman/aerial-ui',
  summary: 'use <Accordion.Trigger> from @azylman/aerial-ui',
  table: 'use <Table.Root> from @azylman/aerial-ui',
  thead: 'use <Table.Header> from @azylman/aerial-ui',
  tbody: 'use <Table.Body> from @azylman/aerial-ui',
  tfoot: 'use <Table.Body> from @azylman/aerial-ui',
  tr: 'use <Table.Row> from @azylman/aerial-ui',
  th: 'use <Table.Head> from @azylman/aerial-ui',
  td: 'use <Table.Cell> from @azylman/aerial-ui',
  caption: 'use <Table.Caption> from @azylman/aerial-ui',
  pre: 'use <CodeBlock> from @azylman/aerial-ui',
  code: 'use <InlineCode> or <CodeBlock> from @azylman/aerial-ui',
  a: 'use <Link> (or render={<a />} inside a Base UI @azylman/aerial-ui primitive)',
  figure: 'use <Card role="figure" aria-labelledby="..."> from @azylman/aerial-ui',
  figcaption: 'use a labelled <p> inside a role="figure" container',
  header: 'use <AppHeader> from @azylman/aerial-ui',
  aside: 'use <Sidebar> from @azylman/aerial-ui',
  hr: 'use <Separator> from @azylman/aerial-ui',
  dialog: 'use <Dialog>, <AlertDialog>, or <Drawer> from @azylman/aerial-ui',
  progress: 'use <Progress> from @azylman/aerial-ui',
  meter: 'use <Meter> from @azylman/aerial-ui',
  fieldset: 'use <Card> or <Field.Root> from @azylman/aerial-ui',
};
const RAW_ARIA_ROLES: Readonly<Record<string, string>> = {
  tablist: 'use <Tabs> from @aerial/ui',
  toolbar: 'use <Toolbar> from @aerial/ui',
  slider: 'use <Slider> from @aerial/ui',
  dialog: 'use <Dialog>, <AlertDialog>, or <Drawer> from @aerial/ui',
  alert: 'use <Banner role="alert"> or <Toast> from @aerial/ui',
  progressbar: 'use <Progress> from @aerial/ui',
  switch: 'use <Switch> from @aerial/ui',
  checkbox: 'use <Checkbox> from @aerial/ui',
};
const SURFACE_BG_CLASSES = new Set([
  'bg-surface',
  'bg-surface-elevated',
  'bg-surface-muted',
  'bg-canvas',
]);
const NON_COLOR_BG_RE =
  /^bg-(?:transparent|none|inherit|current|fixed|local|scroll|auto|cover|contain|center|top|bottom|left|right|repeat|no-repeat|clip-|origin-|size-|position-|blend-|linear-|radial-|conic-|gradient-)/;
const SOFT_BG_RE = /^bg-[a-z-]+-soft$/;
const TONED_BORDER_RE = /^border-[a-z-]+-border$/;
const BORDER_WIDTH_RE = /^border(?:-(?:x|y|t|r|b|l|s|e))?(?:-(?:2|4|8))?$/;
const PADDING_UTILITY_RE = /^p[xytrblse]?-(?!0$)/;
const SHADOW_UTILITY_RE = /^shadow(?:-(?:2xs|xs|sm|md|lg|xl|2xl|inner|\[))?$/;

const UI_BARREL_TARGETS = new Set([
  'web/ui/src',
  'web/ui/src/index',
  'web/ui/src/index.ts',
]);

function isRelativeUiComponentImport(file: string, spec: string): boolean {
  if (!spec.startsWith('.')) return false;
  const normFile = file.replace(/\\/g, '/');
  const normSpec = spec.replace(/\\/g, '/');
  const resolved = posix.normalize(posix.join(posix.dirname(normFile), normSpec)).replace(/\/+$/, '');
  return (
    resolved.startsWith('web/ui/src/components/') ||
    resolved === 'web/ui/src/components' ||
    UI_BARREL_TARGETS.has(resolved)
  );
}

const MAX_CLASS_BRANCHES = 64;

function combineClassBranches(a: string[][], b: string[][]): string[][] {
  if (a.length === 0) return b;
  if (b.length === 0) return a;
  if (a.length * b.length <= MAX_CLASS_BRANCHES) {
    const out: string[][] = [];
    for (const left of a) {
      for (const right of b) {
        out.push([...left, ...right]);
      }
    }
    return out;
  }
  const mergedRight = b.flat();
  return a.map((left) => [...left, ...mergedRight]);
}

function splitClassTokens(text: string | undefined): string[] {
  return text ? text.split(/\s+/).filter(Boolean) : [];
}

function evaluateSurfaceClassSet(htmlTag: string, tokens: readonly string[]): string | null {
  let hasSurfaceBg = false;
  let hasAnyBg = false;
  let hasSoftBg = false;
  let hasTonedBorder = false;
  let hasBorder = false;
  let hasBorderDashed = false;
  let hasRounded = false;
  let hasRoundedFull = false;
  let hasBadgeRounded = false;
  let hasBeforeRoundedFull = false;
  let hasBeforeBg = false;
  let hasAfterRoundedFull = false;
  let hasAfterBg = false;
  let hasPadding = false;
  let hasShadow = false;
  let hasSmallSize = false;
  let hasSquareSize = false;
  let hasItemsCenter = false;
  let hasJustifyCenter = false;
  let hasIconBadgeRounded = false;
  let hasSmallW = false;
  let hasSmallH = false;

  for (const tok of tokens) {
    const { variants, base } = splitTailwindVariants(tok);
    if (variants.includes('before')) {
      if (base === 'rounded-full') hasBeforeRoundedFull = true;
      if (base.startsWith('bg-') && !NON_COLOR_BG_RE.test(base)) hasBeforeBg = true;
    }
    if (variants.includes('after')) {
      if (base === 'rounded-full') hasAfterRoundedFull = true;
      if (base.startsWith('bg-') && !NON_COLOR_BG_RE.test(base)) hasAfterBg = true;
    }
    if (isInteractiveStateOrPseudoVariant(variants)) continue;
    if (SURFACE_BG_CLASSES.has(base)) hasSurfaceBg = true;
    if (base.startsWith('bg-') && !NON_COLOR_BG_RE.test(base)) hasAnyBg = true;
    if (SOFT_BG_RE.test(base)) hasSoftBg = true;
    if (TONED_BORDER_RE.test(base)) hasTonedBorder = true;
    if (BORDER_WIDTH_RE.test(base)) hasBorder = true;
    if (base === 'border-dashed') hasBorderDashed = true;
    if (base === 'rounded' || (base.startsWith('rounded-') && base !== 'rounded-none')) {
      hasRounded = true;
    }
    if (base === 'rounded-full') hasRoundedFull = true;
    if (base === 'rounded-sm' || base === 'rounded-md' || base === 'rounded-lg') {
      hasBadgeRounded = true;
    }
    if (base === 'rounded-md' || base === 'rounded-lg') {
      hasIconBadgeRounded = true;
    }
    if (PADDING_UTILITY_RE.test(base)) hasPadding = true;
    if (SHADOW_UTILITY_RE.test(base)) hasShadow = true;
    if (base.startsWith('size-') && isSmallDotLength(base.slice(5))) hasSmallSize = true;
    if (SQUARE_SIZE_RE.test(base)) hasSquareSize = true;
    if (base === 'items-center') hasItemsCenter = true;
    if (base === 'justify-center') hasJustifyCenter = true;
    if (base.startsWith('w-') && isSmallDotLength(base.slice(2))) hasSmallW = true;
    if (base.startsWith('h-') && isSmallDotLength(base.slice(2))) hasSmallH = true;
  }

  if ((hasBeforeRoundedFull && hasBeforeBg) || (hasAfterRoundedFull && hasAfterBg)) {
    return `pseudo-element status dot on <${htmlTag}> (before:/after: rounded-full + bg-*) is forbidden in strictPrimitives mode (use <StatusDot> from @azylman/aerial-ui)`;
  }
  if (
    (htmlTag === 'div' || htmlTag === 'span') &&
    hasSquareSize &&
    hasIconBadgeRounded &&
    hasSoftBg &&
    hasItemsCenter &&
    hasJustifyCenter
  ) {
    return `icon-badge lookalike <${htmlTag}> (size-* + rounded-md/lg + bg-*-soft + items-center + justify-center) is forbidden in strictPrimitives mode (use <IconBadge> from @azylman/aerial-ui)`;
  }
  if (htmlTag !== 'span' && hasSoftBg && hasTonedBorder) {
    return `banner-like <${htmlTag}> (bg-*-soft + border-*-border) is forbidden in strictPrimitives mode (use <Banner> from @azylman/aerial-ui)`;
  }
  if (
    htmlTag !== 'span' &&
    hasSurfaceBg &&
    hasBorder &&
    hasRounded &&
    (hasPadding || hasShadow || htmlTag === 'article' || htmlTag === 'section')
  ) {
    return `card-like <${htmlTag}> is forbidden in strictPrimitives mode (use <Card> from @azylman/aerial-ui)`;
  }
  if (htmlTag === 'span' && hasRoundedFull && hasAnyBg && (hasSmallSize || (hasSmallW && hasSmallH))) {
    return 'dot-like <span> is forbidden in strictPrimitives mode (use <StatusDot> from @azylman/aerial-ui)';
  }
  const isDashedOutlineWell = htmlTag === 'div' && hasBorderDashed && !hasAnyBg && !hasRoundedFull;
  if (
    !isDashedOutlineWell &&
    (htmlTag === 'span' || htmlTag === 'div') &&
    (hasRoundedFull || hasBadgeRounded) &&
    (hasAnyBg || hasBorder) &&
    hasPadding
  ) {
    return `pill/badge-like <${htmlTag}> is forbidden in strictPrimitives mode (use <Badge> from @azylman/aerial-ui)`;
  }
  return null;
}

function evaluateSpinnerClassSet(htmlTag: string, tokens: readonly string[]): string | null {
  if (htmlTag !== 'div' && htmlTag !== 'span') return null;
  let hasSpin = false;
  let hasBorder = false;
  let hasRoundedFull = false;
  for (const tok of tokens) {
    const { variants, base } = splitTailwindVariants(tok);
    if (isInteractiveStateOrPseudoVariant(variants)) continue;
    if (base === 'animate-spin') hasSpin = true;
    if (BORDER_WIDTH_RE.test(base)) hasBorder = true;
    if (base === 'rounded-full') hasRoundedFull = true;
  }
  if (hasSpin && hasBorder && hasRoundedFull) {
    return `hand-rolled spinner <${htmlTag}> (animate-spin + border-* + rounded-full) is forbidden in strictPrimitives mode (use <Spinner size="..." /> from @azylman/aerial-ui)`;
  }
  return null;
}

function evaluateModalOverlayClassSet(
  htmlTag: string,
  tokens: readonly string[],
  isDialogRoleOrModal: boolean,
): string | null {
  let hasFixed = false;
  let hasAbsolute = false;
  let hasInset0 = false;
  let hasPointerEventsNone = false;
  let hasScrimOrBlur = false;
  for (const tok of tokens) {
    const { variants, base } = splitTailwindVariants(tok);
    if (isInteractiveStateOrPseudoVariant(variants)) continue;
    if (base === 'fixed') hasFixed = true;
    if (base === 'absolute') hasAbsolute = true;
    if (base === 'inset-0') hasInset0 = true;
    if (base === 'pointer-events-none') hasPointerEventsNone = true;
    if (base === 'bg-scrim' || base.startsWith('backdrop-blur')) hasScrimOrBlur = true;
  }
  if (hasFixed && hasInset0 && (!hasPointerEventsNone || hasScrimOrBlur || isDialogRoleOrModal)) {
    return `hand-rolled modal overlay <${htmlTag}> (fixed inset-0) is forbidden in strictPrimitives mode (use <Dialog> or <Drawer> from @azylman/aerial-ui)`;
  }
  if (hasAbsolute && hasInset0 && (hasScrimOrBlur || isDialogRoleOrModal)) {
    return `hand-rolled modal overlay <${htmlTag}> (absolute inset-0) is forbidden in strictPrimitives mode (use <Dialog> or <Drawer> from @azylman/aerial-ui)`;
  }
  return null;
}

function parseSvgNumericAttrValue(raw: string | undefined): number | undefined {
  if (!raw) return undefined;
  const match = /^\s*(\d+(?:\.\d+)?)\s*(?:px)?\s*$/i.exec(raw);
  if (!match) return undefined;
  const num = Number(match[1]);
  return Number.isFinite(num) && num > 0 ? num : undefined;
}

function parseSvgViewBoxSize(raw: string | undefined): { width: number; height: number } | null {
  if (!raw) return null;
  const parts = raw
    .trim()
    .split(/[\s,]+/)
    .map((p) => Number(p));
  if (parts.length !== 4 || parts.some((n) => !Number.isFinite(n))) return null;
  const width = parts[2]!;
  const height = parts[3]!;
  if (width <= 0 || height <= 0) return null;
  return { width, height };
}

function isInteractiveStateOrPseudoVariant(variants: readonly string[]): boolean {
  return variants.some(
    (v) =>
      v === 'hover' ||
      v === 'focus' ||
      v === 'focus-visible' ||
      v === 'focus-within' ||
      v === 'active' ||
      v === 'disabled' ||
      v === 'visited' ||
      v === 'checked' ||
      v === 'selected' ||
      v === '*' ||
      v === '**' ||
      v.includes('[&') ||
      v.startsWith('group-') ||
      v.startsWith('peer-') ||
      v.startsWith('aria-') ||
      v.startsWith('data-') ||
      v.startsWith('before') ||
      v.startsWith('after') ||
      v.startsWith('placeholder'),
  );
}

function isSmallDotLength(value: string): boolean {
  if (/^(?:1|1\.5|2|2\.5|3|3\.5|4)$/.test(value)) return true;
  const pxMatch = /^\[(\d+(?:\.\d+)?)px\]$/.exec(value);
  if (!pxMatch) return false;
  const px = Number(pxMatch[1]);
  return px > 0 && px <= 16;
}

function isSmallIconTailwindLength(value: string): boolean {
  return /^(?:3|3\.5|4|4\.5|5|5\.5|6|6\.5|7|7\.5|8)$/.test(value);
}

function evaluateSvgClassIconSize(tokens: readonly string[]): string | null {
  let matchedSize: string | undefined;
  let matchedW: string | undefined;
  let matchedH: string | undefined;
  for (const tok of tokens) {
    const { variants, base } = splitTailwindVariants(tok);
    if (isInteractiveStateOrPseudoVariant(variants)) continue;
    if (base.startsWith('size-') && isSmallIconTailwindLength(base.slice(5))) {
      matchedSize = tok;
    }
    if (base.startsWith('w-') && isSmallIconTailwindLength(base.slice(2))) {
      matchedW = tok;
    }
    if (base.startsWith('h-') && isSmallIconTailwindLength(base.slice(2))) {
      matchedH = tok;
    }
  }
  if (matchedSize) return `className="${matchedSize}"`;
  if (matchedW && matchedH) return `className="${matchedW} ${matchedH}"`;
  return null;
}
const CLASS_HELPER_CALLS = new Set(['cn', 'clsx', 'classNames', 'twMerge', 'cx']);
const ALLOWED_TEXT_ALIGN_CLASSES = new Set([
  'text-left',
  'text-center',
  'text-right',
  'text-start',
  'text-end',
]);
const ALLOWED_HEIGHT_CLASSES = new Set([
  'h-full',
  'h-screen',
  'h-dvh',
  'h-svh',
  'h-lvh',
]);
const ALLOWED_MIN_HEIGHT_CLASSES = new Set([
  'min-h-0',
  'min-h-full',
  'min-h-screen',
]);
const ALLOWED_WIDTH_CLASSES = new Set([
  'w-full',
  'w-screen',
  'w-fit',
  'w-auto',
]);
const ALLOWED_MAX_HEIGHT_CLASSES = new Set([
  'max-h-full',
  'max-h-screen',
  'max-h-dvh',
  'max-h-svh',
  'max-h-lvh',
  'max-h-none',
]);
const DISALLOWED_EXACT_UI_CLASSES = new Set([
  'border',
  'ring',
  'inset-ring',
  'outline',
  'rounded',
  'shadow',
  'drop-shadow',
  'inset-shadow',
  'uppercase',
  'lowercase',
  'capitalize',
  'normal-case',
  'italic',
  'not-italic',
  'underline',
  'line-through',
  'no-underline',
  'antialiased',
  'transition',
  'blur',
  'grayscale',
  'invert',
  'sepia',
  'transform',
]);
const DISALLOWED_UI_STATE_VARIANTS = new Set([
  'hover',
  'active',
  'focus',
  'focus-visible',
  'focus-within',
  'group-hover',
  'group-focus-visible',
  'dark',
]);
const DISALLOWED_UI_CLASS_PREFIXES: ReadonlyArray<readonly [string, string]> = [
  ['bg-', 'background override'],
  ['from-', 'gradient override'],
  ['via-', 'gradient override'],
  ['to-', 'gradient override'],
  ['border-', 'border override'],
  ['divide-', 'divider override'],
  ['ring-', 'ring override'],
  ['inset-ring-', 'inset-ring override'],
  ['outline-', 'outline override'],
  ['rounded-', 'border-radius override'],
  ['shadow-', 'shadow override'],
  ['drop-shadow-', 'drop-shadow override'],
  ['inset-shadow-', 'inset-shadow override'],
  ['backdrop-', 'backdrop override'],
  ['p-', 'internal padding override'],
  ['px-', 'internal padding override'],
  ['py-', 'internal padding override'],
  ['pt-', 'internal padding override'],
  ['pr-', 'internal padding override'],
  ['pb-', 'internal padding override'],
  ['pl-', 'internal padding override'],
  ['ps-', 'internal padding override'],
  ['pe-', 'internal padding override'],
  ['font-', 'typography override'],
  ['leading-', 'typography override'],
  ['tracking-', 'typography override'],
  ['decoration-', 'typography override'],
  ['accent-', 'color override'],
  ['caret-', 'color override'],
  ['fill-', 'SVG fill override'],
  ['stroke-', 'SVG stroke override'],
  ['opacity-', 'opacity override'],
  ['translate-', 'transform override'],
  ['scale-', 'transform override'],
  ['rotate-', 'transform override'],
  ['skew-', 'transform override'],
  ['origin-', 'transform override'],
  ['animate-', 'motion override'],
  ['transition-', 'motion override'],
  ['duration-', 'motion override'],
  ['ease-', 'motion override'],
  ['delay-', 'motion override'],
  ['blur-', 'filter override'],
  ['brightness-', 'filter override'],
  ['contrast-', 'filter override'],
  ['grayscale-', 'filter override'],
  ['hue-rotate-', 'filter override'],
  ['invert-', 'filter override'],
  ['saturate-', 'filter override'],
  ['sepia-', 'filter override'],
  ['mix-blend-', 'blend override'],
  ['appearance-', 'visual skinning override'],
];

function stripImportant(token: string): string {
  let out = token;
  if (out.startsWith('!')) out = out.slice(1);
  if (out.endsWith('!')) out = out.slice(0, -1);
  return out;
}

function splitTailwindVariants(rawToken: string): { variants: string[]; base: string } {
  const token = stripImportant(rawToken);
  const variants: string[] = [];
  let bracketDepth = 0;
  let parenDepth = 0;
  let start = 0;
  for (let i = 0; i < token.length; i += 1) {
    const ch = token[i]!;
    if (ch === '[') {
      bracketDepth += 1;
    } else if (ch === ']') {
      if (bracketDepth > 0) bracketDepth -= 1;
    } else if (ch === '(') {
      parenDepth += 1;
    } else if (ch === ')') {
      if (parenDepth > 0) parenDepth -= 1;
    } else if (ch === ':' && bracketDepth === 0 && parenDepth === 0) {
      variants.push(stripImportant(token.slice(start, i)));
      start = i + 1;
    }
  }
  return { variants, base: stripImportant(token.slice(start)) };
}

export function isColorOpacityModifier(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  const match = COLOR_OPACITY_PREFIX_RE.exec(base);
  if (!match) return false;
  const colorPart = match[1]!;
  if (base.startsWith('border-spacing-')) return false;
  if (colorPart.startsWith('[') && !ARBITRARY_COLOR_INNER_RE.test(colorPart)) {
    return false;
  }
  if (colorPart.startsWith('(') && !PAREN_COLOR_INNER_RE.test(colorPart)) {
    return false;
  }
  if (base.startsWith('text-') && TAILWIND_FONT_SIZE_RE.test(colorPart)) {
    return false;
  }
  return true;
}

export function isArbitraryTypography(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_TYPOGRAPHY_RE.test(base);
}

export function isArbitraryBorderWidth(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_BORDER_WIDTH_RE.test(base);
}

export function isArbitraryShadow(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_SHADOW_RE.test(base);
}

export function isArbitraryBackdrop(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_BACKDROP_RE.test(base);
}

export function isRawGlassUtility(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return RAW_GLASS_UTILITY_RE.test(base);
}

export function isDarkVariant(rawToken: string): boolean {
  const { variants } = splitTailwindVariants(rawToken.trim());
  return variants.includes('dark');
}

export function isRawBwColor(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return RAW_BW_COLOR_RE.test(base);
}

export function isArbitraryOpacity(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_OPACITY_RE.test(base);
}

export function isArbitraryStroke(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_STROKE_RE.test(base);
}

export function isArbitraryOutline(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_OUTLINE_RE.test(base);
}

export function isDisallowedRadius(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DISALLOWED_RADIUS_RE.test(base);
}

export function isDisallowedShadow(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DISALLOWED_SHADOW_RE.test(base);
}

export function isDisallowedBlur(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DISALLOWED_BLUR_RE.test(base);
}

export function isDisallowedEase(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DISALLOWED_EASE_RE.test(base);
}

export function isDisallowedDuration(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DURATION_UTILITY_RE.test(base) && base !== 'duration-150' && base !== 'duration-250';
}

export function isAnyDuration(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DURATION_UTILITY_RE.test(base);
}

export function isDisallowedZIndex(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return DISALLOWED_Z_INDEX_RE.test(base);
}

export function isArbitraryPxTypography(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_PX_REM_TYPOGRAPHY_RE.test(base);
}

export function isRawMediaRgbVarUtility(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  if (!base.includes('[')) return false;
  if (base.startsWith('shadow-[')) return false;
  return RAW_AE_RGB_VAR_RE.test(normalizeTailwindBrackets(base));
}

export function isDisallowedDisabledOpacity(rawToken: string): boolean {
  const { variants, base } = splitTailwindVariants(rawToken.trim());
  if (!variants.some((v) => v === 'disabled' || v === 'data-[disabled]')) return false;
  return DISABLED_OPACITY_RE.test(base) && base !== 'opacity-50';
}

export function isDisallowedRingOffset(rawToken: string): boolean {
  const { variants, base } = splitTailwindVariants(rawToken.trim());
  return variants.includes('focus-visible') && base === 'ring-offset-1';
}

export function isArbitraryFilter(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_FILTER_RE.test(base);
}

const ICON_NAME_ALIASES: Readonly<Record<string, string>> = {
  'volume-off': 'volume-x',
};
const SVG_VIEWBOX_ATTR_RE = /\bviewBox\s*=\s*["']([^"']+)["']/i;
const SVG_STROKE_WIDTH_2_RE = /\bstroke-width\s*=\s*(?:["']2(?:\.0+)?["']|2(?:\.0+)?(?=[\s/>]))/i;
const INTERACTIVE_HTML_ELEMENTS = new Set([
  'button',
  'a',
  'input',
  'select',
  'textarea',
  'summary',
]);
const INTERACTIVE_UI_COMPONENTS = new Set([
  'Button',
  'Link',
  'Toggle',
  'Checkbox',
  'Switch',
  'Radio',
]);

export function normalizeIconName(rawPath: string): string {
  const withoutQuery = rawPath.split(/[?#]/, 1)[0] ?? '';
  const base = withoutQuery.split(/[\\/]/).pop() ?? '';
  const stem = base.replace(/\.svg$/i, '');
  const kebab = stem
    .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
    .replace(/[_\s]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '')
    .toLowerCase()
    .replace(/-(?:icon|glyph|svg)$/, '');
  return ICON_NAME_ALIASES[kebab] ?? kebab;
}

export function matchDuplicateBuiltInIconName(
  rawPath: string,
  builtInIconNames: ReadonlySet<string>,
): string | null {
  const withoutQuery = rawPath.split(/[?#]/, 1)[0] ?? '';
  const base = withoutQuery.split(/[\\/]/).pop() ?? '';
  const stem = base.replace(/\.svg$/i, '');
  const normalized = normalizeIconName(rawPath);
  if (!normalized || !builtInIconNames.has(normalized)) return null;
  if (normalized.length <= 1 && !/(?:^|[-_])(?:icon|glyph)$/i.test(stem)) {
    return null;
  }
  return normalized;
}

export function checkLocalSvgIcon(
  file: string,
  content: string,
  builtInIconNames: ReadonlySet<string> = getBuiltInIconNames(),
): LintViolation[] {
  const normFile = file.replace(/\\/g, '/');
  if (
    normFile === 'favicon.svg' ||
    normFile.endsWith('/favicon.svg') ||
    normFile.startsWith('web/theme/')
  ) {
    return [];
  }
  const out: LintViolation[] = [];
  const dupName = matchDuplicateBuiltInIconName(normFile, builtInIconNames);
  if (dupName) {
    out.push({
      file,
      line: 1,
      rule: 'tsx-duplicate-icon-svg',
      message: `local SVG asset "${normFile}" duplicates built-in <Icon name="${dupName}" /> (use <Icon name="${dupName}" /> from @azylman/aerial-ui instead)`,
    });
  }
  const vbMatch = SVG_VIEWBOX_ATTR_RE.exec(content);
  const vb = parseSvgViewBoxSize(vbMatch?.[1]);
  const isSmallUiIcon =
    (vb !== null && vb.width <= 32 && vb.height <= 32) || /(?:^|\/)icons\//i.test(normFile);
  if (isSmallUiIcon) {
    const swMatch = SVG_STROKE_WIDTH_2_RE.exec(content);
    if (swMatch) {
      out.push({
        file,
        line: 1 + countNewlines(content.slice(0, swMatch.index)),
        rule: 'tsx-duplicate-icon-svg',
        message:
          'local UI icon SVG uses stroke-width="2" (use <Icon name="..." /> from @azylman/aerial-ui, which enforces 1.75 strokeWidth)',
      });
    }
  }
  return out;
}

export function isArbitrarySpacing(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_SPACING_RE.test(base);
}

export function isArbitraryInset(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  const match = ARBITRARY_INSET_RE.exec(base);
  if (!match) return false;
  const parts = match[1]!.trim().split('_');
  return parts.length > 0 && parts.every((part) => FIXED_INSET_LENGTH_RE.test(part));
}

export function isArbitraryZIndex(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  if (AE_Z_VAR_RE.test(base)) return false;
  return ARBITRARY_Z_INDEX_RE.test(base);
}

export function isArbitraryMotion(rawToken: string): boolean {
  const { base } = splitTailwindVariants(rawToken.trim());
  return ARBITRARY_MOTION_RE.test(base);
}

function findUnprotectedMotionToken(tokens: readonly string[]): string | null {
  let hasGuard = false;
  let firstMotionTok: string | null = null;
  for (const tok of tokens) {
    const { variants, base } = splitTailwindVariants(tok);
    if (variants.includes('motion-reduce') || variants.includes('motion-ready')) {
      hasGuard = true;
      continue;
    }
    if (base === 'transition-none' || base === 'animate-none') continue;
    if (MOTION_UTILITY_RE.test(base) && !firstMotionTok) {
      firstMotionTok = tok;
    }
  }
  return hasGuard ? null : firstMotionTok;
}

export function classifyDisallowedUiOverride(rawToken: string, isSkeleton: boolean): string | null {
  const { variants, base } = splitTailwindVariants(rawToken.trim());
  if (variants.some((variant) => variant.includes('[&'))) {
    return 'arbitrary child selector';
  }
  if (
    variants.some(
      (variant) =>
        variant === '*' ||
        variant === '**' ||
        /(?:^|-)has-\[|(?:^|-)in-\[|(?:^|-)not-\[/.test(variant),
    )
  ) {
    return 'child/relational variant';
  }
  if (variants.some((variant) => DISALLOWED_UI_STATE_VARIANTS.has(variant))) {
    return 'state/hover override';
  }
  if (base.startsWith('[') && base.endsWith(']') && base.includes(':')) {
    return 'arbitrary property override';
  }
  if (DISALLOWED_EXACT_UI_CLASSES.has(base)) {
    return 'visual skinning override';
  }
  if (base.startsWith('text-')) {
    return ALLOWED_TEXT_ALIGN_CLASSES.has(base) ? null : 'typography/text override';
  }
  if (!isSkeleton) {
    if (base.startsWith('h-') && !ALLOWED_HEIGHT_CLASSES.has(base)) {
      return 'fixed height override';
    }
    if (base.startsWith('min-h-') && !ALLOWED_MIN_HEIGHT_CLASSES.has(base)) {
      return 'min-height override';
    }
    if (base.startsWith('max-h-') && !ALLOWED_MAX_HEIGHT_CLASSES.has(base)) {
      return 'max-height override';
    }
    if (base.startsWith('w-') && !ALLOWED_WIDTH_CLASSES.has(base)) {
      return 'fixed width override';
    }
    if (base.startsWith('size-') && base !== 'size-full') {
      return 'fixed size/height override';
    }
  }
  const unnegated = base.startsWith('-') ? base.slice(1) : base;
  for (const [prefix, reason] of DISALLOWED_UI_CLASS_PREFIXES) {
    if (unnegated.startsWith(prefix)) return reason;
  }
  return null;
}

interface UiComponentBinding {
  readonly exportedName: string;
}

function resolveJsxTagChain(node: AstNode, k: SyntaxKindMap): string[] | undefined {
  if (node.kind === k.Identifier && node.text) {
    return [node.text];
  }
  if (node.kind === k.PropertyAccessExpression && node.name?.kind === k.Identifier && node.name.text && node.expression) {
    const prefix = resolveJsxTagChain(node.expression, k);
    if (!prefix) return undefined;
    prefix.push(node.name.text);
    return prefix;
  }
  return undefined;
}

function kebabToCamel(prop: string): string {
  return prop.replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
}

function isPaddingOrMarginStyleProp(rawProp: string): boolean {
  const camel = kebabToCamel(rawProp.trim());
  return camel === 'padding' || camel.startsWith('padding') || camel === 'margin' || camel.startsWith('margin');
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

function isDisplayNoneLiteral(node: AstNode | undefined, k: SyntaxKindMap): boolean {
  const cur = unwrapExpr(node, k);
  return Boolean(
    cur &&
      (cur.kind === k.StringLiteral || cur.kind === k.NoSubstitutionTemplateLiteral) &&
      cur.text?.trim().toLowerCase() === 'none',
  );
}

function isStaticDisplayVisibleBranch(node: AstNode | undefined, k: SyntaxKindMap): boolean {
  const cur = unwrapExpr(node, k);
  if (!cur) return false;
  if (cur.kind === k.Identifier && cur.text === 'undefined') return true;
  if (cur.kind === k.StringLiteral || cur.kind === k.NoSubstitutionTemplateLiteral) {
    const v = cur.text?.trim().toLowerCase() ?? '';
    return (
      v === '' ||
      v === 'block' ||
      v === 'inline' ||
      v === 'inline-block' ||
      v === 'flex' ||
      v === 'inline-flex' ||
      v === 'grid' ||
      v === 'inline-grid' ||
      v === 'contents' ||
      v === 'table' ||
      v === 'list-item'
    );
  }
  return false;
}

function isStaticDisplayToggle(node: AstNode | undefined, k: SyntaxKindMap): boolean {
  const cur = unwrapExpr(node, k);
  if (!cur || cur.kind !== k.ConditionalExpression) return false;
  return (
    (isDisplayNoneLiteral(cur.whenTrue, k) && isStaticDisplayVisibleBranch(cur.whenFalse, k)) ||
    (isDisplayNoneLiteral(cur.whenFalse, k) && isStaticDisplayVisibleBranch(cur.whenTrue, k))
  );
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
  isUiLibraryInternal: boolean,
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
      message: `hardcoded color function "${fnCall}" is forbidden in TSX/TS (use canonical Tailwind theme classes or @aerial/ui components)`,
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
      message: `raw Tailwind palette CSS variable "var(${match[1]})" is forbidden in TSX/TS (use canonical Tailwind theme classes or @aerial/ui components)`,
    });
  }

  LEGACY_VAR_RE.lastIndex = 0;
  while ((match = LEGACY_VAR_RE.exec(rawText)) !== null) {
    out.push({
      file,
      line: baseLine + countNewlines(rawText.slice(0, match.index)),
      rule: 'tsx-legacy-var',
      message: `legacy CSS variable reference "var(${match[1]})" is forbidden in TSX/TS (use canonical Tailwind theme classes or @aerial/ui components)`,
    });
  }

  if (!isUiLibraryInternal) {
    ANY_CSS_VAR_RE.lastIndex = 0;
    while ((match = ANY_CSS_VAR_RE.exec(rawText)) !== null) {
      if (AE_Z_CSS_VAR_RE.test(match[1]!)) continue;
      out.push({
        file,
        line: baseLine + countNewlines(rawText.slice(0, match.index)),
        rule: 'tsx-css-var',
        message: `CSS variable reference "var(${match[1]})" is forbidden outside @aerial/ui (use canonical Tailwind theme tokens or @aerial/ui components)`,
      });
    }

    TW_CSS_VAR_SHORTHAND_RE.lastIndex = 0;
    while ((match = TW_CSS_VAR_SHORTHAND_RE.exec(rawText)) !== null) {
      if (AE_Z_CSS_VAR_RE.test(match[1]!)) continue;
      out.push({
        file,
        line: baseLine + countNewlines(rawText.slice(0, match.index)),
        rule: 'tsx-css-var',
        message: `CSS variable shorthand "var(${match[1]})" is forbidden outside @aerial/ui (use canonical Tailwind theme tokens or @aerial/ui components)`,
      });
    }
  }

  const lines = rawText.split('\n');
  for (let li = 0; li < lines.length; li += 1) {
    for (const tok of lines[li]!.split(/\s+/)) {
      if (!tok) continue;
      const { base: tokBase } = splitTailwindVariants(tok);
      if (tokBase === 'h-screen' || tokBase === 'min-h-screen') {
        const replacement = tokBase === 'h-screen' ? 'h-dvh' : 'min-h-dvh';
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-layout-viewport-vh',
          message: `viewport utility "${tok}" is forbidden (use "${replacement}" for mobile browser chrome safety)`,
        });
      }
      if (isUiLibraryInternal && isRawMediaRgbVarUtility(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-raw-media-rgb-var',
          message: 'raw rgb(var(--ae-*-rgb)/...) color utility is forbidden inside @azylman/aerial-ui (use semantic tokens such as bg-[var(--ae-glass-card)], bg-[var(--ae-media-scrim-soft)], or border-[var(--ae-media-border)])',
        });
      }
      if (isColorOpacityModifier(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-color-opacity-modifier',
          message: `Tailwind color opacity modifier "${tok}" is forbidden (use canonical semantic theme tokens such as bg-scrim, bg-surface-muted, border-*-border, or ring-*-ring)`,
        });
      }
      if (isArbitraryBackdrop(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-arbitrary-backdrop',
          message: `arbitrary backdrop utility "${tok}" is forbidden (use canonical Tailwind backdrop-blur-sm/md/none tokens or @aerial/ui components)`,
        });
      }
      if (isDisallowedRadius(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-radius',
          message: `disallowed border-radius utility "${tok}" is forbidden (use rounded-md, rounded-lg, rounded-full, or rounded-none)`,
        });
      }
      if (isDisallowedShadow(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-shadow',
          message: `disallowed shadow utility "${tok}" is forbidden (use shadow-sm, shadow-md, shadow-lg, or shadow-none)`,
        });
      }
      if (isDisallowedBlur(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-blur',
          message: `disallowed blur utility "${tok}" is forbidden (use backdrop-blur-sm/md/none or blur-sm/md/2xl/none)`,
        });
      }
      if (isDisallowedEase(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-ease',
          message: `disallowed easing utility "${tok}" is forbidden (use ease-out, ease-in-out, or ease-spring)`,
        });
      }
      if (isDisallowedDisabledOpacity(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-disabled-opacity',
          message: `disallowed disabled opacity utility "${tok}" is forbidden (use opacity-50 on disabled:/data-[disabled]: states)`,
        });
      }
      if (isDisallowedRingOffset(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-disallowed-ring-offset',
          message: `disallowed focus ring offset utility "${tok}" is forbidden (use focus-visible:ring-offset-2 or focus-visible:ring-inset)`,
        });
      }
      if (isUiLibraryInternal) {
        if (isDisallowedDuration(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-disallowed-duration',
            message: `disallowed duration utility "${tok}" is forbidden inside @azylman/aerial-ui (use duration-150 or duration-250)`,
          });
        }
        if (isArbitraryPxTypography(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-px-typography',
            message: `arbitrary px/rem typography utility "${tok}" is forbidden inside @azylman/aerial-ui (use canonical Tailwind text-* scale tokens or relative em)`,
          });
        }
      }
      if (isArbitrarySpacing(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-arbitrary-spacing',
          message: `arbitrary spacing utility "${tok}" is forbidden (use canonical Tailwind spacing scale tokens)`,
        });
      }
      if (isArbitraryZIndex(tok)) {
        out.push({
          file,
          line: baseLine + li,
          rule: 'tsx-arbitrary-z-index',
          message: `arbitrary z-index utility "${tok}" is forbidden (use canonical Tailwind z-* scale or @aerial/ui overlay tokens)`,
        });
      }
      if (!isUiLibraryInternal) {
        if (isArbitraryTypography(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-typography',
            message: `arbitrary typography utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind scale tokens such as text-xs/sm/base/lg, leading-tight/normal/relaxed, tracking-tight/wide/wider)`,
          });
        }
        if (isArbitraryBorderWidth(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-border-width',
            message: `arbitrary border-width utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind border, border-2, border-4, or directional variants)`,
          });
        }
        if (isArbitraryShadow(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-shadow',
            message: `arbitrary shadow utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind shadow-* scale tokens or @aerial/ui components)`,
          });
        }
        if (isRawGlassUtility(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-raw-glass-surface',
            message: `raw glass surface utility "${tok}" is forbidden outside @aerial/ui (use @aerial/ui components such as <Card> instead)`,
          });
        }
        if (isDarkVariant(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-dark-variant',
            message: `dark:* variant override "${tok}" is forbidden outside @aerial/ui (use semantic dual-theme tokens instead)`,
          });
        }
        if (isRawBwColor(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-raw-bw-color',
            message: `raw black/white color utility "${tok}" is forbidden outside @aerial/ui (use semantic theme tokens, bg-media-stage, or text-media-ink)`,
          });
        }
        if (isArbitraryOpacity(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-opacity',
            message: `arbitrary opacity utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind opacity-* scale tokens)`,
          });
        }
        if (isArbitraryStroke(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-stroke',
            message: `arbitrary stroke utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind stroke-* scale or semantic color tokens)`,
          });
        }
        if (isArbitraryOutline(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-outline',
            message: `arbitrary outline utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind outline-* / outline-offset-* scale tokens)`,
          });
        }
        if (isArbitraryFilter(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-filter',
            message: `arbitrary filter utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind filter scale tokens such as blur-sm/md/lg/2xl, brightness-*, saturate-*)`,
          });
        }
        if (isArbitraryInset(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-inset',
            message: `arbitrary fixed-length inset utility "${tok}" is forbidden outside @aerial/ui (use standard Tailwind scale utilities or CSS Grid/flex layout)`,
          });
        }
        if (isDisallowedZIndex(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-disallowed-z-index',
            message: `raw z-index utility "${tok}" is forbidden in app TSX (use --ae-z-* CSS custom properties such as z-[var(--ae-z-sticky)], z-[var(--ae-z-header)], z-[var(--ae-z-drawer)], z-[var(--ae-z-dialog)], z-[var(--ae-z-popover)], z-[var(--ae-z-toast)], or z-[var(--ae-z-tooltip)])`,
          });
        }
        if (isAnyDuration(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-disallowed-duration',
            message: `disallowed duration utility "${tok}" is forbidden in app TSX (inherit the 150ms default transition duration from @azylman/aerial-ui theme.css)`,
          });
        }
        if (isArbitraryMotion(tok)) {
          out.push({
            file,
            line: baseLine + li,
            rule: 'tsx-arbitrary-motion',
            message: `arbitrary motion utility "${tok}" is forbidden outside @aerial/ui (use canonical Tailwind duration-*/ease-*/animate-* scale tokens)`,
          });
        }
      }
    }
  }

  VIEWPORT_VH_RE.lastIndex = 0;
  while ((match = VIEWPORT_VH_RE.exec(norm)) !== null) {
    const startIdx = match.index + match[0].indexOf(match[1]!);
    out.push({
      file,
      line: baseLine + countNewlines(norm.slice(0, startIdx)),
      rule: 'tsx-layout-viewport-vh',
      message: 'raw "100vh" is forbidden in TSX/TS (use "100dvh" for mobile browser chrome safety)',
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
      message: `named SVG color "${attrName}="${trimmed}"" is forbidden (use "none", "currentColor", or Tailwind fill-*/stroke-* classes)`,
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
  readonly isUiLibraryFile?: boolean;
  readonly isAerialUiPackageRepo?: boolean;
  readonly strictPrimitives?: boolean;
  readonly builtInIconNames?: ReadonlySet<string>;
}

export function lintTsxSource(
  session: TsParserSession,
  file: string,
  content: string,
  options: TsxLintOptions = {},
): LintViolation[] {
  const canonicalFiles = options.canonicalThemeHexFiles ?? DEFAULT_CANONICAL_HEX_FILES;
  const isCanonicalThemeFile = canonicalFiles.has(file);
  const isUiLibraryInternal = options.isUiLibraryFile === true;
  const isAerialUiRepo = options.isAerialUiPackageRepo === true;
  const strictPrimitives = options.strictPrimitives === true;
  const builtInIconNames = options.builtInIconNames ?? getBuiltInIconNames();
  const normFile = file.replace(/\\/g, '/');
  const isUiComponentFile = normFile.startsWith('web/ui/src/components/');
  const isProseRendererFile = PROSE_RENDERER_FILE_RE.test(normFile);
  const checkRawIconSvgHere =
    strictPrimitives &&
    (!isUiLibraryInternal ||
      (isUiComponentFile && !RAW_ICON_SVG_EXEMPT_UI_FILES.has(normFile)));
  const k = session.syntaxKind;
  const out: LintViolation[] = [];
  const { sourceFile, release } = session.parse(file, content);

  try {
    interface LexicalScope {
      readonly parent: LexicalScope | undefined;
      readonly bindings: Map<string, BindingEntry[]>;
    }
    interface BindingEntry {
      readonly expr: AstNode | undefined;
      readonly scope: LexicalScope;
    }

    const createScope = (parent: LexicalScope | undefined): LexicalScope => ({
      parent,
      bindings: new Map(),
    });
    const moduleScope = createScope(undefined);
    const nodeScopes = new WeakMap<AstNode, LexicalScope>();
    const uiComponents = new Map<string, UiComponentBinding>();
    const importedUiExports = new Set<string>();
    const uiNamespaces = new Set<string>();
    const svgImportBindings = new Map<string, string>();
    const themeWrites: Array<{ line: number; detail: string }> = [];
    let hasColorSchemeSync = false;
    const checkedStyleNodes = new WeakSet<AstNode>();
    const checkedUiStyleNodes = new WeakSet<AstNode>();
    const checkedStyleAttrs = new WeakSet<AstNode>();
    const fragmentNodes = new WeakSet<AstNode>();
    const uiRenderRootNodes = new WeakSet<AstNode>();
    let unicodeIconDepth = 0;
    let codeContainerDepth = 0;
    let buttonDepth = 0;
    let labelContainerDepth = 0;
    let toolbarGroupDepth = 0;
    let cardDepth = 0;
    const isEllipsisTestFile = ELLIPSIS_TEST_FILE_RE.test(normFile);

    const recordBinding = (
      scope: LexicalScope,
      name: string,
      expr: AstNode | undefined,
      exprScope: LexicalScope,
    ) => {
      const entry: BindingEntry = { expr, scope: exprScope };
      const existing = scope.bindings.get(name);
      if (existing) {
        existing.push(entry);
      } else {
        scope.bindings.set(name, [entry]);
      }
    };

    const recordPatternShadows = (scope: LexicalScope, nameNode: AstNode | undefined) => {
      if (!nameNode) return;
      if (nameNode.kind === k.Identifier && nameNode.text) {
        recordBinding(scope, nameNode.text, undefined, scope);
      } else if (
        (nameNode.kind === k.ObjectBindingPattern || nameNode.kind === k.ArrayBindingPattern) &&
        nameNode.elements
      ) {
        for (const el of nameNode.elements) {
          if (el.kind === k.BindingElement) {
            recordPatternShadows(scope, el.name);
          }
        }
      }
    };

    const lookupBindings = (scope: LexicalScope, name: string): BindingEntry[] | undefined => {
      let cur: LexicalScope | undefined = scope;
      while (cur) {
        const hit = cur.bindings.get(name);
        if (hit) return hit;
        cur = cur.parent;
      }
      return undefined;
    };

    const indexWalk = (node: AstNode, scope: LexicalScope) => {
      nodeScopes.set(node, scope);

      if (
        node.kind === k.ImportDeclaration &&
        node.moduleSpecifier?.kind === k.StringLiteral &&
        node.moduleSpecifier.text
      ) {
        const spec = node.moduleSpecifier.text;
        const specPath = spec.split(/[?#]/, 1)[0] ?? '';
        if (specPath.toLowerCase().endsWith('.svg') && !node.importClause?.isTypeOnly) {
          const dupIcon = matchDuplicateBuiltInIconName(spec, builtInIconNames);
          if (dupIcon) {
            out.push({
              file,
              line: nodeLine(sourceFile, node.moduleSpecifier),
              rule: 'tsx-duplicate-icon-svg',
              message: `local SVG import "${spec}" duplicates built-in <Icon name="${dupIcon}" /> (use <Icon name="${dupIcon}" /> from @azylman/aerial-ui instead)`,
            });
          }
          if (node.importClause?.name?.kind === k.Identifier && node.importClause.name.text) {
            svgImportBindings.set(node.importClause.name.text, spec);
          }
        }
      }

      if (
        !isUiLibraryInternal &&
        node.kind === k.ImportDeclaration &&
        node.moduleSpecifier?.kind === k.StringLiteral &&
        node.moduleSpecifier.text &&
        (AERIAL_UI_IMPORT_RE.test(node.moduleSpecifier.text) ||
          (isAerialUiRepo && isRelativeUiComponentImport(file, node.moduleSpecifier.text))) &&
        node.importClause &&
        !node.importClause.isTypeOnly
      ) {
        const clause = node.importClause;
        const bindings = clause.namedBindings;
        if (bindings?.kind === k.NamedImports && bindings.elements) {
          for (const el of bindings.elements) {
            if (el.kind === k.ImportSpecifier && !el.isTypeOnly && el.name?.kind === k.Identifier && el.name.text) {
              const localName = el.name.text;
              const exportedName =
                el.propertyName?.kind === k.Identifier && el.propertyName.text
                  ? el.propertyName.text
                  : localName;
              uiComponents.set(localName, { exportedName });
              importedUiExports.add(exportedName);
            }
          }
        } else if (bindings?.kind === k.NamespaceImport && bindings.name?.kind === k.Identifier && bindings.name.text) {
          uiNamespaces.add(bindings.name.text);
        }
      }

      if (node.kind === k.JsxAttribute && node.name?.kind === k.Identifier) {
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

      let innerScope = scope;
      if (
        node.kind === k.FunctionDeclaration ||
        node.kind === k.FunctionExpression ||
        node.kind === k.ArrowFunction
      ) {
        innerScope = createScope(scope);
        if (node.kind === k.FunctionExpression && node.name?.kind === k.Identifier && node.name.text) {
          recordBinding(innerScope, node.name.text, undefined, innerScope);
        }
        for (const param of node.parameters ?? []) {
          recordPatternShadows(innerScope, param.name);
        }
      } else if (
        node.kind === k.Block ||
        node.kind === k.CatchClause ||
        node.kind === k.ForStatement ||
        node.kind === k.ForInStatement ||
        node.kind === k.ForOfStatement
      ) {
        innerScope = createScope(scope);
      }

      session.forEachChild(node, (child) => indexWalk(child, innerScope));

      if (node.kind === k.VariableDeclaration) {
        if (node.name?.kind === k.Identifier && node.name.text) {
          if (node.initializer) {
            const init = unwrapExpr(node.initializer, k);
            if (init) {
              if (init.kind === k.ArrowFunction || init.kind === k.FunctionExpression) {
                if (init.body) {
                  if (init.body.kind !== k.Block) {
                    recordBinding(scope, node.name.text, init.body, nodeScopes.get(init.body)!);
                  } else {
                    const returns: AstNode[] = [];
                    collectReturnExprs(init.body, k, session.forEachChild, returns);
                    for (const ret of returns) {
                      recordBinding(scope, node.name.text, ret, nodeScopes.get(ret)!);
                    }
                  }
                }
              } else {
                recordBinding(scope, node.name.text, init, scope);
              }
            }
          } else {
            recordBinding(scope, node.name.text, undefined, scope);
          }
        } else {
          recordPatternShadows(scope, node.name);
        }
      } else if (node.kind === k.FunctionDeclaration && node.name?.kind === k.Identifier && node.name.text && node.body) {
        const returns: AstNode[] = [];
        collectReturnExprs(node.body, k, session.forEachChild, returns);
        for (const ret of returns) {
          recordBinding(scope, node.name.text, ret, nodeScopes.get(ret)!);
        }
      }
    };
    indexWalk(sourceFile, moduleScope);

    const collectObjectMemberTargets = (
      objExpr: AstNode,
      objScope: LexicalScope,
      propKey: string | undefined,
      seen: Set<AstNode | BindingEntry>,
      spreadSeen: Set<AstNode> = new Set(),
    ): Array<{ node: AstNode; scope: LexicalScope }> => {
      const results: Array<{ node: AstNode; scope: LexicalScope }> = [];
      for (const target of collectStyleTargets(objExpr, objScope, seen)) {
        if (spreadSeen.has(target.node) || !target.node.properties) continue;
        spreadSeen.add(target.node);
        for (const prop of target.node.properties) {
          if (prop.kind === k.SpreadAssignment && prop.expression) {
            results.push(...collectObjectMemberTargets(prop.expression, target.scope, propKey, seen, spreadSeen));
            continue;
          }
          if (propKey !== undefined && getPropertyNameText(prop.name, k) !== propKey) continue;
          if (prop.kind === k.PropertyAssignment) {
            results.push(...collectStyleTargets(prop.initializer, target.scope, seen));
          } else if (prop.kind === k.ShorthandPropertyAssignment) {
            results.push(...collectStyleTargets(prop.name, target.scope, seen));
          }
        }
      }
      return results;
    };

    const collectStyleTargets = (
      rawNode: AstNode | undefined,
      scope: LexicalScope,
      seen: Set<AstNode | BindingEntry>,
    ): Array<{ node: AstNode; scope: LexicalScope }> => {
      const node = unwrapExpr(rawNode, k);
      if (!node || seen.has(node)) return [];
      seen.add(node);
      if (node.kind === k.ObjectLiteralExpression) return [{ node, scope }];
      if (node.kind === k.ConditionalExpression) {
        return [
          ...collectStyleTargets(node.whenTrue, scope, seen),
          ...collectStyleTargets(node.whenFalse, scope, seen),
        ];
      }
      if (node.kind === k.BinaryExpression) {
        const op = node.operatorToken?.kind;
        if (op === k.AmpersandAmpersandToken) {
          return collectStyleTargets(node.right, scope, seen);
        }
        if (op === k.BarBarToken || op === k.QuestionQuestionToken) {
          return [
            ...collectStyleTargets(node.left, scope, seen),
            ...collectStyleTargets(node.right, scope, seen),
          ];
        }
      }
      if (node.kind === k.PropertyAccessExpression && node.expression && node.name?.kind === k.Identifier && node.name.text) {
        return collectObjectMemberTargets(node.expression, scope, node.name.text, seen);
      }
      if (node.kind === k.Identifier && node.text) {
        const entries = lookupBindings(scope, node.text);
        if (!entries) return [];
        const results: Array<{ node: AstNode; scope: LexicalScope }> = [];
        for (const entry of entries) {
          if (entry.expr && !seen.has(entry)) {
            seen.add(entry);
            results.push(...collectStyleTargets(entry.expr, entry.scope, seen));
          }
        }
        return results;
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
      if (cb.body.kind !== k.Block) {
        return [cb.body];
      }
      const returns: AstNode[] = [];
      collectReturnExprs(cb.body, k, session.forEachChild, returns);
      return returns;
    };

    const checkStyleExpr = (
      rawNode: AstNode | undefined,
      scope: LexicalScope,
      visited: Set<AstNode | BindingEntry>,
      isUiComponent = false,
    ) => {
      const node = unwrapExpr(rawNode, k);
      if (!node || visited.has(node)) return;
      visited.add(node);

      if (node.kind === k.ObjectLiteralExpression && node.properties) {
        const seenSet = isUiComponent ? checkedUiStyleNodes : checkedStyleNodes;
        if (seenSet.has(node)) return;
        seenSet.add(node);
        for (const prop of node.properties) {
          if (prop.kind === k.PropertyAssignment || prop.kind === k.ShorthandPropertyAssignment) {
            const propName = getPropertyNameText(prop.name, k);
            if (!propName) continue;
            if (!isAllowedStyleProp(propName)) {
              out.push({
                file,
                line: nodeLine(sourceFile, prop.name!),
                rule: 'tsx-inline-style-prop',
                message: `CSS property "${propName}" is not in the layout/geometry style allowlist (use Tailwind utilities and @aerial/ui tokens)`,
              });
            } else if (isUiComponent && !isUiLibraryInternal && isPaddingOrMarginStyleProp(propName)) {
              out.push({
                file,
                line: nodeLine(sourceFile, prop.name!),
                rule: 'tsx-inline-style-prop',
                message: `CSS property "${propName}" is forbidden on @aerial/ui components (use a plain layout wrapper for spacing)`,
              });
            }
            if (
              prop.kind === k.PropertyAssignment &&
              kebabToCamel(propName) === 'display' &&
              isStaticDisplayToggle(prop.initializer, k)
            ) {
              out.push({
                file,
                line: nodeLine(sourceFile, prop.name!),
                rule: 'tsx-inline-style-prop',
                message: 'static style={{ display: ... ? "" : "none" }} visibility toggle is forbidden (use conditional rendering or Tailwind hidden/block utilities)',
              });
            }
          } else if (prop.kind === k.SpreadAssignment) {
            checkStyleExpr(prop.expression, scope, visited, isUiComponent);
          }
        }
        return;
      }

      if (node.kind === k.ConditionalExpression) {
        checkStyleExpr(node.whenTrue, scope, visited, isUiComponent);
        checkStyleExpr(node.whenFalse, scope, visited, isUiComponent);
        return;
      }

      if (node.kind === k.BinaryExpression) {
        checkStyleExpr(node.left, scope, visited, isUiComponent);
        checkStyleExpr(node.right, scope, visited, isUiComponent);
        return;
      }

      if (node.kind === k.PropertyAccessExpression && node.expression && node.name?.kind === k.Identifier && node.name.text) {
        const targets = collectStyleTargets(node.expression, scope, new Set());
        for (const target of targets) {
          if (!target.node.properties) continue;
          for (const prop of target.node.properties) {
            if (prop.kind === k.PropertyAssignment && getPropertyNameText(prop.name, k) === node.name.text) {
              checkStyleExpr(prop.initializer, target.scope, visited, isUiComponent);
            } else if (prop.kind === k.ShorthandPropertyAssignment && getPropertyNameText(prop.name, k) === node.name.text) {
              checkStyleExpr(prop.name, target.scope, visited, isUiComponent);
            }
          }
        }
        return;
      }

      if (node.kind === k.ElementAccessExpression && node.expression) {
        const keyNode = unwrapExpr(node.argumentExpression, k);
        if (keyNode && (keyNode.kind === k.StringLiteral || keyNode.kind === k.NoSubstitutionTemplateLiteral) && keyNode.text) {
          const targets = collectStyleTargets(node.expression, scope, new Set());
          for (const target of targets) {
            if (!target.node.properties) continue;
            for (const prop of target.node.properties) {
              if (prop.kind === k.PropertyAssignment && getPropertyNameText(prop.name, k) === keyNode.text) {
                checkStyleExpr(prop.initializer, target.scope, visited, isUiComponent);
              } else if (prop.kind === k.ShorthandPropertyAssignment && getPropertyNameText(prop.name, k) === keyNode.text) {
                checkStyleExpr(prop.name, target.scope, visited, isUiComponent);
              }
            }
          }
        }
        return;
      }

      if (node.kind === k.CallExpression) {
        const memoReturns = extractUseMemoBody(node);
        if (memoReturns.length > 0) {
          for (const ret of memoReturns) checkStyleExpr(ret, nodeScopes.get(ret)!, visited, isUiComponent);
          return;
        }
      }

      const targetIdent =
        node.kind === k.Identifier
          ? node
          : node.kind === k.CallExpression
            ? unwrapExpr(node.expression, k)
            : undefined;
      if (targetIdent?.kind === k.Identifier && targetIdent.text) {
        for (const entry of lookupBindings(scope, targetIdent.text) ?? []) {
          if (entry.expr && !visited.has(entry)) {
            visited.add(entry);
            checkStyleExpr(entry.expr, entry.scope, visited, isUiComponent);
          }
        }
      }
    };

    const resolveCanonicalUiTag = (tagNode: AstNode | undefined): string[] | null => {
      if (!tagNode) return null;
      const chain = resolveJsxTagChain(tagNode, k);
      if (!chain) return null;
      const rootName = chain[0]!;
      if (uiNamespaces.has(rootName) && chain.length >= 2) {
        return chain.slice(1);
      }
      const direct = uiComponents.get(rootName);
      if (direct) {
        return [direct.exportedName, ...chain.slice(1)];
      }
      return null;
    };

    const resolveUiComponent = (
      tagNode: AstNode | undefined,
    ): { displayName: string; exportedName: string; isSkeleton: boolean } | null => {
      if (!tagNode) return null;
      const chain = resolveJsxTagChain(tagNode, k);
      if (!chain) return null;
      const rootName = chain[0]!;
      if (uiNamespaces.has(rootName) && chain.length >= 2) {
        const exportedName = chain.length === 2 ? chain[1]! : chain[chain.length - 1]!;
        return {
          displayName: chain.join('.'),
          exportedName,
          isSkeleton: chain.length === 2 && chain[1] === 'Skeleton',
        };
      }
      const direct = uiComponents.get(rootName);
      if (direct) {
        return {
          displayName: chain.join('.'),
          exportedName: direct.exportedName,
          isSkeleton: chain.length === 1 && direct.exportedName === 'Skeleton',
        };
      }
      return null;
    };

    const collectObjectPropFragments = (
      objExpr: AstNode,
      objScope: LexicalScope,
      propKey: string | undefined,
      visited: Set<AstNode | BindingEntry>,
      acc: Array<{ text: string; line: number }>,
      seenTargets: Set<AstNode> = new Set(),
    ) => {
      for (const target of collectStyleTargets(objExpr, objScope, new Set())) {
        if (seenTargets.has(target.node) || !target.node.properties) continue;
        seenTargets.add(target.node);
        for (const prop of target.node.properties) {
          if (prop.kind === k.SpreadAssignment && prop.expression) {
            collectObjectPropFragments(prop.expression, target.scope, propKey, visited, acc, seenTargets);
            continue;
          }
          if (propKey !== undefined && getPropertyNameText(prop.name, k) !== propKey) continue;
          if (prop.kind === k.PropertyAssignment) {
            collectClassFragments(prop.initializer, target.scope, visited, false, acc);
          } else if (prop.kind === k.ShorthandPropertyAssignment) {
            collectClassFragments(prop.name, target.scope, visited, false, acc);
          }
        }
      }
    };

    const collectClassFragments = (
      rawNode: AstNode | undefined,
      scope: LexicalScope,
      visited: Set<AstNode | BindingEntry>,
      inClassHelper: boolean,
      acc: Array<{ text: string; line: number }>,
    ) => {
      const node = unwrapExpr(rawNode, k);
      if (!node || visited.has(node)) return;
      visited.add(node);

      if (
        node.kind === k.StringLiteral ||
        node.kind === k.NoSubstitutionTemplateLiteral
      ) {
        if (node.text) {
          acc.push({ text: node.text, line: nodeLine(sourceFile, node) });
        }
        return;
      }

      if (node.kind === k.TemplateExpression) {
        if (node.head?.text) {
          acc.push({ text: node.head.text, line: nodeLine(sourceFile, node.head) });
        }
        for (const span of node.templateSpans ?? []) {
          collectClassFragments(span.expression, scope, visited, false, acc);
          if (span.literal?.text) {
            acc.push({ text: span.literal.text, line: nodeLine(sourceFile, span.literal) });
          }
        }
        return;
      }

      if (node.kind === k.ConditionalExpression) {
        collectClassFragments(node.whenTrue, scope, visited, inClassHelper, acc);
        collectClassFragments(node.whenFalse, scope, visited, inClassHelper, acc);
        return;
      }

      if (node.kind === k.BinaryExpression) {
        const op = node.operatorToken?.kind;
        if (op === k.AmpersandAmpersandToken) {
          collectClassFragments(node.right, scope, visited, inClassHelper, acc);
        } else if (op === k.BarBarToken || op === k.QuestionQuestionToken || op === k.PlusToken) {
          collectClassFragments(node.left, scope, visited, inClassHelper, acc);
          collectClassFragments(node.right, scope, visited, inClassHelper, acc);
        }
        return;
      }

      if (node.kind === k.ArrayLiteralExpression && node.elements) {
        for (const el of node.elements) {
          collectClassFragments(el, scope, visited, inClassHelper, acc);
        }
        return;
      }

      if (node.kind === k.ObjectLiteralExpression && node.properties) {
        if (inClassHelper) {
          for (const prop of node.properties) {
            if (prop.kind === k.PropertyAssignment || prop.kind === k.ShorthandPropertyAssignment) {
              if (prop.name?.kind === k.ComputedPropertyName) {
                collectClassFragments(prop.name.expression, scope, visited, false, acc);
              } else {
                const key = getPropertyNameText(prop.name, k);
                if (key) {
                  acc.push({ text: key, line: nodeLine(sourceFile, prop.name!) });
                }
              }
            } else if (prop.kind === k.SpreadAssignment) {
              collectClassFragments(prop.expression, scope, visited, true, acc);
            }
          }
        }
        return;
      }

      if (node.kind === k.PropertyAccessExpression && node.expression && node.name?.kind === k.Identifier) {
        collectObjectPropFragments(node.expression, scope, node.name.text, visited, acc);
        return;
      }

      if (node.kind === k.ElementAccessExpression && node.expression) {
        const keyNode = unwrapExpr(node.argumentExpression, k);
        const staticKey =
          keyNode &&
          (keyNode.kind === k.StringLiteral || keyNode.kind === k.NoSubstitutionTemplateLiteral)
            ? keyNode.text
            : undefined;
        collectObjectPropFragments(node.expression, scope, staticKey, visited, acc);
        return;
      }

      if (node.kind === k.CallExpression) {
        const callee = unwrapExpr(node.expression, k);
        if (callee?.kind === k.Identifier && callee.text && CLASS_HELPER_CALLS.has(callee.text)) {
          for (const arg of node.arguments ?? []) {
            collectClassFragments(arg, scope, visited, true, acc);
          }
          return;
        }
        if (callee?.kind === k.PropertyAccessExpression && callee.name?.kind === k.Identifier && callee.name.text) {
          const receiver = unwrapExpr(callee.expression, k);
          if (
            receiver?.kind === k.Identifier &&
            receiver.text &&
            uiNamespaces.has(receiver.text) &&
            CLASS_HELPER_CALLS.has(callee.name.text)
          ) {
            for (const arg of node.arguments ?? []) {
              collectClassFragments(arg, scope, visited, true, acc);
            }
            return;
          }
          if (callee.name.text === 'join' || callee.name.text === 'filter') {
            collectClassFragments(callee.expression, scope, visited, false, acc);
            return;
          }
        }
        const memoReturns = extractUseMemoBody(node);
        if (memoReturns.length > 0) {
          for (const ret of memoReturns) {
            collectClassFragments(ret, nodeScopes.get(ret)!, visited, inClassHelper, acc);
          }
          return;
        }
        if (callee?.kind === k.Identifier && callee.text) {
          for (const entry of lookupBindings(scope, callee.text) ?? []) {
            if (entry.expr && !visited.has(entry)) {
              visited.add(entry);
              collectClassFragments(entry.expr, entry.scope, visited, false, acc);
            }
          }
        }
        return;
      }

      if (node.kind === k.Identifier && node.text) {
        for (const entry of lookupBindings(scope, node.text) ?? []) {
          if (entry.expr && !visited.has(entry)) {
            visited.add(entry);
            collectClassFragments(entry.expr, entry.scope, visited, inClassHelper, acc);
          }
        }
      }
    };

    const checkUiComponentClassName = (node: AstNode) => {
      if (isUiLibraryInternal || (uiComponents.size === 0 && uiNamespaces.size === 0) || !node.tagName) return;
      const target = resolveUiComponent(node.tagName);
      if (!target) return;
      const props = node.attributes?.properties;
      if (!props) return;
      for (const attr of props) {
        const fragments: Array<{ text: string; line: number }> = [];
        if (
          attr.kind === k.JsxAttribute &&
          attr.name?.kind === k.Identifier &&
          attr.name.text === 'className' &&
          attr.initializer
        ) {
          const init =
            attr.initializer.kind === k.JsxExpression
              ? attr.initializer.expression
              : attr.initializer;
          collectClassFragments(
            init,
            nodeScopes.get(attr)!,
            new Set(),
            false,
            fragments,
          );
        } else if (attr.kind === k.JsxSpreadAttribute && attr.expression) {
          collectObjectPropFragments(
            attr.expression,
            nodeScopes.get(attr)!,
            'className',
            new Set(),
            fragments,
          );
        }
        for (const frag of fragments) {
          const lines = frag.text.split('\n');
          for (let li = 0; li < lines.length; li += 1) {
            for (const tok of lines[li]!.split(/\s+/)) {
              const reason = classifyDisallowedUiOverride(tok, target.isSkeleton);
              if (reason) {
                out.push({
                  file,
                  line: frag.line + li,
                  rule: 'tsx-ui-component-override',
                  message: `visual className override "${tok}" (${reason}) is forbidden on @aerial/ui component <${target.displayName}> (use component props or a plain semantic HTML element)`,
                });
              }
            }
          }
        }
      }
    };

    const getJsxAttr = (node: AstNode, attrName: string): AstNode | undefined => {
      const props = node.attributes?.properties;
      if (!props) return undefined;
      for (const attr of props) {
        if (
          attr.kind === k.JsxAttribute &&
          attr.name?.kind === k.Identifier &&
          attr.name.text === attrName
        ) {
          return attr;
        }
      }
      return undefined;
    };

    const getStaticStringAttr = (attr: AstNode | undefined): string | undefined => {
      if (!attr?.initializer) return undefined;
      const valNode =
        attr.initializer.kind === k.JsxExpression
          ? unwrapExpr(attr.initializer.expression, k)
          : attr.initializer;
      if (
        valNode &&
        (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) &&
        typeof valNode.text === 'string'
      ) {
        return valNode.text;
      }
      return undefined;
    };

    const getStaticNumericAttr = (attr: AstNode | undefined): number | undefined => {
      if (!attr?.initializer) return undefined;
      const valNode =
        attr.initializer.kind === k.JsxExpression
          ? unwrapExpr(attr.initializer.expression, k)
          : attr.initializer;
      if (!valNode) return undefined;
      if (valNode.kind === k.NumericLiteral && typeof valNode.text === 'string') {
        const num = Number(valNode.text);
        return Number.isFinite(num) && num > 0 ? num : undefined;
      }
      if (
        (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) &&
        typeof valNode.text === 'string'
      ) {
        return parseSvgNumericAttrValue(valNode.text);
      }
      return undefined;
    };

    const collectObjectPropBranches = (
      objExpr: AstNode,
      objScope: LexicalScope,
      propKey: string | undefined,
      visited: Set<AstNode | BindingEntry>,
      seenTargets: Set<AstNode> = new Set(),
    ): string[][] => {
      const outBranches: string[][] = [];
      for (const target of collectStyleTargets(objExpr, objScope, new Set())) {
        if (seenTargets.has(target.node) || !target.node.properties) continue;
        seenTargets.add(target.node);
        for (const prop of target.node.properties) {
          if (prop.kind === k.SpreadAssignment && prop.expression) {
            outBranches.push(
              ...collectObjectPropBranches(
                prop.expression,
                target.scope,
                propKey,
                visited,
                seenTargets,
              ),
            );
            continue;
          }
          if (propKey !== undefined && getPropertyNameText(prop.name, k) !== propKey) continue;
          if (prop.kind === k.PropertyAssignment) {
            outBranches.push(
              ...collectClassBranches(prop.initializer, target.scope, visited, false),
            );
          } else if (prop.kind === k.ShorthandPropertyAssignment) {
            outBranches.push(
              ...collectClassBranches(prop.name, target.scope, visited, false),
            );
          }
        }
      }
      return outBranches;
    };

    const collectClassBranches = (
      rawNode: AstNode | undefined,
      scope: LexicalScope,
      visited: Set<AstNode | BindingEntry>,
      inClassHelper: boolean,
    ): string[][] => {
      const cur = unwrapExpr(rawNode, k);
      if (!cur || visited.has(cur)) return [];
      visited.add(cur);
      try {
        if (cur.kind === k.StringLiteral || cur.kind === k.NoSubstitutionTemplateLiteral) {
          return [splitClassTokens(cur.text)];
        }
        if (cur.kind === k.TemplateExpression) {
          let acc = [splitClassTokens(cur.head?.text)];
          for (const span of cur.templateSpans ?? []) {
            acc = combineClassBranches(
              acc,
              collectClassBranches(span.expression, scope, visited, false),
            );
            acc = combineClassBranches(acc, [splitClassTokens(span.literal?.text)]);
          }
          return acc;
        }
        if (cur.kind === k.ConditionalExpression) {
          return [
            ...collectClassBranches(cur.whenTrue, scope, visited, inClassHelper),
            ...collectClassBranches(cur.whenFalse, scope, visited, inClassHelper),
          ];
        }
        if (cur.kind === k.BinaryExpression) {
          const op = cur.operatorToken?.kind;
          if (op === k.AmpersandAmpersandToken) {
            return [[], ...collectClassBranches(cur.right, scope, visited, inClassHelper)];
          }
          if (op === k.BarBarToken || op === k.QuestionQuestionToken) {
            return [
              ...collectClassBranches(cur.left, scope, visited, inClassHelper),
              ...collectClassBranches(cur.right, scope, visited, inClassHelper),
            ];
          }
          if (op === k.PlusToken) {
            return combineClassBranches(
              collectClassBranches(cur.left, scope, visited, inClassHelper),
              collectClassBranches(cur.right, scope, visited, inClassHelper),
            );
          }
          return [];
        }
        if (cur.kind === k.ArrayLiteralExpression && cur.elements) {
          let acc: string[][] = [[]];
          for (const el of cur.elements) {
            acc = combineClassBranches(
              acc,
              collectClassBranches(el, scope, visited, inClassHelper),
            );
          }
          return acc;
        }
        if (cur.kind === k.ObjectLiteralExpression && cur.properties) {
          if (!inClassHelper) return [];
          let acc: string[][] = [[]];
          for (const prop of cur.properties) {
            if (prop.kind === k.PropertyAssignment || prop.kind === k.ShorthandPropertyAssignment) {
              if (prop.name?.kind === k.ComputedPropertyName) {
                const keyBranches = collectClassBranches(
                  prop.name.expression,
                  scope,
                  visited,
                  false,
                );
                if (keyBranches.length > 0) {
                  acc = combineClassBranches(acc, [[], ...keyBranches]);
                }
              } else {
                const key = getPropertyNameText(prop.name, k);
                if (key) {
                  acc = combineClassBranches(acc, [[], splitClassTokens(key)]);
                }
              }
            } else if (prop.kind === k.SpreadAssignment) {
              acc = combineClassBranches(
                acc,
                collectClassBranches(prop.expression, scope, visited, true),
              );
            }
          }
          return acc;
        }
        if (
          cur.kind === k.PropertyAccessExpression &&
          cur.expression &&
          cur.name?.kind === k.Identifier
        ) {
          return collectObjectPropBranches(cur.expression, scope, cur.name.text, visited);
        }
        if (cur.kind === k.ElementAccessExpression && cur.expression) {
          const keyNode = unwrapExpr(cur.argumentExpression, k);
          const staticKey =
            keyNode &&
            (keyNode.kind === k.StringLiteral ||
              keyNode.kind === k.NoSubstitutionTemplateLiteral)
              ? keyNode.text
              : undefined;
          return collectObjectPropBranches(cur.expression, scope, staticKey, visited);
        }
        if (cur.kind === k.CallExpression) {
          const callee = unwrapExpr(cur.expression, k);
          if (callee?.kind === k.Identifier && callee.text && CLASS_HELPER_CALLS.has(callee.text)) {
            let acc: string[][] = [[]];
            for (const arg of cur.arguments ?? []) {
              acc = combineClassBranches(acc, collectClassBranches(arg, scope, visited, true));
            }
            return acc;
          }
          if (
            callee?.kind === k.PropertyAccessExpression &&
            callee.name?.kind === k.Identifier &&
            callee.name.text
          ) {
            const receiver = unwrapExpr(callee.expression, k);
            if (
              receiver?.kind === k.Identifier &&
              receiver.text &&
              uiNamespaces.has(receiver.text) &&
              CLASS_HELPER_CALLS.has(callee.name.text)
            ) {
              let acc: string[][] = [[]];
              for (const arg of cur.arguments ?? []) {
                acc = combineClassBranches(
                  acc,
                  collectClassBranches(arg, scope, visited, true),
                );
              }
              return acc;
            }
            if (callee.name.text === 'join' || callee.name.text === 'filter') {
              return collectClassBranches(callee.expression, scope, visited, false);
            }
          }
          const memoReturns = extractUseMemoBody(cur);
          if (memoReturns.length > 0) {
            return memoReturns.flatMap((ret) =>
              collectClassBranches(ret, nodeScopes.get(ret)!, visited, inClassHelper),
            );
          }
          if (callee?.kind === k.Identifier && callee.text) {
            const outBranches: string[][] = [];
            for (const entry of lookupBindings(scope, callee.text) ?? []) {
              if (entry.expr && !visited.has(entry)) {
                visited.add(entry);
                try {
                  outBranches.push(
                    ...collectClassBranches(entry.expr, entry.scope, visited, false),
                  );
                } finally {
                  visited.delete(entry);
                }
              }
            }
            return outBranches;
          }
          return [];
        }
        if (cur.kind === k.Identifier && cur.text) {
          const outBranches: string[][] = [];
          for (const entry of lookupBindings(scope, cur.text) ?? []) {
            if (entry.expr && !visited.has(entry)) {
              visited.add(entry);
              try {
                outBranches.push(
                  ...collectClassBranches(entry.expr, entry.scope, visited, inClassHelper),
                );
              } finally {
                visited.delete(entry);
              }
            }
          }
          return outBranches;
        }
        return [];
      } finally {
        visited.delete(cur);
      }
    };

    const getElementClassBranches = (node: AstNode): string[][] => {
      const classAttr = getJsxAttr(node, 'className');
      if (!classAttr?.initializer) return [];
      const init =
        classAttr.initializer.kind === k.JsxExpression
          ? classAttr.initializer.expression
          : classAttr.initializer;
      return collectClassBranches(init, nodeScopes.get(classAttr)!, new Set(), false);
    };

    const OPAQUE_BACKDROP_BG_CLASSES = new Set(['bg-surface', 'bg-canvas']);

    const checkMotionReduce = (node: AstNode, branches: string[][]) => {
      if (branches.length === 0) return;
      for (const tokens of branches) {
        const motionTok = findUnprotectedMotionToken(tokens);
        if (motionTok) {
          out.push({
            file,
            line: nodeLine(sourceFile, node),
            rule: 'tsx-missing-motion-reduce',
            message: `motion utility "${motionTok}" is missing a motion-reduce: or motion-ready: guard (add motion-reduce:transition-none / motion-reduce:animate-none or gate with motion-ready:)`,
          });
          return;
        }
      }
    };

    const checkTrackedUppercaseEyebrow = (
      node: AstNode,
      uiTarget: { displayName: string; exportedName: string; isSkeleton: boolean } | null,
      branches: string[][],
    ) => {
      if (isUiLibraryInternal) return;
      if (uiTarget?.exportedName === 'Text') {
        const uppercaseAttr = getJsxAttr(node, 'uppercase');
        if (uppercaseAttr) {
          const valNode =
            uppercaseAttr.initializer?.kind === k.JsxExpression
              ? unwrapExpr(uppercaseAttr.initializer.expression, k)
              : undefined;
          const isExplicitlyFalse =
            valNode &&
            (valNode.kind === k.FalseKeyword ||
              valNode.kind === k.NullKeyword ||
              (valNode.kind === k.Identifier && valNode.text === 'undefined'));
          if (!isExplicitlyFalse) {
            out.push({
              file,
              line: nodeLine(sourceFile, uppercaseAttr),
              rule: 'tsx-tracked-uppercase-eyebrow',
              message: `<${uiTarget.displayName} uppercase> is forbidden (use sentence-case labels instead of tracked ALL-CAPS eyebrows)`,
            });
            return;
          }
        }
      }
      if (branches.length === 0) return;
      const line = nodeLine(sourceFile, node);
      for (const tokens of branches) {
        let hasUppercase = false;
        let trackingTok: string | undefined;
        for (const tok of tokens) {
          const { variants, base } = splitTailwindVariants(tok);
          if (isInteractiveStateOrPseudoVariant(variants)) continue;
          if (base === 'uppercase') {
            hasUppercase = true;
          } else if (!trackingTok && TRACKING_UTILITY_RE.test(base)) {
            trackingTok = tok;
          }
        }
        if (hasUppercase && trackingTok) {
          out.push({
            file,
            line,
            rule: 'tsx-tracked-uppercase-eyebrow',
            message: `combining "uppercase" with "${trackingTok}" creates a tracked ALL-CAPS eyebrow (use sentence-case labels instead)`,
          });
          return;
        }
      }
    };

    const isCodeContainerElement = (
      tagNode: AstNode | undefined,
      uiTarget: { exportedName: string } | null,
    ): boolean => {
      if (uiTarget && CODE_CONTAINER_COMPONENTS.has(uiTarget.exportedName)) return true;
      if (tagNode?.kind === k.Identifier && tagNode.text) {
        return (
          CODE_CONTAINER_COMPONENTS.has(tagNode.text) ||
          CODE_CONTAINER_HTML_TAGS.has(tagNode.text)
        );
      }
      return false;
    };

    const checkAsciiEllipsis = (text: string, line: number, context: string) => {
      if (!text.includes('...')) return;
      out.push({
        file,
        line,
        rule: 'tsx-ascii-ellipsis',
        message: `ASCII ellipsis "..." in ${context} should use the typographic ellipsis "…"`,
      });
    };

    const checkUiCopyExpr = (rawNode: AstNode | undefined, attrName: string) => {
      const node = unwrapExpr(rawNode, k);
      if (!node) return;
      if (node.kind === k.StringLiteral || node.kind === k.NoSubstitutionTemplateLiteral) {
        if (node.text) {
          checkAsciiEllipsis(node.text, nodeLine(sourceFile, node), `attribute "${attrName}"`);
        }
        return;
      }
      if (node.kind === k.TemplateExpression) {
        if (node.head?.text) {
          checkAsciiEllipsis(
            node.head.text,
            nodeLine(sourceFile, node.head),
            `attribute "${attrName}"`,
          );
        }
        for (const span of node.templateSpans ?? []) {
          if (span.literal?.text) {
            checkAsciiEllipsis(
              span.literal.text,
              nodeLine(sourceFile, span.literal),
              `attribute "${attrName}"`,
            );
          }
        }
        return;
      }
      if (node.kind === k.ConditionalExpression) {
        checkUiCopyExpr(node.whenTrue, attrName);
        checkUiCopyExpr(node.whenFalse, attrName);
        return;
      }
      if (node.kind === k.BinaryExpression) {
        const op = node.operatorToken?.kind;
        if (
          op === k.BarBarToken ||
          op === k.QuestionQuestionToken ||
          op === k.PlusToken ||
          op === k.AmpersandAmpersandToken
        ) {
          if (op !== k.AmpersandAmpersandToken) {
            checkUiCopyExpr(node.left, attrName);
          }
          checkUiCopyExpr(node.right, attrName);
        }
      }
    };

    const checkCardInteractiveSemantics = (node: AstNode) => {
      if (isUiLibraryInternal) return;
      const uiTarget = resolveUiComponent(node.tagName);
      if (uiTarget?.exportedName !== 'Card') return;
      const interactiveAttr = getJsxAttr(node, 'interactive');
      const hasOnClick = Boolean(getJsxAttr(node, 'onClick'));
      const hasRender = Boolean(getJsxAttr(node, 'render'));
      const line = nodeLine(sourceFile, node);
      if (hasOnClick && !hasRender) {
        out.push({
          file,
          line,
          rule: 'tsx-card-interactive-semantics',
          message: `<${uiTarget.displayName} onClick={...}> requires a semantic render prop (e.g. render={<button type="button" />}) instead of a clickable <div>`,
        });
        return;
      }
      if (!interactiveAttr) return;
      const interactiveExpr =
        interactiveAttr.initializer?.kind === k.JsxExpression
          ? unwrapExpr(interactiveAttr.initializer.expression, k)
          : undefined;
      if (interactiveExpr?.kind === k.FalseKeyword) return;
      if (!hasOnClick && !hasRender) {
        out.push({
          file,
          line,
          rule: 'tsx-card-interactive-semantics',
          message: `<${uiTarget.displayName} interactive> requires onClick or a semantic render prop (e.g. render={<button type="button" />})`,
        });
      }
    };

    const checkOpaqueBackdropBlur = (node: AstNode, branches: string[][]) => {
      if (isUiLibraryInternal || branches.length === 0) return;
      for (const tokens of branches) {
        let backdropTok: string | undefined;
        let opaqueBgTok: string | undefined;
        for (const tok of tokens) {
          const { variants, base } = splitTailwindVariants(tok);
          if (isInteractiveStateOrPseudoVariant(variants)) continue;
          if (
            !backdropTok &&
            (base === 'backdrop-blur' ||
              (base.startsWith('backdrop-blur-') && base !== 'backdrop-blur-none') ||
              base.startsWith('backdrop-saturate-'))
          ) {
            backdropTok = tok;
          }
          if (!opaqueBgTok && OPAQUE_BACKDROP_BG_CLASSES.has(base)) {
            opaqueBgTok = tok;
          }
        }
        if (backdropTok && opaqueBgTok) {
          out.push({
            file,
            line: nodeLine(sourceFile, node),
            rule: 'tsx-opaque-backdrop-blur',
            message: `"${backdropTok}" paired with opaque "${opaqueBgTok}" has no visible glass effect outside @azylman/aerial-ui (remove backdrop-blur/backdrop-saturate or use an @azylman/aerial-ui glass primitive)`,
          });
          return;
        }
      }
    };

    const checkRawIconSvg = (node: AstNode, elementBranches: string[][]) => {
      if (!checkRawIconSvgHere) return;
      if (node.tagName?.kind !== k.Identifier || node.tagName.text !== 'svg') return;
      const line = nodeLine(sourceFile, node);
      const viewBoxRaw = getStaticStringAttr(getJsxAttr(node, 'viewBox'));
      const vb = parseSvgViewBoxSize(viewBoxRaw);
      const w = getStaticNumericAttr(getJsxAttr(node, 'width'));
      const h = getStaticNumericAttr(getJsxAttr(node, 'height'));
      const isSmallViewBox = vb !== null && vb.width <= 32 && vb.height <= 32;
      const isSmallDim = (w !== undefined && w <= 32) || (h !== undefined && h <= 32);
      let classIconReason: string | null = null;
      if (!isSmallViewBox && !isSmallDim) {
        for (const tokens of elementBranches) {
          classIconReason = evaluateSvgClassIconSize(tokens);
          if (classIconReason) break;
        }
      }
      if (isSmallViewBox || isSmallDim || classIconReason) {
        const reason = isSmallViewBox
          ? `viewBox="${viewBoxRaw}"`
          : isSmallDim
            ? w !== undefined && w <= 32
              ? `width=${w}`
              : `height=${h}`
            : classIconReason!;
        out.push({
          file,
          line,
          rule: 'tsx-raw-icon-svg',
          message: `inline icon <svg> (${reason}) is forbidden in strictPrimitives mode (use <Icon name="..." /> from @azylman/aerial-ui or a static .svg <img> asset for brand logos)`,
        });
      }
    };

    const isComponentInitializer = (
      rawInit: AstNode | undefined,
      inModuleScope: boolean,
    ): boolean => {
      const init = unwrapExpr(rawInit, k);
      if (!init) return false;
      if (init.kind === k.ArrowFunction || init.kind === k.FunctionExpression) return true;
      if (inModuleScope && init.kind === k.ObjectLiteralExpression) return true;
      if (init.kind === k.CallExpression) {
        const callee = unwrapExpr(init.expression, k);
        if (callee?.kind === k.Identifier && (callee.text === 'memo' || callee.text === 'forwardRef')) {
          return true;
        }
        if (
          callee?.kind === k.PropertyAccessExpression &&
          callee.name?.kind === k.Identifier &&
          (callee.name.text === 'memo' || callee.name.text === 'forwardRef')
        ) {
          return true;
        }
      }
      return false;
    };

    const checkStrictPrimitives = (node: AstNode, elementBranches: string[][]) => {
      if (!strictPrimitives || isUiLibraryInternal) return;
      const roleVal = getStaticStringAttr(getJsxAttr(node, 'role'))?.trim().toLowerCase();
      const line = nodeLine(sourceFile, node);

      // 0. <Card role="alert|status"> fake banner
      const uiTarget = resolveUiComponent(node.tagName);
      if (uiTarget?.exportedName === 'Card' && (roleVal === 'alert' || roleVal === 'status')) {
        out.push({
          file,
          line,
          rule: 'tsx-raw-surface-primitive',
          message: `<${uiTarget.displayName} role="${roleVal}"> is forbidden in strictPrimitives mode (use <Banner role="${roleVal}"> from @azylman/aerial-ui)`,
        });
      }

      if (node.tagName?.kind !== k.Identifier || !node.tagName.text) return;
      const htmlTag = node.tagName.text;
      if (!/^[a-z]/.test(htmlTag)) return;

      // 0b. tsx-raw-heading (raw <h1>-<h6> and typography-styled <p>/<span> outside prose/markdown renderers)
      if (!isProseRendererFile) {
        if (HEADING_ELEMENTS.has(htmlTag)) {
          out.push({
            file,
            line,
            rule: 'tsx-raw-heading',
            message: `raw <${htmlTag}> element is forbidden in strictPrimitives mode (use <Heading level={${htmlTag[1]}}> from @azylman/aerial-ui)`,
          });
        } else if ((htmlTag === 'p' || htmlTag === 'span') && elementBranches.length > 0) {
          let flaggedTok: string | undefined;
          for (const tokens of elementBranches) {
            for (const tok of tokens) {
              const { variants, base } = splitTailwindVariants(tok);
              if (isInteractiveStateOrPseudoVariant(variants)) continue;
              if (RAW_TEXT_TYPOGRAPHY_RE.test(base)) {
                flaggedTok = tok;
                break;
              }
            }
            if (flaggedTok) break;
          }
          if (flaggedTok) {
            out.push({
              file,
              line,
              rule: 'tsx-raw-heading',
              message: `raw <${htmlTag}> with typography utility "${flaggedTok}" is forbidden in strictPrimitives mode (use <Text as="${htmlTag}"> from @azylman/aerial-ui)`,
            });
          }
        }
      }

      // 1. tsx-raw-html-control (strict intrinsic-element allowlist)
      if (htmlTag === 'input') {
        const inputType = getStaticStringAttr(getJsxAttr(node, 'type'))?.trim().toLowerCase();
        if (inputType !== 'hidden') {
          out.push({
            file,
            line,
            rule: 'tsx-raw-html-control',
            message: `raw <input${inputType ? ` type="${inputType}"` : ''}> is forbidden in strictPrimitives mode (${DISALLOWED_ELEMENT_SUGGESTIONS.input})`,
          });
        }
      } else if (!ALLOWED_INTRINSIC_ELEMENTS.has(htmlTag)) {
        const isRenderRootExempt =
          (htmlTag === 'button' || htmlTag === 'a') && uiRenderRootNodes.has(node);
        if (!isRenderRootExempt) {
          const suggestion =
            DISALLOWED_ELEMENT_SUGGESTIONS[htmlTag] ??
            'use an @azylman/aerial-ui primitive or an allowlisted semantic element';
          out.push({
            file,
            line,
            rule: 'tsx-raw-html-control',
            message: `raw <${htmlTag}> is forbidden in strictPrimitives mode (${suggestion})`,
          });
        }
      }

      const ariaModalVal = getStaticStringAttr(getJsxAttr(node, 'aria-modal'))?.trim().toLowerCase();
      const isDialogRoleOrModal = roleVal === 'dialog' || roleVal === 'alertdialog' || ariaModalVal === 'true';

      // 2. tsx-interactive-non-button (targets <div> and <span> only; native <svg>/<g>/<canvas>/<video> untouched)
      if (htmlTag === 'div' || htmlTag === 'span') {
        const hasOnClick = Boolean(getJsxAttr(node, 'onClick'));
        if (hasOnClick || roleVal === 'button') {
          const trigger =
            hasOnClick && roleVal === 'button'
              ? 'onClick and role="button"'
              : hasOnClick
                ? 'onClick'
                : 'role="button"';
          out.push({
            file,
            line,
            rule: 'tsx-interactive-non-button',
            message: `<${htmlTag}> with ${trigger} is forbidden in strictPrimitives mode (use <Button>, <Button iconOnly>, <Toggle>, or <Card interactive render={<button type="button" />}> from @aerial/ui)`,
          });
        }
      }

      // 3. tsx-raw-aria-primitive
      if (roleVal && Object.hasOwn(RAW_ARIA_ROLES, roleVal)) {
        out.push({
          file,
          line,
          rule: 'tsx-raw-aria-primitive',
          message: `hand-rolled role="${roleVal}" on <${htmlTag}> is forbidden in strictPrimitives mode (${RAW_ARIA_ROLES[roleVal]})`,
        });
      }

      // 4. tsx-raw-surface-primitive, tsx-raw-spinner, tsx-raw-modal-overlay (every non-SVG intrinsic HTML element)
      if (!SVG_ELEMENTS.has(htmlTag) && elementBranches.length > 0) {
        let reportedSurface = false;
        let reportedSpinner = false;
        let reportedOverlay = false;
        for (const tokens of elementBranches) {
          if (!reportedSurface) {
            const message = evaluateSurfaceClassSet(htmlTag, tokens);
            if (message) {
              out.push({
                file,
                line,
                rule: 'tsx-raw-surface-primitive',
                message,
              });
              reportedSurface = true;
            }
          }
          if (!reportedSpinner) {
            const message = evaluateSpinnerClassSet(htmlTag, tokens);
            if (message) {
              out.push({
                file,
                line,
                rule: 'tsx-raw-spinner',
                message,
              });
              reportedSpinner = true;
            }
          }
          if (!reportedOverlay) {
            const message = evaluateModalOverlayClassSet(htmlTag, tokens, isDialogRoleOrModal);
            if (message) {
              out.push({
                file,
                line,
                rule: 'tsx-raw-modal-overlay',
                message,
              });
              reportedOverlay = true;
            }
          }
          if (reportedSurface && reportedSpinner && reportedOverlay) break;
        }
      }
    };

    const isOverlayTriggerComponent = (tagNode: AstNode | undefined): string | null => {
      if (!tagNode) return null;
      const chain = resolveJsxTagChain(tagNode, k);
      if (!chain) return null;
      if (chain.length === 2 && chain[1] === 'Trigger') {
        const direct = uiComponents.get(chain[0]!);
        if (direct && (direct.exportedName === 'Tooltip' || direct.exportedName === 'Popover')) {
          return `${direct.exportedName}.Trigger`;
        }
      } else if (
        chain.length === 3 &&
        uiNamespaces.has(chain[0]!) &&
        (chain[1] === 'Tooltip' || chain[1] === 'Popover') &&
        chain[2] === 'Trigger'
      ) {
        return chain.join('.');
      }
      return null;
    };

    const isAriaHiddenTruthy = (elNode: AstNode): boolean => {
      const attr = getJsxAttr(elNode, 'aria-hidden');
      if (!attr) return false;
      if (!attr.initializer) return true;
      const valNode =
        attr.initializer.kind === k.JsxExpression
          ? unwrapExpr(attr.initializer.expression, k)
          : attr.initializer;
      if (!valNode) return false;
      if (valNode.kind === k.FalseKeyword) return false;
      if (
        (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) &&
        valNode.text?.trim().toLowerCase() === 'false'
      ) {
        return false;
      }
      return true;
    };

    const isInteractiveElementNode = (elNode: AstNode): boolean => {
      if (elNode.tagName?.kind === k.Identifier && elNode.tagName.text) {
        if (INTERACTIVE_HTML_ELEMENTS.has(elNode.tagName.text)) return true;
      }
      const uiTarget = resolveUiComponent(elNode.tagName);
      if (uiTarget && INTERACTIVE_UI_COMPONENTS.has(uiTarget.exportedName)) return true;
      return false;
    };

    const isDatasetAccess = (node: AstNode | undefined): boolean => {
      if (!node) return false;
      if (node.kind === k.Identifier && node.text === 'dataset') return true;
      return (
        node.kind === k.PropertyAccessExpression &&
        node.name?.kind === k.Identifier &&
        node.name.text === 'dataset'
      );
    };

    const checkOverlayTriggerRender = (node: AstNode) => {
      if (isUiLibraryInternal) return;
      const triggerName = isOverlayTriggerComponent(node.tagName);
      if (!triggerName) return;
      const renderAttr = getJsxAttr(node, 'render');
      if (renderAttr?.initializer?.kind !== k.JsxExpression) return;
      const renderExpr = unwrapExpr(renderAttr.initializer.expression, k);
      const targetEl =
        renderExpr?.kind === k.JsxSelfClosingElement
          ? renderExpr
          : renderExpr?.kind === k.JsxElement
            ? renderExpr.openingElement
            : undefined;
      if (!targetEl) return;
      const targetUi = resolveUiComponent(targetEl.tagName);
      if (targetUi?.exportedName === 'StatusDot') {
        out.push({
          file,
          line: nodeLine(sourceFile, targetEl),
          rule: 'tsx-unfocusable-tooltip-trigger',
          message: `<${triggerName}> render={<${targetUi.displayName} />} is unfocusable (wrap in a focusable <button type="button"> or <Button>)`,
        });
        return;
      }
      if (!isInteractiveElementNode(targetEl) && isAriaHiddenTruthy(targetEl)) {
        out.push({
          file,
          line: nodeLine(sourceFile, targetEl),
          rule: 'tsx-unfocusable-tooltip-trigger',
          message: `<${triggerName}> render prop must not use an aria-hidden non-interactive element (wrap in a focusable <button type="button"> or <Button>)`,
        });
      }
    };

    const checkMaskIconDuplicate = (node: AstNode, uiTarget: { displayName: string; exportedName: string } | null) => {
      const isMaskIcon =
        uiTarget?.exportedName === 'MaskIcon' ||
        (isUiLibraryInternal && node.tagName?.kind === k.Identifier && node.tagName.text === 'MaskIcon');
      if (!isMaskIcon) return;
      const srcAttr = getJsxAttr(node, 'src');
      if (!srcAttr?.initializer) return;
      const valNode =
        srcAttr.initializer.kind === k.JsxExpression
          ? unwrapExpr(srcAttr.initializer.expression, k)
          : srcAttr.initializer;
      if (!valNode) return;
      let rawSrc: string | undefined;
      if (
        (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) &&
        valNode.text
      ) {
        rawSrc = valNode.text;
      } else if (valNode.kind === k.Identifier && valNode.text) {
        rawSrc = svgImportBindings.get(valNode.text);
      }
      if (!rawSrc) return;
      const dupIcon = matchDuplicateBuiltInIconName(rawSrc, builtInIconNames);
      if (dupIcon) {
        out.push({
          file,
          line: nodeLine(sourceFile, node),
          rule: 'tsx-duplicate-icon-svg',
          message: `<MaskIcon src="${rawSrc}" /> duplicates built-in <Icon name="${dupIcon}" /> (use <Icon name="${dupIcon}" /> from @azylman/aerial-ui instead)`,
        });
      }
    };

    const hasNonEmptyAttr = (node: AstNode, attrName: string): boolean => {
      const attr = getJsxAttr(node, attrName);
      if (!attr?.initializer) return false;
      const valNode =
        attr.initializer.kind === k.JsxExpression
          ? unwrapExpr(attr.initializer.expression, k)
          : attr.initializer;
      if (!valNode) return false;
      if (valNode.kind === k.StringLiteral || valNode.kind === k.NoSubstitutionTemplateLiteral) {
        return Boolean(valNode.text?.trim());
      }
      if (valNode.kind === k.Identifier && valNode.text === 'undefined') {
        return false;
      }
      return true;
    };

    const hasSpreadAttr = (node: AstNode): boolean =>
      Boolean(node.attributes?.properties?.some((attr) => attr.kind === k.JsxSpreadAttribute));

    const classifyIconOnlyExpr = (rawExpr: AstNode | undefined): 'whitespace' | 'icon' | 'other' => {
      const expr = unwrapExpr(rawExpr, k);
      if (!expr) return 'whitespace';
      if (
        expr.kind === k.NullKeyword ||
        expr.kind === k.FalseKeyword ||
        expr.kind === k.TrueKeyword ||
        (expr.kind === k.Identifier && expr.text === 'undefined')
      ) {
        return 'whitespace';
      }
      if (expr.kind === k.StringLiteral || expr.kind === k.NoSubstitutionTemplateLiteral) {
        return (expr.text ?? '').trim() === '' ? 'whitespace' : 'other';
      }
      if (
        expr.kind === k.JsxSelfClosingElement ||
        expr.kind === k.JsxElement ||
        expr.kind === k.JsxFragment
      ) {
        return classifyIconOnlyChild(expr);
      }
      if (expr.kind === k.ConditionalExpression) {
        const left = classifyIconOnlyExpr(expr.whenTrue);
        const right = classifyIconOnlyExpr(expr.whenFalse);
        if (left === 'other' || right === 'other') return 'other';
        return left === 'icon' || right === 'icon' ? 'icon' : 'whitespace';
      }
      if (expr.kind === k.BinaryExpression && expr.operatorToken?.kind === k.AmpersandAmpersandToken) {
        return classifyIconOnlyExpr(expr.right);
      }
      return 'other';
    };

    const classifyIconOnlyChild = (child: AstNode): 'whitespace' | 'icon' | 'other' => {
      if (child.kind === k.JsxText) {
        return (child.text ?? '').trim() === '' ? 'whitespace' : 'other';
      }
      const el =
        child.kind === k.JsxSelfClosingElement
          ? child
          : child.kind === k.JsxElement
            ? child.openingElement
            : undefined;
      if (el) {
        const chain = resolveCanonicalUiTag(el.tagName);
        if (chain && chain.length === 1 && (chain[0] === 'Icon' || chain[0] === 'Spinner')) {
          return 'icon';
        }
        return 'other';
      }
      if (child.kind === k.JsxFragment && child.children) {
        let sawIcon = false;
        for (const nested of child.children) {
          const kind = classifyIconOnlyChild(nested);
          if (kind === 'other') return 'other';
          if (kind === 'icon') sawIcon = true;
        }
        return sawIcon ? 'icon' : 'whitespace';
      }
      if (child.kind === k.JsxExpression) {
        if (!child.expression) return 'whitespace';
        return classifyIconOnlyExpr(child.expression);
      }
      return 'other';
    };

    const isIconOnlyChildren = (children: readonly AstNode[]): boolean => {
      let sawIcon = false;
      for (const child of children) {
        const kind = classifyIconOnlyChild(child);
        if (kind === 'other') return false;
        if (kind === 'icon') sawIcon = true;
      }
      return sawIcon;
    };

    const isLabelContainerElement = (tagNode: AstNode | undefined): boolean => {
      if (!tagNode) return false;
      if (tagNode.kind === k.Identifier && tagNode.text === 'label') return true;
      const chain = resolveCanonicalUiTag(tagNode);
      if (!chain) return false;
      return (
        (chain.length === 1 && chain[0] === 'Field') ||
        (chain.length === 2 && chain[0] === 'Field' && chain[1] === 'Root')
      );
    };

    const checkA11yElement = (
      node: AstNode,
      uiTarget: { displayName: string; exportedName: string; isSkeleton: boolean } | null,
      canonicalChain: string[] | null,
    ) => {
      if (isUiLibraryInternal) return;
      const line = nodeLine(sourceFile, node);

      // tsx-a11y-clickable-non-interactive
      if (node.tagName?.kind === k.Identifier && node.tagName.text) {
        const htmlTag = node.tagName.text;
        if (
          (htmlTag === 'div' || htmlTag === 'span' || htmlTag === 'li') &&
          getJsxAttr(node, 'onClick') &&
          !hasSpreadAttr(node)
        ) {
          const hasKeyboard = Boolean(getJsxAttr(node, 'onKeyDown') || getJsxAttr(node, 'onKeyUp'));
          const roleVal = getStaticStringAttr(getJsxAttr(node, 'role'))?.trim().toLowerCase();
          const hasInteractiveRole = Boolean(roleVal && INTERACTIVE_ROLES.has(roleVal));
          const hasTabIndex = Boolean(getJsxAttr(node, 'tabIndex'));
          if (!hasKeyboard || !hasInteractiveRole || !hasTabIndex) {
            out.push({
              file,
              line,
              rule: 'tsx-a11y-clickable-non-interactive',
              message: `<${htmlTag}> with onClick must include a keyboard handler (onKeyDown/onKeyUp), an interactive role, and tabIndex (or use <Button> / <Link>)`,
            });
          }
        }
      }

      if (!canonicalChain || !uiTarget) return;

      // tsx-a11y-input-label
      const inputName =
        canonicalChain.length === 1 && INPUT_LABEL_COMPONENTS.has(canonicalChain[0]!)
          ? canonicalChain[0]!
          : canonicalChain.length === 2 &&
              canonicalChain[0] === 'Select' &&
              canonicalChain[1] === 'Trigger'
            ? 'Select.Trigger'
            : null;
      if (
        inputName &&
        labelContainerDepth === 0 &&
        !hasNonEmptyAttr(node, 'aria-label') &&
        !hasNonEmptyAttr(node, 'aria-labelledby') &&
        !hasSpreadAttr(node)
      ) {
        out.push({
          file,
          line,
          rule: 'tsx-a11y-input-label',
          message: `<${inputName}> is missing an accessible label (add aria-label, aria-labelledby, or wrap in <Field.Root> / <label>)`,
        });
      }

      // tsx-a11y-toolbar-direct-button
      if (
        toolbarGroupDepth > 0 &&
        canonicalChain.length === 1 &&
        canonicalChain[0] === 'Button'
      ) {
        out.push({
          file,
          line,
          rule: 'tsx-a11y-toolbar-direct-button',
          message: `direct <${uiTarget.displayName}> inside <Toolbar.Group> breaks Base UI roving focus (use <Toolbar.Button> or render={<Button />})`,
        });
      }

      // tsx-a11y-modal-disabled
      if (
        canonicalChain.length === 2 &&
        (canonicalChain[0] === 'Drawer' || canonicalChain[0] === 'Dialog') &&
        canonicalChain[1] === 'Root'
      ) {
        const modalAttr = getJsxAttr(node, 'modal');
        if (modalAttr?.initializer?.kind === k.JsxExpression) {
          const modalExpr = unwrapExpr(modalAttr.initializer.expression, k);
          if (modalExpr?.kind === k.FalseKeyword) {
            out.push({
              file,
              line: nodeLine(sourceFile, modalAttr),
              rule: 'tsx-a11y-modal-disabled',
              message: `modal={false} on <${canonicalChain.join('.')}> disables modal focus trapping and background inertness`,
            });
          }
        }
        const disableDismissAttr = getJsxAttr(node, 'disablePointerDismissal');
        if (disableDismissAttr) {
          const expr =
            disableDismissAttr.initializer?.kind === k.JsxExpression
              ? unwrapExpr(disableDismissAttr.initializer.expression, k)
              : undefined;
          if (!disableDismissAttr.initializer || expr?.kind !== k.FalseKeyword) {
            out.push({
              file,
              line: nodeLine(sourceFile, disableDismissAttr),
              rule: 'tsx-a11y-modal-disabled',
              message: `disablePointerDismissal on <${canonicalChain.join('.')}> disables expected modal pointer dismissal`,
            });
          }
        }
      }
    };

    const walk = (node: AstNode) => {
      if (node.kind === k.JsxElement && node.openingElement && node.children) {
        const uiTarget = !isUiLibraryInternal
          ? resolveUiComponent(node.openingElement.tagName)
          : null;
        const canonicalChain = !isUiLibraryInternal
          ? resolveCanonicalUiTag(node.openingElement.tagName)
          : null;
        if (
          !isUiLibraryInternal &&
          canonicalChain &&
          canonicalChain.length === 1 &&
          ICON_ONLY_LABEL_COMPONENTS.has(canonicalChain[0]!) &&
          isIconOnlyChildren(node.children) &&
          !hasNonEmptyAttr(node.openingElement, 'aria-label') &&
          !hasNonEmptyAttr(node.openingElement, 'aria-labelledby') &&
          !hasSpreadAttr(node.openingElement)
        ) {
          out.push({
            file,
            line: nodeLine(sourceFile, node.openingElement),
            rule: 'tsx-a11y-icon-button-label',
            message: `icon-only <${uiTarget!.displayName}> must include aria-label or aria-labelledby`,
          });
        }

        const entersCodeContainer = isCodeContainerElement(
          node.openingElement.tagName,
          uiTarget,
        );
        const entersUnicodeIcon = Boolean(
          !isUiLibraryInternal &&
            uiTarget &&
            UNICODE_ICON_CONTAINER_COMPONENTS.has(uiTarget.exportedName),
        );
        const entersButton = !isUiLibraryInternal && uiTarget?.exportedName === 'Button';
        const entersLabelContainer =
          !isUiLibraryInternal && isLabelContainerElement(node.openingElement.tagName);
        const entersToolbarGroup = Boolean(
          !isUiLibraryInternal &&
            canonicalChain &&
            canonicalChain.length === 2 &&
            canonicalChain[0] === 'Toolbar' &&
            canonicalChain[1] === 'Group',
        );
        const entersCard = Boolean(
          !isUiLibraryInternal &&
            !isEllipsisTestFile &&
            canonicalChain &&
            canonicalChain.length === 1 &&
            canonicalChain[0] === 'Card',
        );
        const resetsToolbarGroup = Boolean(
          !isUiLibraryInternal &&
            canonicalChain &&
            canonicalChain.length === 2 &&
            (canonicalChain[0] === 'AlertDialog' ||
              canonicalChain[0] === 'Dialog' ||
              canonicalChain[0] === 'Drawer' ||
              canonicalChain[0] === 'Popover' ||
              canonicalChain[0] === 'Menu' ||
              canonicalChain[0] === 'Tooltip') &&
            canonicalChain[1] === 'Popup',
        );

        if (
          entersCodeContainer ||
          entersUnicodeIcon ||
          entersLabelContainer ||
          entersToolbarGroup ||
          entersCard ||
          resetsToolbarGroup
        ) {
          walk(node.openingElement);
          if (entersCodeContainer) codeContainerDepth += 1;
          if (entersUnicodeIcon) unicodeIconDepth += 1;
          if (entersButton) buttonDepth += 1;
          if (entersLabelContainer) labelContainerDepth += 1;
          if (entersToolbarGroup) toolbarGroupDepth += 1;
          if (entersCard) cardDepth += 1;
          const prevToolbarGroupDepth = toolbarGroupDepth;
          if (resetsToolbarGroup) toolbarGroupDepth = 0;
          for (const child of node.children) {
            walk(child);
          }
          toolbarGroupDepth = prevToolbarGroupDepth;
          if (entersCard) cardDepth -= 1;
          if (entersToolbarGroup) toolbarGroupDepth -= 1;
          if (entersLabelContainer) labelContainerDepth -= 1;
          if (entersButton) buttonDepth -= 1;
          if (entersUnicodeIcon) unicodeIconDepth -= 1;
          if (entersCodeContainer) codeContainerDepth -= 1;
          return;
        }
      }

      if (
        node.kind === k.JsxAttribute &&
        node.name?.kind === k.Identifier &&
        node.name.text === 'render' &&
        toolbarGroupDepth > 0
      ) {
        const prevToolbarGroupDepth = toolbarGroupDepth;
        toolbarGroupDepth = 0;
        session.forEachChild(node, walk);
        toolbarGroupDepth = prevToolbarGroupDepth;
        return;
      }

      if (!isUiLibraryInternal && !TEST_FIXTURE_FILE_RE.test(normFile)) {
        const shadowsImportedUiExport = (name: string): boolean =>
          AERIAL_UI_EXPORTED_COMPONENTS.has(name) &&
          (importedUiExports.has(name) || uiNamespaces.size > 0);
        if (
          node.kind === k.FunctionDeclaration &&
          node.name?.kind === k.Identifier &&
          node.name.text &&
          shadowsImportedUiExport(node.name.text)
        ) {
          out.push({
            file,
            line: nodeLine(sourceFile, node.name),
            rule: 'tsx-ui-symbol-shadow',
            message: `local component "${node.name.text}" shadows @azylman/aerial-ui export "${node.name.text}" (use the library primitive directly or rename the local wrapper)`,
          });
        } else if (
          node.kind === k.VariableDeclaration &&
          node.name?.kind === k.Identifier &&
          node.name.text &&
          shadowsImportedUiExport(node.name.text) &&
          isComponentInitializer(node.initializer, nodeScopes.get(node) === moduleScope)
        ) {
          out.push({
            file,
            line: nodeLine(sourceFile, node.name),
            rule: 'tsx-ui-symbol-shadow',
            message: `local component "${node.name.text}" shadows @azylman/aerial-ui export "${node.name.text}" (use the library primitive directly or rename the local wrapper)`,
          });
        }
      }

      if (node.kind === k.JsxOpeningElement || node.kind === k.JsxSelfClosingElement) {
        const uiTarget = !isUiLibraryInternal ? resolveUiComponent(node.tagName) : null;
        const canonicalChain = !isUiLibraryInternal ? resolveCanonicalUiTag(node.tagName) : null;
        checkA11yElement(node, uiTarget, canonicalChain);
        if (buttonDepth > 0 && uiTarget?.exportedName === 'Spinner') {
          out.push({
            file,
            line: nodeLine(sourceFile, node),
            rule: 'tsx-button-child-spinner',
            message: `rendering <${uiTarget.displayName}> inside <Button> is forbidden (use <Button loading> instead)`,
          });
        }
        if (
          cardDepth > 0 &&
          !isUiLibraryInternal &&
          !isEllipsisTestFile &&
          canonicalChain &&
          canonicalChain.length === 1 &&
          canonicalChain[0] === 'Card'
        ) {
          out.push({
            file,
            line: nodeLine(sourceFile, node),
            rule: 'tsx-nested-card',
            message: `nesting <${uiTarget!.displayName}> inside another <Card> is forbidden (flatten to a hairline divider or recessed/sunken container instead)`,
          });
        }
        checkMaskIconDuplicate(node, uiTarget);
        checkOverlayTriggerRender(node);
        const isIconElement =
          uiTarget?.exportedName === 'Icon' ||
          (isUiLibraryInternal && node.tagName?.kind === k.Identifier && node.tagName.text === 'Icon');
        if (isIconElement) {
          const strokeWidthAttr = getJsxAttr(node, 'strokeWidth');
          if (strokeWidthAttr) {
            out.push({
              file,
              line: nodeLine(sourceFile, strokeWidthAttr),
              rule: 'tsx-icon-strokewidth',
              message: 'explicit strokeWidth prop on <Icon> is forbidden (Icon enforces canonical 1.75 strokeWidth)',
            });
          }
        }
        if (strictPrimitives && uiTarget) {
          const renderAttr = getJsxAttr(node, 'render');
          if (renderAttr?.initializer?.kind === k.JsxExpression) {
            const renderExpr = unwrapExpr(renderAttr.initializer.expression, k);
            if (renderExpr?.kind === k.JsxSelfClosingElement) {
              uiRenderRootNodes.add(renderExpr);
            } else if (renderExpr?.openingElement?.kind === k.JsxOpeningElement) {
              uiRenderRootNodes.add(renderExpr.openingElement);
            }
          }
        }
        const styleAttr = getJsxAttr(node, 'style');
        if (styleAttr?.initializer?.kind === k.JsxExpression) {
          checkedStyleAttrs.add(styleAttr);
          checkStyleExpr(styleAttr.initializer.expression, nodeScopes.get(styleAttr)!, new Set(), Boolean(uiTarget));
        }
        const elementBranches = getElementClassBranches(node);
        checkUiComponentClassName(node);
        checkTrackedUppercaseEyebrow(node, uiTarget, elementBranches);
        checkMotionReduce(node, elementBranches);
        checkCardInteractiveSemantics(node);
        checkOpaqueBackdropBlur(node, elementBranches);
        checkRawIconSvg(node, elementBranches);
        checkStrictPrimitives(node, elementBranches);
      }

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
            isUiLibraryInternal,
            out,
          );
          if (unicodeIconDepth > 0) {
            const glyphMatch = UNICODE_UI_ICON_RE.exec(node.text);
            if (glyphMatch) {
              out.push({
                file,
                line: nodeLine(sourceFile, node),
                rule: 'tsx-unicode-ui-icon',
                message: `Unicode UI icon glyph "${glyphMatch[0]}" is forbidden inside <Button>, <Link>, or <Banner> (use <Icon name="..." /> from @azylman/aerial-ui)`,
              });
            }
          }
          if (node.kind === k.JsxText && !isEllipsisTestFile && codeContainerDepth === 0) {
            checkAsciiEllipsis(node.text, nodeLine(sourceFile, node), 'JSX text');
          }
        }
      }

      if (node.kind === k.JsxAttribute && node.name?.kind === k.Identifier) {
        const attrName = node.name.text!;
        if (
          !isEllipsisTestFile &&
          codeContainerDepth === 0 &&
          UI_COPY_ATTRS.has(attrName) &&
          node.initializer
        ) {
          const valNode =
            node.initializer.kind === k.JsxExpression
              ? node.initializer.expression
              : node.initializer;
          checkUiCopyExpr(valNode, attrName);
        }
        if (
          attrName === 'style' &&
          !checkedStyleAttrs.has(node) &&
          node.initializer?.kind === k.JsxExpression
        ) {
          checkStyleExpr(node.initializer.expression, nodeScopes.get(node)!, new Set(), false);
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
          if (lhs.name.text === 'colorScheme') {
            hasColorSchemeSync = true;
          }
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
            arg.text
          ) {
            if (arg.text === 'colorScheme') {
              hasColorSchemeSync = true;
            }
            if (!isAllowedStyleProp(arg.text)) {
              out.push({
                file,
                line: nodeLine(sourceFile, arg),
                rule: 'tsx-dom-style-mutation',
                message: `imperative DOM style mutation "style['${arg.text}'] = ..." is not in the layout/geometry allowlist`,
              });
            }
          }
        } else if (
          lhs.kind === k.PropertyAccessExpression &&
          isDatasetAccess(lhs.expression) &&
          lhs.name?.kind === k.Identifier &&
          lhs.name.text === 'theme'
        ) {
          themeWrites.push({ line: nodeLine(sourceFile, lhs.name), detail: 'dataset.theme' });
        } else if (
          lhs.kind === k.ElementAccessExpression &&
          isDatasetAccess(lhs.expression)
        ) {
          const arg = unwrapExpr(lhs.argumentExpression, k);
          if (
            arg &&
            (arg.kind === k.StringLiteral || arg.kind === k.NoSubstitutionTemplateLiteral) &&
            arg.text === 'theme'
          ) {
            themeWrites.push({ line: nodeLine(sourceFile, arg), detail: "dataset['theme']" });
          }
        }
      }

      // Check `el.setAttribute('data-theme', ...)`
      if (
        node.kind === k.CallExpression &&
        node.expression?.kind === k.PropertyAccessExpression &&
        node.expression.name?.kind === k.Identifier &&
        node.expression.name.text === 'setAttribute'
      ) {
        const firstArg = unwrapExpr(node.arguments?.[0], k);
        if (
          firstArg &&
          (firstArg.kind === k.StringLiteral || firstArg.kind === k.NoSubstitutionTemplateLiteral) &&
          firstArg.text === 'data-theme'
        ) {
          themeWrites.push({
            line: nodeLine(sourceFile, firstArg),
            detail: "setAttribute('data-theme', ...)",
          });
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
          firstArg.text
        ) {
          if (firstArg.text.toLowerCase() === 'color-scheme') {
            hasColorSchemeSync = true;
          }
          if (!isAllowedStyleProp(firstArg.text)) {
            out.push({
              file,
              line: nodeLine(sourceFile, firstArg),
              rule: 'tsx-dom-style-set-property',
              message: `imperative DOM "style.setProperty('${firstArg.text}', ...)" is not in the layout/geometry allowlist`,
            });
          }
        }
      }

      session.forEachChild(node, walk);
    };
    walk(sourceFile);

    if (!isCanonicalThemeFile && !hasColorSchemeSync) {
      for (const write of themeWrites) {
        out.push({
          file,
          line: write.line,
          rule: 'tsx-theme-color-scheme-sync',
          message: `writing ${write.detail} without also syncing style.colorScheme in the same file is forbidden (use useAerialTheme or update documentElement.style.colorScheme alongside data-theme)`,
        });
      }
    }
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
