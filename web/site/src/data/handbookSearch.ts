import { HANDBOOK_CATEGORIES } from './chapters';
import type { HandbookCategory, HandbookSubsection } from './handbook/types';

export interface SnippetSegment {
  readonly text: string;
  readonly match: boolean;
}

interface SearchFieldBucket {
  readonly weight: number;
  readonly isTitle: boolean;
  readonly rawText: string;
  readonly lowerText: string;
}

export interface HandbookSearchDocument {
  readonly categoryId: string;
  readonly categoryNumber: number;
  readonly categoryTitle: string;
  readonly pageId: string;
  readonly pageTitle: string;
  readonly sectionId: string;
  readonly sectionTitle: string;
  readonly href: string;
  readonly fields: readonly SearchFieldBucket[];
  readonly combinedLower: string;
  readonly titleCombinedLower: string;
}

export interface HandbookSearchHit {
  readonly categoryId: string;
  readonly categoryNumber: number;
  readonly categoryTitle: string;
  readonly pageId: string;
  readonly pageTitle: string;
  readonly sectionId: string;
  readonly sectionTitle: string;
  readonly href: string;
  readonly score: number;
  readonly snippetSegments: readonly SnippetSegment[];
}

const SNIPPET_MAX_LEN = 140;

const WEIGHT_EXACT_PHRASE_TITLE = 120;
const WEIGHT_EXACT_PHRASE_BODY = 75;
const WEIGHT_PAGE_TITLE = 50;
const WEIGHT_SECTION_TITLE = 40;
const WEIGHT_SUMMARY_LEAD = 25;
const WEIGHT_CALLOUT_TABLE_HEADER = 16;
const WEIGHT_CATEGORY_TITLE = 12;
const WEIGHT_BODY = 8;

/**
 * Tokenizes a search query into deduplicated, lowercase, non-empty terms.
 */
export function tokenizeSearchQuery(query: string): readonly string[] {
  const trimmed = query.trim().toLowerCase();
  if (!trimmed) {
    return [];
  }
  const seen = new Set<string>();
  const tokens: string[] = [];
  for (const part of trimmed.split(/\s+/)) {
    if (part && !seen.has(part)) {
      seen.add(part);
      tokens.push(part);
    }
  }
  return tokens;
}

/**
 * Strips inline markdown formatting (backticks, bold) and collapses whitespace for clean snippets.
 */
export function stripInlineMarkdown(text: string): string {
  return text
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
}

function collectSubsectionBodyParts(sec: HandbookSubsection): readonly string[] {
  const parts: string[] = [];
  for (const p of sec.paragraphs) parts.push(p);
  if (sec.steps) {
    for (const s of sec.steps) parts.push(s);
  }
  if (sec.bullets) {
    for (const b of sec.bullets) parts.push(b);
  }
  if (sec.checkpoint) parts.push(sec.checkpoint);
  if (sec.diagram?.caption) parts.push(sec.diagram.caption);
  if (sec.tables) {
    for (const t of sec.tables) {
      for (const row of t.rows) {
        for (const cell of row) parts.push(cell);
      }
    }
  }
  if (sec.codeSnippets) {
    for (const c of sec.codeSnippets) {
      if (c.caption) parts.push(c.caption);
      parts.push(c.code);
    }
  }
  return parts;
}

function collectCalloutAndTableHeaderParts(sec: HandbookSubsection): readonly string[] {
  const parts: string[] = [];
  if (sec.callout) {
    parts.push(sec.callout.title, sec.callout.text);
  }
  if (sec.tables) {
    for (const t of sec.tables) {
      if (t.caption) parts.push(t.caption);
      for (const h of t.headers) parts.push(h);
    }
  }
  return parts;
}

function pushField(
  fields: SearchFieldBucket[],
  weight: number,
  raw: string,
  isTitle = false,
): void {
  const cleaned = stripInlineMarkdown(raw);
  if (!cleaned) return;
  fields.push({
    weight,
    isTitle,
    rawText: cleaned,
    lowerText: cleaned.toLowerCase(),
  });
}

/**
 * Builds a flat client-side search index over every subsection of every Handbook page.
 */
export function buildHandbookSearchIndex(
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES,
): readonly HandbookSearchDocument[] {
  const docs: HandbookSearchDocument[] = [];

  for (const category of categories) {
    for (const page of category.pages) {
      for (const sec of page.sections) {
        const fields: SearchFieldBucket[] = [];

        pushField(fields, WEIGHT_PAGE_TITLE, page.title, true);
        pushField(fields, WEIGHT_SECTION_TITLE, sec.title, true);
        pushField(
          fields,
          WEIGHT_SUMMARY_LEAD,
          [sec.lead ?? '', page.summary].filter(Boolean).join(' — '),
        );
        pushField(
          fields,
          WEIGHT_CALLOUT_TABLE_HEADER,
          collectCalloutAndTableHeaderParts(sec).join(' · '),
        );
        pushField(fields, WEIGHT_BODY, collectSubsectionBodyParts(sec).join(' '));
        pushField(fields, WEIGHT_CATEGORY_TITLE, category.title, true);

        const combinedLower = fields.map((f) => f.lowerText).join('\n');
        const titleCombinedLower = `${page.title} ${sec.title}`.toLowerCase();

        docs.push({
          categoryId: category.id,
          categoryNumber: category.number,
          categoryTitle: category.title,
          pageId: page.id,
          pageTitle: page.title,
          sectionId: sec.id,
          sectionTitle: sec.title,
          href: `#/docs/${category.id}/${page.id}#section-${sec.id}`,
          fields,
          combinedLower,
          titleCombinedLower,
        });
      }
    }
  }

  return docs;
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function buildExcerpt(text: string, tokens: readonly string[]): string {
  if (text.length <= SNIPPET_MAX_LEN) {
    return text;
  }

  const lower = text.toLowerCase();
  let firstMatchIdx = text.length;
  for (const token of tokens) {
    const idx = lower.indexOf(token);
    if (idx !== -1 && idx < firstMatchIdx) {
      firstMatchIdx = idx;
    }
  }

  const leadContext = 40;
  let start = Math.max(0, firstMatchIdx - leadContext);
  let end = Math.min(text.length, start + SNIPPET_MAX_LEN);

  if (end - start < SNIPPET_MAX_LEN && start > 0) {
    start = Math.max(0, end - SNIPPET_MAX_LEN);
  }

  // Snap to word boundaries when trimming
  if (start > 0) {
    const spaceAfter = text.indexOf(' ', start);
    if (spaceAfter !== -1 && spaceAfter < firstMatchIdx) {
      start = spaceAfter + 1;
    }
  }
  if (end < text.length) {
    const spaceBefore = text.lastIndexOf(' ', end);
    if (spaceBefore > firstMatchIdx) {
      end = spaceBefore;
    }
  }

  const prefix = start > 0 ? '…' : '';
  const suffix = end < text.length ? '…' : '';
  return `${prefix}${text.slice(start, end).trim()}${suffix}`;
}

function highlightSegments(excerpt: string, tokens: readonly string[]): readonly SnippetSegment[] {
  const sortedTokens = [...tokens].sort((a, b) => b.length - a.length);
  const pattern = new RegExp(`(${sortedTokens.map(escapeRegExp).join('|')})`, 'gi');
  const parts = excerpt.split(pattern);
  const segments: SnippetSegment[] = [];

  for (const part of parts) {
    if (!part) continue;
    const lowerPart = part.toLowerCase();
    const isMatch = tokens.some((t) => lowerPart === t);
    segments.push({ text: part, match: isMatch });
  }

  return segments;
}

function pickBestSnippetField(
  fields: readonly SearchFieldBucket[],
  tokens: readonly string[],
): SearchFieldBucket {
  let bestContent: SearchFieldBucket | undefined;
  let bestContentHits = 0;
  let bestTitle: SearchFieldBucket | undefined;
  let bestTitleHits = 0;

  for (const field of fields) {
    let hitCount = 0;
    for (const token of tokens) {
      if (field.lowerText.includes(token)) hitCount++;
    }
    if (hitCount === 0) continue;

    if (!field.isTitle) {
      if (hitCount > bestContentHits) {
        bestContent = field;
        bestContentHits = hitCount;
      }
    } else if (hitCount > bestTitleHits) {
      bestTitle = field;
      bestTitleHits = hitCount;
    }
  }

  return (bestContent ?? bestTitle)!;
}

function buildSnippetSegments(
  doc: HandbookSearchDocument,
  tokens: readonly string[],
): readonly SnippetSegment[] {
  const matchedField = pickBestSnippetField(doc.fields, tokens);
  const excerpt = buildExcerpt(matchedField.rawText, tokens);
  return highlightSegments(excerpt, tokens);
}

let cachedDefaultIndex: readonly HandbookSearchDocument[] | null = null;

function getDefaultIndex(): readonly HandbookSearchDocument[] {
  if (!cachedDefaultIndex) {
    cachedDefaultIndex = buildHandbookSearchIndex(HANDBOOK_CATEGORIES);
  }
  return cachedDefaultIndex;
}

/**
 * Searches the Handbook index with multi-word AND matching, weighted scoring, and highlighted snippets.
 */
export function searchHandbook(
  query: string,
  index: readonly HandbookSearchDocument[] = getDefaultIndex(),
  limit = 12,
): readonly HandbookSearchHit[] {
  const tokens = tokenizeSearchQuery(query);
  if (tokens.length === 0) {
    return [];
  }

  const normalizedPhrase = query.trim().toLowerCase().replace(/\s+/g, ' ');
  const scored: { doc: HandbookSearchDocument; score: number; order: number }[] = [];

  for (let i = 0; i < index.length; i++) {
    const doc = index[i]!;
    if (!tokens.every((token) => doc.combinedLower.includes(token))) {
      continue;
    }

    let score = 0;
    if (doc.titleCombinedLower.includes(normalizedPhrase)) {
      score += WEIGHT_EXACT_PHRASE_TITLE;
    } else if (doc.combinedLower.includes(normalizedPhrase)) {
      score += WEIGHT_EXACT_PHRASE_BODY;
    }

    for (const token of tokens) {
      for (const field of doc.fields) {
        if (field.lowerText.includes(token)) {
          score += field.weight;
        }
      }
    }

    scored.push({ doc, score, order: i });
  }

  scored.sort((a, b) => b.score - a.score || a.order - b.order);

  return scored.slice(0, limit).map(({ doc, score }) => ({
    categoryId: doc.categoryId,
    categoryNumber: doc.categoryNumber,
    categoryTitle: doc.categoryTitle,
    pageId: doc.pageId,
    pageTitle: doc.pageTitle,
    sectionId: doc.sectionId,
    sectionTitle: doc.sectionTitle,
    href: doc.href,
    score,
    snippetSegments: buildSnippetSegments(doc, tokens),
  }));
}
