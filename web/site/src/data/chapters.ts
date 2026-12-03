import { ARCHITECTURE_FACTORY_AGENT_PAGES } from './handbook/architecture-factory-agent';
import { ARCHITECTURE_PLATFORM_PAGES } from './handbook/architecture-platform';
import { GETTING_STARTED_CATEGORY } from './handbook/getting-started';
import { OPERATIONS_CATEGORY } from './handbook/operations';
import { REFERENCE_CATEGORY } from './handbook/reference';
import { SECURITY_CATEGORY } from './handbook/security';
import type {
  FlatHandbookPage,
  HandbookCategory,
  HandbookPage,
  HandbookSubsection,
} from './handbook/types';
import { USING_AND_CUSTOMIZING_CATEGORY } from './handbook/using-and-customizing';
import { tokenizeSearchQuery } from './handbookSearch';

export type {
  ChapterCallout,
  CodeSnippet,
  DiataxisRelation,
  FlatHandbookPage,
  HandbookCategory,
  HandbookDiagram,
  HandbookDiagramId,
  HandbookPage,
  HandbookSubsection,
  HandbookTable,
  RelatedHandbookLink,
} from './handbook/types';

export const HANDBOOK_CATEGORIES: readonly HandbookCategory[] = [
  GETTING_STARTED_CATEGORY,
  USING_AND_CUSTOMIZING_CATEGORY,
  OPERATIONS_CATEGORY,
  SECURITY_CATEGORY,
  {
    id: 'architecture',
    number: 5,
    title: 'Architecture Deep-Dive',
    summary:
      'Explore two-repo GitOps, gateway routing, durable workflows, NATS JetStream, task graphs, autonomous CI/CD, and hybrid memory.',
    pages: [...ARCHITECTURE_PLATFORM_PAGES, ...ARCHITECTURE_FACTORY_AGENT_PAGES],
  },
  REFERENCE_CATEGORY,
];

/**
 * Flattens all handbook categories into a single ordered list of pages for linear pagination.
 */
export function flattenHandbookPages(
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): readonly FlatHandbookPage[] {
  const flat: FlatHandbookPage[] = [];
  for (const category of categories) {
    for (const page of category.pages) {
      flat.push({ category, page });
    }
  }
  return flat;
}

/**
 * Resolves a categoryId and optional pageId to a valid category/page pair,
 * falling back to the category's first page or the very first page in the handbook.
 */
export function resolveHandbookRoute(
  categoryId?: string,
  pageId?: string,
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): FlatHandbookPage {
  const matchedCategory =
    (categoryId ? categories.find((cat) => cat.id === categoryId) : undefined) ?? categories[0]!;
  const matchedPage =
    (pageId ? matchedCategory.pages.find((p) => p.id === pageId) : undefined) ??
    matchedCategory.pages[0]!;
  return { category: matchedCategory, page: matchedPage };
}

/**
 * Resolves a section or page ID to its containing categoryId and pageId.
 */
export function findPageBySection(
  sectionId: string,
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): { readonly categoryId: string; readonly pageId: string } | undefined {
  const target = sectionId.toLowerCase();
  for (const category of categories) {
    for (const page of category.pages) {
      if (
        page.id.toLowerCase() === target ||
        page.sections.some((sec) => sec.id.toLowerCase() === target)
      ) {
        return { categoryId: category.id, pageId: page.id };
      }
    }
  }
  return undefined;
}

function collectSubsectionText(sec: HandbookSubsection): string {
  const parts: string[] = [sec.title];
  if (sec.lead) parts.push(sec.lead);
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
      if (t.caption) parts.push(t.caption);
      for (const h of t.headers) parts.push(h);
      for (const row of t.rows) {
        for (const cell of row) parts.push(cell);
      }
    }
  }
  if (sec.codeSnippets) {
    for (const c of sec.codeSnippets) {
      parts.push(c.code);
      if (c.caption) parts.push(c.caption);
    }
  }
  if (sec.callout) {
    parts.push(sec.callout.title, sec.callout.text);
  }
  return parts.join('\n').toLowerCase();
}

function subsectionMatches(
  sec: HandbookSubsection,
  tokens: readonly string[],
  contextText = '',
): boolean {
  if (tokens.length === 0) return true;
  const combined = contextText
    ? `${contextText}\n${collectSubsectionText(sec)}`
    : collectSubsectionText(sec);
  return tokens.every((token) => combined.includes(token));
}

/**
 * Filter categories, pages, and subsections based on a client-side search query.
 * Supports multi-word AND matching across category, page, and subsection content,
 * as well as category/chapter number queries.
 */
export function filterCategories(
  categories: readonly HandbookCategory[],
  query: string
): readonly HandbookCategory[] {
  const q = query.trim().toLowerCase();
  const tokens = tokenizeSearchQuery(q);
  if (tokens.length === 0) {
    return categories;
  }

  const categoryNumMatch = q.match(/^(?:category|cat\.?|chapter|ch\.?)\s*(\d+)$/i);
  if (categoryNumMatch) {
    const targetCategoryNumber = parseInt(categoryNumMatch[1]!, 10);
    return categories.filter((category) => category.number === targetCategoryNumber);
  }

  return categories
    .map((category) => {
      const categoryText = `${category.title}\n${category.summary}`.toLowerCase();
      if (tokens.every((token) => categoryText.includes(token))) {
        return category;
      }

      const matchingPages = category.pages
        .map((page) => {
          const pageContextText = `${categoryText}\n${page.title}\n${page.summary}`.toLowerCase();
          if (tokens.every((token) => pageContextText.includes(token))) {
            return page;
          }

          const matchingSections = page.sections.filter((sec) =>
            subsectionMatches(sec, tokens, pageContextText)
          );
          if (matchingSections.length > 0) {
            return {
              ...page,
              sections: matchingSections,
            };
          }

          return null;
        })
        .filter((p): p is HandbookPage => p !== null);

      if (matchingPages.length > 0) {
        return {
          ...category,
          pages: matchingPages,
        };
      }

      return null;
    })
    .filter((cat): cat is HandbookCategory => cat !== null);
}
