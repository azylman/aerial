import DOMPurify from 'dompurify';
import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import css from 'highlight.js/lib/languages/css';
import diff from 'highlight.js/lib/languages/diff';
import dockerfile from 'highlight.js/lib/languages/dockerfile';
import go from 'highlight.js/lib/languages/go';
import ini from 'highlight.js/lib/languages/ini';
import javascript from 'highlight.js/lib/languages/javascript';
import json from 'highlight.js/lib/languages/json';
import markdownLang from 'highlight.js/lib/languages/markdown';
import nix from 'highlight.js/lib/languages/nix';
import python from 'highlight.js/lib/languages/python';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import xml from 'highlight.js/lib/languages/xml';
import yaml from 'highlight.js/lib/languages/yaml';
import { Marked, type Token, type Tokens } from 'marked';
import { resolveRelativeDocPath, toDocHash } from './sidebar';

hljs.registerLanguage('bash', bash);
hljs.registerLanguage('sh', bash);
hljs.registerLanguage('shell', bash);
hljs.registerLanguage('zsh', bash);
hljs.registerLanguage('css', css);
hljs.registerLanguage('diff', diff);
hljs.registerLanguage('dockerfile', dockerfile);
hljs.registerLanguage('docker', dockerfile);
hljs.registerLanguage('go', go);
hljs.registerLanguage('golang', go);
hljs.registerLanguage('ini', ini);
hljs.registerLanguage('toml', ini);
hljs.registerLanguage('javascript', javascript);
hljs.registerLanguage('js', javascript);
hljs.registerLanguage('jsx', javascript);
hljs.registerLanguage('json', json);
hljs.registerLanguage('markdown', markdownLang);
hljs.registerLanguage('md', markdownLang);
hljs.registerLanguage('nix', nix);
hljs.registerLanguage('python', python);
hljs.registerLanguage('py', python);
hljs.registerLanguage('sql', sql);
hljs.registerLanguage('typescript', typescript);
hljs.registerLanguage('ts', typescript);
hljs.registerLanguage('tsx', typescript);
hljs.registerLanguage('xml', xml);
hljs.registerLanguage('html', xml);
hljs.registerLanguage('svg', xml);
hljs.registerLanguage('yaml', yaml);
hljs.registerLanguage('yml', yaml);

export type CalloutType = 'note' | 'tip' | 'important' | 'warning' | 'caution';

export interface DocHeading {
  readonly id: string;
  readonly text: string;
  readonly level: number;
}

export interface DocTableCell {
  readonly html: string;
  readonly align: 'left' | 'center' | 'right' | null;
}

export type DocEmbed =
  | {
      readonly kind: 'code';
      readonly id: string;
      readonly code: string;
      readonly lang: string;
      readonly highlightedHtml: string;
    }
  | { readonly kind: 'mermaid'; readonly id: string; readonly code: string }
  | {
      readonly kind: 'callout';
      readonly id: string;
      readonly calloutType: CalloutType;
      readonly label: string;
      readonly bodyHtml: string;
    }
  | {
      readonly kind: 'table';
      readonly id: string;
      readonly headers: readonly DocTableCell[];
      readonly rows: readonly (readonly DocTableCell[])[];
    };

export type DocBlock =
  | {
      readonly kind: 'html';
      readonly id: string;
      readonly html: string;
      readonly embeds?: Readonly<Record<string, DocEmbed>>;
    }
  | Extract<DocEmbed, { readonly kind: 'code' | 'mermaid' }>;

export interface ParsedDocument {
  readonly title: string | null;
  readonly headings: readonly DocHeading[];
  readonly blocks: readonly DocBlock[];
  readonly hasMermaid: boolean;
}

export const BUILT_IN_404_MARKDOWN = `# 404: Document Not Found

The requested document could not be located in Aerial Docs.

- Return to [Overview](README.md)
`;

const CALLOUT_LABELS: Readonly<Record<CalloutType, string>> = {
  note: 'Note',
  tip: 'Tip',
  important: 'Important',
  warning: 'Warning',
  caution: 'Caution',
};

const CALLOUT_RE = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]*\n|[ \t]+|$)/i;
const EXTERNAL_URL_RE = /^(?:https?:\/\/|mailto:)/i;
const UNSAFE_URL_RE = /^(?:javascript:|vbscript:|data:)/i;

const PURIFY_CONFIG = {
  FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed', 'form'],
  FORBID_ATTR: ['style'],
  ADD_TAGS: ['aside'],
  ADD_ATTR: ['data-callout', 'data-heading-id', 'target', 'rel', 'aria-label', 'aria-hidden'],
};

// Matches vendored Docsify 4.13.1 slugify character stripping (preserves `_` and Unicode/emoji).
const DOCSIFY_SLUG_STRIP_RE = /[\u2000-\u206F\u2E00-\u2E7F\\'!"#$%&()*+,./:;<=>?@[\]^`{|}~]/g;

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function escapeAttr(text: string): string {
  return escapeHtml(text);
}

function stripTagsToText(html: string): string {
  const sanitized = DOMPurify.sanitize(html, { ALLOWED_TAGS: [], ALLOWED_ATTR: [] });
  const doc = new DOMParser().parseFromString(sanitized, 'text/html');
  return (doc.body.textContent ?? '').replace(/\s+/g, ' ').trim();
}

/**
 * Generates a Docsify 4.13.1-compatible anchor slug from heading text.
 */
export function slugifyHeading(text: string): string {
  const cleaned = stripTagsToText(text)
    .trim()
    .toLowerCase()
    .replace(DOCSIFY_SLUG_STRIP_RE, '')
    .replace(/\s/g, '-')
    .replace(/-+/g, '-')
    .replace(/^(\d)/, '_$1');
  return cleaned || 'section';
}

function uniqueSlug(base: string, counts: Map<string, number>): string {
  const current = counts.get(base) ?? 0;
  counts.set(base, current + 1);
  return current === 0 ? base : `${base}-${current}`;
}

export function highlightCode(code: string, lang: string): string {
  const normalizedLang = lang.trim().toLowerCase();
  if (normalizedLang && hljs.getLanguage(normalizedLang)) {
    const highlighted = hljs.highlight(code, { language: normalizedLang, ignoreIllegals: true }).value;
    return DOMPurify.sanitize(highlighted, {
      ALLOWED_TAGS: ['span'],
      ALLOWED_ATTR: ['class'],
    });
  }
  return escapeHtml(code);
}

export function sanitizeHtml(html: string): string {
  return DOMPurify.sanitize(html, PURIFY_CONFIG);
}

function resolveRelativeAssetPath(currentFilePath: string, rawPath: string): string | null {
  const trimmed = rawPath.trim();
  if (!trimmed || UNSAFE_URL_RE.test(trimmed)) {
    return null;
  }
  if (EXTERNAL_URL_RE.test(trimmed) || trimmed.startsWith('/')) {
    return trimmed;
  }

  const normalizedDoc = currentFilePath.replace(/^\.?\//, '').replace(/^\/+/, '');
  const baseSegments = normalizedDoc.split('/').slice(0, -1);
  const combined = [...baseSegments];
  for (const segment of trimmed.split('/')) {
    if (!segment || segment === '.') {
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
  return combined.length > 0 ? `./${combined.join('/')}` : null;
}

function rewriteLinkHref(rawHref: string, currentFilePath: string): {
  readonly href: string;
  readonly external: boolean;
} | null {
  const trimmed = rawHref.trim();
  if (!trimmed || UNSAFE_URL_RE.test(trimmed)) {
    return null;
  }
  if (EXTERNAL_URL_RE.test(trimmed)) {
    return { href: trimmed, external: true };
  }
  if (trimmed.startsWith('#/')) {
    return { href: trimmed, external: false };
  }
  if (trimmed.startsWith('#')) {
    return { href: toDocHash(currentFilePath, trimmed.slice(1)), external: false };
  }

  const hashIdx = trimmed.indexOf('#');
  const queryIdx = trimmed.indexOf('?');
  const cutIdx =
    hashIdx === -1
      ? queryIdx
      : queryIdx === -1
        ? hashIdx
        : Math.min(hashIdx, queryIdx);
  const pathPart = cutIdx === -1 ? trimmed : trimmed.slice(0, cutIdx);
  const suffix = cutIdx === -1 ? '' : trimmed.slice(cutIdx);
  const anchorFromHash = hashIdx !== -1 ? trimmed.slice(hashIdx + 1) : null;
  const anchorFromQuery =
    queryIdx !== -1 ? new URLSearchParams(trimmed.slice(queryIdx + 1).split('#')[0] ?? '').get('id') : null;

  // Preserve non-markdown relative asset links resolved against the current file's directory,
  // keeping any original query string or fragment suffix intact.
  const isAsset = /\.(?:png|jpe?g|gif|svg|webp|pdf|json|yaml|yml|css|js|txt)$/i.test(pathPart);
  if (isAsset) {
    const assetHref = resolveRelativeAssetPath(currentFilePath, pathPart);
    return assetHref ? { href: `${assetHref}${suffix}`, external: false } : null;
  }

  const resolved = resolveRelativeDocPath(currentFilePath, pathPart);
  if (!resolved) {
    return null;
  }
  return { href: toDocHash(resolved, anchorFromQuery ?? anchorFromHash), external: false };
}

function rewriteImageSrc(rawSrc: string, currentFilePath: string): string | null {
  return resolveRelativeAssetPath(currentFilePath, rawSrc);
}

function parseCalloutFromBlockquote(token: Tokens.Blockquote): {
  readonly type: CalloutType;
  readonly bodyTokens: Token[];
} | null {
  const first = token.tokens[0];
  if (!first || first.type !== 'paragraph') {
    return null;
  }
  const match = CALLOUT_RE.exec(first.text);
  if (!match?.[1]) {
    return null;
  }
  const type = match[1].toLowerCase() as CalloutType;
  const remainingText = first.text.slice(match[0].length);
  const restTokens = token.tokens.slice(1);

  if (remainingText.trim().length > 0) {
    const tempMarked = new Marked({ gfm: true, breaks: false });
    const inlineTokens = tempMarked.lexer(remainingText);
    return {
      type,
      bodyTokens: [...inlineTokens, ...restTokens],
    };
  }
  return { type, bodyTokens: restTokens };
}

function restoreHeadingIds(cleanHtml: string, allowedIds: ReadonlySet<string>): string {
  if (!cleanHtml.includes('data-heading-id=')) {
    return cleanHtml;
  }
  const doc = new DOMParser().parseFromString(cleanHtml, 'text/html');
  for (const heading of doc.querySelectorAll('h1,h2,h3,h4,h5,h6')) {
    const id = heading.getAttribute('data-heading-id');
    heading.removeAttribute('data-heading-id');
    if (id && allowedIds.has(id)) {
      heading.setAttribute('id', id);
    }
  }
  return doc.body.innerHTML;
}

function createDocMarked(
  currentFilePath: string,
  headings: DocHeading[],
  headingIds: Set<string>,
  slugCounts: Map<string, number>,
  embedPrefix: string,
  onEmbed: (embed: DocEmbed) => void,
): Marked {
  const instance = new Marked({ gfm: true, breaks: false });
  let embedIndex = 0;

  instance.use({
    renderer: {
      code(token: Tokens.Code): string {
        const lang = (token.lang ?? '').trim().toLowerCase();
        const id = `${embedPrefix}-${embedIndex++}`;
        if (lang === 'mermaid') {
          onEmbed({ kind: 'mermaid', id, code: token.text });
        } else {
          onEmbed({
            kind: 'code',
            id,
            code: token.text,
            lang,
            highlightedHtml: highlightCode(token.text, lang),
          });
        }
        return `<div data-doc-embed="${escapeAttr(id)}"></div>\n`;
      },

      heading(token: Tokens.Heading): string {
        const innerHtml = this.parser.parseInline(token.tokens);
        const plainText = stripTagsToText(innerHtml);
        const id = uniqueSlug(slugifyHeading(plainText), slugCounts);
        headings.push({ id, text: plainText, level: token.depth });
        headingIds.add(id);
        const anchorHref = toDocHash(currentFilePath, id);
        return `<h${token.depth} data-heading-id="${escapeAttr(id)}">${innerHtml}<a class="docs-heading-anchor" href="${escapeAttr(anchorHref)}" aria-label="Link to section ${escapeAttr(plainText)}">#</a></h${token.depth}>\n`;
      },

      table(token: Tokens.Table): string {
        const id = `${embedPrefix}-${embedIndex++}`;
        const headers: DocTableCell[] = token.header.map((cell, index) => ({
          html: sanitizeHtml(this.parser.parseInline(cell.tokens)),
          align: token.align[index] ?? null,
        }));
        const rows: DocTableCell[][] = token.rows.map((row) =>
          row.map((cell, index) => ({
            html: sanitizeHtml(this.parser.parseInline(cell.tokens)),
            align: token.align[index] ?? null,
          })),
        );
        onEmbed({ kind: 'table', id, headers, rows });
        return `<div data-doc-embed="${escapeAttr(id)}"></div>\n`;
      },

      link(token: Tokens.Link): string {
        const text = this.parser.parseInline(token.tokens);
        const rewritten = rewriteLinkHref(token.href, currentFilePath);
        if (!rewritten) {
          return text;
        }
        const titleAttr = token.title ? ` title="${escapeAttr(token.title)}"` : '';
        if (rewritten.external) {
          return `<a href="${escapeAttr(rewritten.href)}"${titleAttr} target="_blank" rel="noopener noreferrer">${text}</a>`;
        }
        return `<a href="${escapeAttr(rewritten.href)}"${titleAttr}>${text}</a>`;
      },

      image(token: Tokens.Image): string {
        const safeSrc = rewriteImageSrc(token.href, currentFilePath);
        if (!safeSrc) {
          return escapeHtml(token.text);
        }
        const titleAttr = token.title ? ` title="${escapeAttr(token.title)}"` : '';
        return `<img src="${escapeAttr(safeSrc)}" alt="${escapeAttr(token.text)}"${titleAttr} loading="lazy" />`;
      },

      blockquote(token: Tokens.Blockquote): string {
        const callout = parseCalloutFromBlockquote(token);
        if (callout) {
          const id = `${embedPrefix}-${embedIndex++}`;
          const label = CALLOUT_LABELS[callout.type];
          const bodyHtml = restoreHeadingIds(
            sanitizeHtml(this.parser.parse(callout.bodyTokens)),
            headingIds,
          );
          onEmbed({ kind: 'callout', id, calloutType: callout.type, label, bodyHtml });
          return `<div data-doc-embed="${escapeAttr(id)}"></div>\n`;
        }
        const bodyHtml = this.parser.parse(token.tokens);
        return `<blockquote>${bodyHtml}</blockquote>\n`;
      },
    },
  });

  return instance;
}

function generateEmbedPrefix(): string {
  // crypto.randomUUID() requires a secure context and throws on plain-HTTP LAN gateways;
  // getRandomValues() is available in both HTTP and HTTPS browser contexts.
  const bytes = new Uint8Array(12);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
}

/**
 * Parses Markdown into declarative React blocks so code blocks, callouts, and GFM tables portal
 * real `@aerial/ui` components and Mermaid fenced blocks mount lazily via dynamic `import('mermaid')`.
 */
export function parseMarkdownDocument(source: string, currentFilePath: string): ParsedDocument {
  const headings: DocHeading[] = [];
  const headingIds = new Set<string>();
  const slugCounts = new Map<string, number>();
  const embedPrefix = generateEmbedPrefix();
  let currentEmbeds: Record<string, DocEmbed> = {};
  let hasMermaid = false;
  const markedInstance = createDocMarked(
    currentFilePath,
    headings,
    headingIds,
    slugCounts,
    embedPrefix,
    (embed) => {
      if (embed.kind === 'mermaid') {
        hasMermaid = true;
      }
      currentEmbeds[embed.id] = embed;
    },
  );
  const tokens = markedInstance.lexer(source.replace(/\r\n/g, '\n'));

  const blocks: DocBlock[] = [];
  let htmlBuffer: Token[] = [];
  let blockIndex = 0;

  const flushHtml = (): void => {
    if (htmlBuffer.length === 0) {
      return;
    }
    currentEmbeds = {};
    const tokenList = Object.assign(htmlBuffer, { links: tokens.links });
    const rawHtml = markedInstance.parser(tokenList);
    const cleanHtml = restoreHeadingIds(sanitizeHtml(rawHtml), headingIds);
    if (cleanHtml.trim().length > 0) {
      const hasEmbeds = Object.keys(currentEmbeds).length > 0;
      blocks.push(
        hasEmbeds
          ? { kind: 'html', id: `html-${blockIndex++}`, html: cleanHtml, embeds: currentEmbeds }
          : { kind: 'html', id: `html-${blockIndex++}`, html: cleanHtml },
      );
    }
    htmlBuffer = [];
  };

  for (const token of tokens) {
    if (token.type === 'code') {
      flushHtml();
      const lang = (token.lang ?? '').trim().toLowerCase();
      if (lang === 'mermaid') {
        hasMermaid = true;
        blocks.push({
          kind: 'mermaid',
          id: `mermaid-${blockIndex++}`,
          code: token.text,
        });
      } else {
        blocks.push({
          kind: 'code',
          id: `code-${blockIndex++}`,
          code: token.text,
          lang,
          highlightedHtml: highlightCode(token.text, lang),
        });
      }
      continue;
    }
    htmlBuffer.push(token);
  }
  flushHtml();

  const h1 = headings.find((h) => h.level === 1);
  return {
    title: h1 ? h1.text : null,
    headings,
    blocks,
    hasMermaid,
  };
}

/**
 * Produces normalized searchable text from a Markdown document (omits fenced Mermaid source).
 */
export function extractSearchText(source: string): string {
  return source
    .replace(/```mermaid[\s\S]*?```/gi, ' ')
    .replace(/```[\w-]*\n?/g, ' ')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/^[#>*\-\d.\s]+/gm, '')
    .replace(/[*_~|]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

export function buildSearchSnippet(text: string, query: string, maxLength = 140): string {
  const clean = text.trim();
  if (!clean) {
    return '';
  }
  const lower = clean.toLowerCase();
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  let matchIndex = -1;
  for (const term of terms) {
    const idx = lower.indexOf(term);
    if (idx !== -1 && (matchIndex === -1 || idx < matchIndex)) {
      matchIndex = idx;
    }
  }
  if (matchIndex === -1 || clean.length <= maxLength) {
    return clean.length <= maxLength ? clean : `${clean.slice(0, maxLength).trimEnd()}…`;
  }
  const start = Math.max(0, matchIndex - 40);
  const end = Math.min(clean.length, start + maxLength);
  const prefix = start > 0 ? '…' : '';
  const suffix = end < clean.length ? '…' : '';
  return `${prefix}${clean.slice(start, end).trim()}${suffix}`;
}
