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

function subsectionMatches(sec: HandbookSubsection, q: string): boolean {
  if (sec.title.toLowerCase().includes(q)) return true;
  if (sec.lead && sec.lead.toLowerCase().includes(q)) return true;
  if (sec.paragraphs.some((p) => p.toLowerCase().includes(q))) return true;
  if (sec.steps && sec.steps.some((s) => s.toLowerCase().includes(q))) return true;
  if (sec.bullets && sec.bullets.some((b) => b.toLowerCase().includes(q))) return true;
  if (sec.checkpoint && sec.checkpoint.toLowerCase().includes(q)) return true;
  if (sec.diagram?.caption && sec.diagram.caption.toLowerCase().includes(q)) return true;
  if (
    sec.tables &&
    sec.tables.some(
      (t) =>
        (t.caption && t.caption.toLowerCase().includes(q)) ||
        t.headers.some((h) => h.toLowerCase().includes(q)) ||
        t.rows.some((row) => row.some((cell) => cell.toLowerCase().includes(q)))
    )
  ) {
    return true;
  }
  if (
    sec.codeSnippets &&
    sec.codeSnippets.some(
      (c) =>
        c.code.toLowerCase().includes(q) || (c.caption && c.caption.toLowerCase().includes(q))
    )
  ) {
    return true;
  }
  if (
    sec.callout &&
    (sec.callout.title.toLowerCase().includes(q) || sec.callout.text.toLowerCase().includes(q))
  ) {
    return true;
  }
  return false;
}

/**
 * Filter categories, pages, and subsections based on a client-side search query.
 * Matches category title, summary, or number; page title or summary; or subsection contents.
 */
export function filterCategories(
  categories: readonly HandbookCategory[],
  query: string
): readonly HandbookCategory[] {
  const q = query.trim().toLowerCase();
  if (!q) {
    return categories;
  }

  const categoryNumMatch = q.match(/^(?:category|cat\.?|chapter|ch\.?)\s*(\d+)$/i);
  const targetCategoryNumber = categoryNumMatch ? parseInt(categoryNumMatch[1]!, 10) : null;

  return categories
    .map((category) => {
      const categoryMatch =
        category.title.toLowerCase().includes(q) ||
        category.summary.toLowerCase().includes(q) ||
        (targetCategoryNumber !== null && category.number === targetCategoryNumber);

      if (categoryMatch) {
        return category;
      }

      const matchingPages = category.pages
        .map((page) => {
          if (
            page.title.toLowerCase().includes(q) ||
            page.summary.toLowerCase().includes(q)
          ) {
            return page;
          }

          const matchingSections = page.sections.filter((sec) => subsectionMatches(sec, q));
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
