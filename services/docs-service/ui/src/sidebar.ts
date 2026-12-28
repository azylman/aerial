export interface DocRoute {
  readonly filePath: string;
  readonly anchorId: string | null;
}

export interface SidebarLinkNode {
  readonly kind: 'link';
  readonly title: string;
  readonly href: string;
  readonly filePath: string | null;
  readonly external: boolean;
  readonly children: readonly SidebarNode[];
}

export interface SidebarSectionNode {
  readonly kind: 'section';
  readonly title: string;
  readonly children: readonly SidebarNode[];
}

export type SidebarNode = SidebarLinkNode | SidebarSectionNode;

export interface SidebarDocLink {
  readonly title: string;
  readonly filePath: string;
  readonly section: string | null;
}

export type FetchDocResult =
  | { readonly status: 'ok'; readonly content: string }
  | { readonly status: 'not_found' }
  | { readonly status: 'error'; readonly message: string };

const EXTERNAL_SCHEME_RE = /^(?:https?:|mailto:)/i;
const UNSAFE_SCHEME_RE = /^(?:javascript:|vbscript:|data:)/i;
const MARKDOWN_LINK_RE = /^\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)\s*$/;
const LIST_ITEM_RE = /^([ \t]*)[-*+]\s+(.*)$/;
const HEADING_RE = /^#{1,6}\s+(.+?)\s*$/;

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

export function isSafeDocPath(rawPath: string): boolean {
  if (!rawPath || rawPath.includes('\0') || rawPath.includes('\\')) {
    return false;
  }
  if (UNSAFE_SCHEME_RE.test(rawPath) || EXTERNAL_SCHEME_RE.test(rawPath)) {
    return false;
  }
  const segments = rawPath.split('/');
  for (const segment of segments) {
    if (segment === '..') {
      return false;
    }
  }
  return true;
}

/**
 * Normalizes a Docsify hash path segment into a clean relative `.md` path.
 * Examples:
 *   "" | "/" -> "README.md"
 *   "architecture" -> "architecture.md"
 *   "architecture.md" -> "architecture.md"
 *   "runbooks/deploy" -> "runbooks/deploy.md"
 *   "runbooks/" -> "runbooks/README.md"
 */
export function normalizeDocPath(rawPath: string): string {
  const decoded = safeDecodeURIComponent(rawPath).trim();
  const withoutLeading = decoded.replace(/^\.?\//, '').replace(/^\/+/, '');
  if (!withoutLeading) {
    return 'README.md';
  }
  if (!isSafeDocPath(withoutLeading)) {
    return 'README.md';
  }

  const collapsed = withoutLeading
    .split('/')
    .filter((segment) => segment !== '' && segment !== '.')
    .join('/');

  if (!collapsed) {
    return 'README.md';
  }
  if (withoutLeading.endsWith('/')) {
    return `${collapsed}/README.md`;
  }
  if (/\.(?:md|markdown)$/i.test(collapsed)) {
    return collapsed;
  }
  return `${collapsed}.md`;
}

/**
 * Parses a Docsify-style URL hash (`#/`, `#/architecture`, `#/architecture.md?id=section-slug`).
 */
export function parseHashRoute(hash: string): DocRoute {
  const cleaned = hash.startsWith('#') ? hash.slice(1) : hash;
  if (!cleaned || cleaned === '/') {
    return { filePath: 'README.md', anchorId: null };
  }

  // Handle legacy Docsify query syntax (`#/architecture?id=foo`) and fragment anchors.
  const qIndex = cleaned.indexOf('?');
  const pathPart = qIndex === -1 ? cleaned : cleaned.slice(0, qIndex);
  const queryPart = qIndex === -1 ? '' : cleaned.slice(qIndex + 1);

  let anchorId: string | null = null;
  if (queryPart) {
    const params = new URLSearchParams(queryPart);
    const idParam = params.get('id');
    if (idParam && idParam.trim().length > 0) {
      anchorId = idParam.trim();
    }
  }

  return {
    filePath: normalizeDocPath(pathPart),
    anchorId,
  };
}

/**
 * Resolves a normalized document path relative to `./` so both root (`docs.zylman.com/`)
 * and subpath (`lab.zylman.com/docs/`) deployments fetch identically.
 */
export function resolveDocUrl(filePath: string): string {
  const normalized = normalizeDocPath(filePath);
  const encoded = normalized
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/');
  return `./${encoded}`;
}

/**
 * Formats a normalized document path (and optional section anchor) into a canonical Docsify hash.
 */
export function toDocHash(filePath: string, anchorId?: string | null): string {
  const normalized = normalizeDocPath(filePath);
  let routePath: string;
  if (normalized === 'README.md') {
    routePath = '';
  } else if (normalized.endsWith('/README.md')) {
    routePath = `${normalized.slice(0, -'README.md'.length)}`;
  } else if (normalized.toLowerCase().endsWith('.md')) {
    routePath = normalized.slice(0, -3);
  } else {
    routePath = normalized;
  }

  const base = `#/${routePath}`;
  if (anchorId && anchorId.trim().length > 0) {
    return `${base}?id=${encodeURIComponent(anchorId.trim())}`;
  }
  return base;
}

/**
 * Resolves a relative markdown doc link against the currently viewed file path.
 */
export function resolveRelativeDocPath(currentFilePath: string, rawTarget: string): string | null {
  const trimmed = rawTarget.trim();
  if (!trimmed || UNSAFE_SCHEME_RE.test(trimmed) || EXTERNAL_SCHEME_RE.test(trimmed)) {
    return null;
  }
  if (trimmed.startsWith('/')) {
    return normalizeDocPath(trimmed);
  }

  const baseSegments = normalizeDocPath(currentFilePath).split('/').slice(0, -1);
  const targetSegments = safeDecodeURIComponent(trimmed).split('/');
  const combined = [...baseSegments];

  for (const segment of targetSegments) {
    if (segment === '' || segment === '.') {
      continue;
    }
    if (segment === '..') {
      if (combined.length === 0) {
        return null;
      }
      combined.pop();
      continue;
    }
    combined.push(segment);
  }

  const joined = combined.join('/');
  if (!joined || !isSafeDocPath(joined)) {
    return null;
  }
  return normalizeDocPath(trimmed.endsWith('/') ? `${joined}/` : joined);
}

function stripInlineFormatting(raw: string): string {
  return raw.replace(/^\*{1,2}(.+?)\*{1,2}$/, '$1').replace(/^_{1,2}(.+?)_{1,2}$/, '$1').trim();
}

function parseLinkTarget(rawTarget: string): {
  readonly href: string;
  readonly filePath: string | null;
  readonly external: boolean;
} | null {
  const trimmed = rawTarget.trim();
  if (!trimmed || UNSAFE_SCHEME_RE.test(trimmed)) {
    return null;
  }
  if (EXTERNAL_SCHEME_RE.test(trimmed)) {
    return { href: trimmed, filePath: null, external: true };
  }
  const hashIndex = trimmed.indexOf('#');
  const qIndex = trimmed.indexOf('?');
  const cutIndex =
    hashIndex === -1
      ? qIndex
      : qIndex === -1
        ? hashIndex
        : Math.min(hashIndex, qIndex);
  const pathOnly = cutIndex === -1 ? trimmed : trimmed.slice(0, cutIndex);
  const anchorFromHash = hashIndex !== -1 ? trimmed.slice(hashIndex + 1) : null;
  const anchorFromQuery =
    qIndex !== -1 ? new URLSearchParams(trimmed.slice(qIndex + 1).split('#')[0] ?? '').get('id') : null;
  const filePath = normalizeDocPath(pathOnly);
  const anchorId = anchorFromQuery ?? anchorFromHash;
  return {
    href: toDocHash(filePath, anchorId),
    filePath,
    external: false,
  };
}

interface MutableNode {
  readonly kind: 'link' | 'section';
  readonly title: string;
  readonly href?: string;
  readonly filePath?: string | null;
  readonly external?: boolean;
  readonly children: MutableNode[];
}

function freezeNode(node: MutableNode): SidebarNode {
  const children = node.children.map(freezeNode);
  if (node.kind === 'link') {
    return {
      kind: 'link',
      title: node.title,
      href: node.href ?? '#/',
      filePath: node.filePath ?? null,
      external: node.external ?? false,
      children,
    };
  }
  return {
    kind: 'section',
    title: node.title,
    children,
  };
}

/**
 * Parses a Docsify `_sidebar.md` file into a nested tree of section headings and links.
 */
export function parseSidebar(markdown: string): SidebarNode[] {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const root: MutableNode[] = [];
  const stack: Array<{ readonly indent: number; readonly node: MutableNode }> = [];
  let activeHeading: MutableNode | null = null;

  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed) {
      continue;
    }

    const headingMatch = HEADING_RE.exec(trimmed);
    if (headingMatch?.[1]) {
      const section: MutableNode = {
        kind: 'section',
        title: stripInlineFormatting(headingMatch[1]),
        children: [],
      };
      root.push(section);
      activeHeading = section;
      stack.length = 0;
      continue;
    }

    const listMatch = LIST_ITEM_RE.exec(rawLine);
    if (!listMatch) {
      continue;
    }

    const indentStr = listMatch[1] ?? '';
    const indent = indentStr.replace(/\t/g, '  ').length;
    const content = (listMatch[2] ?? '').trim();
    if (!content) {
      continue;
    }

    const linkMatch = MARKDOWN_LINK_RE.exec(content);
    let node: MutableNode;
    if (linkMatch?.[1] && linkMatch[2]) {
      const parsed = parseLinkTarget(linkMatch[2]);
      if (!parsed) {
        continue;
      }
      node = {
        kind: 'link',
        title: linkMatch[1].trim(),
        href: parsed.href,
        filePath: parsed.filePath,
        external: parsed.external,
        children: [],
      };
    } else {
      node = {
        kind: 'section',
        title: stripInlineFormatting(content),
        children: [],
      };
    }

    while (stack.length > 0 && (stack[stack.length - 1]?.indent ?? -1) >= indent) {
      stack.pop();
    }

    const parent = stack[stack.length - 1]?.node ?? activeHeading;
    if (parent) {
      parent.children.push(node);
    } else {
      root.push(node);
    }
    stack.push({ indent, node });
  }

  return root.map(freezeNode);
}

/**
 * Returns a deduplicated list of internal Markdown document links discovered in the sidebar.
 */
export function flattenDocLinks(nodes: readonly SidebarNode[]): SidebarDocLink[] {
  const seen = new Set<string>();
  const out: SidebarDocLink[] = [];

  const visit = (items: readonly SidebarNode[], section: string | null): void => {
    for (const item of items) {
      if (item.kind === 'section') {
        visit(item.children, item.title);
      } else {
        if (!item.external && item.filePath && !seen.has(item.filePath)) {
          seen.add(item.filePath);
          out.push({
            title: item.title,
            filePath: item.filePath,
            section,
          });
        }
        if (item.children.length > 0) {
          visit(item.children, section);
        }
      }
    }
  };

  visit(nodes, null);
  return out;
}

export function formatDocTitle(filePath: string): string {
  const normalized = normalizeDocPath(filePath);
  if (normalized === 'README.md') {
    return 'Overview';
  }
  const base = normalized.replace(/\.md$/i, '').split('/').pop() ?? normalized;
  return base
    .replace(/[-_]+/g, ' ')
    .replace(/\b\w/g, (ch) => ch.toUpperCase());
}

function looksLikeHtmlFallback(contentType: string, body: string): boolean {
  if (contentType.toLowerCase().includes('text/html')) {
    return true;
  }
  const lead = body.trimStart().slice(0, 32).toLowerCase();
  return lead.startsWith('<!doctype html') || lead.startsWith('<html');
}

/**
 * Fetches a Markdown document relative to `./`. Treats HTTP 404 AND nginx SPA fallback HTML
 * responses (`try_files $uri /index.html` returning 200 text/html) as `not_found`.
 */
export async function fetchMarkdownFile(
  filePath: string,
  signal?: AbortSignal,
): Promise<FetchDocResult> {
  try {
    const response = await fetch(resolveDocUrl(filePath), signal ? { signal } : undefined);
    if (response.status === 404) {
      return { status: 'not_found' };
    }
    if (!response.ok) {
      return {
        status: 'error',
        message: `Failed to load ${filePath} (HTTP ${response.status})`,
      };
    }
    const contentType = response.headers.get('content-type') ?? '';
    const body = await response.text();
    if (looksLikeHtmlFallback(contentType, body)) {
      return { status: 'not_found' };
    }
    return { status: 'ok', content: body };
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw err;
    }
    return {
      status: 'error',
      message: err instanceof Error ? err.message : `Failed to load ${filePath}`,
    };
  }
}

export async function fetchSidebar(signal?: AbortSignal): Promise<SidebarNode[]> {
  const result = await fetchMarkdownFile('_sidebar.md', signal);
  if (result.status !== 'ok') {
    return [];
  }
  return parseSidebar(result.content);
}
