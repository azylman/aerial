import { type ChangeEvent, useEffect, useRef, useState } from 'react';
import { cn, useCopyToClipboard } from '@aerial/ui';
import {
  type ChapterCallout,
  type CodeSnippet,
  type DiataxisRelation,
  filterCategories,
  type FlatHandbookPage,
  flattenHandbookPages,
  HANDBOOK_CATEGORIES,
  type HandbookCategory,
  type HandbookDiagram,
  type HandbookDiagramId,
  type HandbookPage,
  type HandbookSubsection,
  type HandbookTable,
  type RelatedHandbookLink,
  resolveHandbookRoute,
} from '../data/chapters';
import { HandbookDiagramView } from './HandbookDiagrams';
import { HighlightedCode, RichInlineText } from './HandbookRichText';

export { filterCategories, flattenHandbookPages, HANDBOOK_CATEGORIES, resolveHandbookRoute };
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
};

function isPreActionCallout(callout: ChapterCallout): boolean {
  return callout.type === 'warning' || callout.type === 'important';
}

const CALLOUT_VARIANT_CLASSES: Record<ChapterCallout['type'], string> = {
  note: 'border-l-info bg-[rgb(var(--ae-info-rgb)/0.08)]',
  tip: 'border-l-ok bg-[rgb(var(--ae-ok-rgb)/0.08)]',
  warning: 'border-l-warn bg-[rgb(var(--ae-warn-rgb)/0.08)]',
  important: 'border-l-accent bg-[rgb(var(--ae-accent-rgb)/0.08)]',
};

const CALLOUT_ICON_CLASSES: Record<ChapterCallout['type'], string> = {
  note: 'text-info',
  tip: 'text-ok',
  warning: 'text-warn',
  important: 'text-accent',
};

function CalloutIcon({ type }: { readonly type: ChapterCallout['type'] }) {
  const iconClass = cn('size-4 shrink-0', CALLOUT_ICON_CLASSES[type]);
  if (type === 'tip') {
    return (
      <svg className={iconClass} viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path
          d="M8 1.75a4.25 4.25 0 0 0-2.25 7.85V11a1 1 0 0 0 1 1h2.5a1 1 0 0 0 1-1V9.6A4.25 4.25 0 0 0 8 1.75ZM6.5 13.75h3"
          stroke="currentColor"
          strokeWidth="1.4"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (type === 'warning') {
    return (
      <svg className={iconClass} viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path
          d="M8 2.25 14 13.25H2L8 2.25ZM8 6.5v3.25M8 11.5h.01"
          stroke="currentColor"
          strokeWidth="1.4"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (type === 'important') {
    return (
      <svg className={iconClass} viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <circle cx="8" cy="8" r="6" stroke="currentColor" strokeWidth="1.4" />
        <path
          d="M8 5v3.5M8 11h.01"
          stroke="currentColor"
          strokeWidth="1.5"
          strokeLinecap="round"
        />
      </svg>
    );
  }
  return (
    <svg className={iconClass} viewBox="0 0 16 16" fill="none" aria-hidden="true">
      <circle cx="8" cy="8" r="6" stroke="currentColor" strokeWidth="1.4" />
      <path
        d="M8 7.25v3.5M8 5h.01"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
      />
    </svg>
  );
}

function renderCallout(sectionId: string, callout: ChapterCallout) {
  return (
    <div
      className={cn(
        'my-6 rounded-lg border-[0.5px] border-l-4 border-[var(--ae-glass-hairline)] px-5 py-4 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md',
        CALLOUT_VARIANT_CLASSES[callout.type]
      )}
      data-testid={`callout-${sectionId}`}
    >
      <div className="mb-[0.35rem] flex items-center gap-[0.45rem] text-sm font-bold text-ink">
        <CalloutIcon type={callout.type} />
        <span>{callout.title}</span>
      </div>
      <div className="text-sm leading-[1.55] text-ink-muted">
        <RichInlineText text={callout.text} />
      </div>
    </div>
  );
}

export interface HandbookViewProps {
  readonly categoryId?: string | undefined;
  readonly pageId?: string | undefined;
  readonly categories?: readonly HandbookCategory[] | undefined;
}

export function HandbookView({
  categoryId,
  pageId,
  categories = HANDBOOK_CATEGORIES,
}: HandbookViewProps) {
  const [searchQuery, setSearchQuery] = useState('');
  const [activeSectionId, setActiveSectionId] = useState<string | null>(null);
  const { copy, isCopied: isSnippetCopied, isFailed: isSnippetFailed } = useCopyToClipboard<string>(2500);
  const prevRouteKeyRef = useRef<string>(`${categoryId ?? ''}/${pageId ?? ''}`);

  useEffect(() => {
    const nextRouteKey = `${categoryId ?? ''}/${pageId ?? ''}`;
    if (prevRouteKeyRef.current !== nextRouteKey) {
      prevRouteKeyRef.current = nextRouteKey;
      setSearchQuery('');
    }
  }, [categoryId, pageId]);

  const handleCopy = async (key: string, code: string) => {
    await copy(code, key);
  };

  const handleSearchChange = (event: ChangeEvent<HTMLInputElement>) => {
    setSearchQuery(event.target.value);
  };

  const handleClearSearch = () => {
    setSearchQuery('');
  };

  const handleTocClick = (event: React.MouseEvent<HTMLAnchorElement>, sectionId: string) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) {
      return;
    }
    event.preventDefault();
    setActiveSectionId(sectionId);
    const target = document.getElementById(`section-${sectionId}`);
    if (target && typeof target.scrollIntoView === 'function') {
      target.scrollIntoView({ behavior: 'smooth' });
    }
  };

  const filteredCategories = filterCategories(categories, searchQuery);
  const filteredFlatPages = flattenHandbookPages(filteredCategories);
  const resolved = resolveHandbookRoute(categoryId, pageId, categories);

  // If a search query is active, display matching subsections of the active page if present,
  // or fall back to the first matching page in the filtered list.
  const activeFiltered = filteredFlatPages.find(
    (entry) => entry.category.id === resolved.category.id && entry.page.id === resolved.page.id
  );
  const displayEntry =
    activeFiltered || (filteredFlatPages.length > 0 ? filteredFlatPages[0]! : resolved);
  const { category: displayCategory, page: displayPage } = displayEntry;

  // Linear pagination across all pages in canonical order (spanning category boundaries)
  const canonicalFlatPages = flattenHandbookPages(categories);
  const canonicalIndex = canonicalFlatPages.findIndex(
    (entry) => entry.category.id === displayCategory.id && entry.page.id === displayPage.id
  );
  const prevEntry = canonicalIndex > 0 ? canonicalFlatPages[canonicalIndex - 1] : null;
  const nextEntry =
    canonicalIndex < canonicalFlatPages.length - 1
      ? canonicalFlatPages[canonicalIndex + 1]
      : null;

  const showToc =
    displayPage.sections.length > 1 ||
    (displayPage.sections.length === 1 && displayPage.sections[0]!.title !== displayPage.title);

  const sectionIdsKey = displayPage.sections.map((s) => s.id).join('|');
  useEffect(() => {
    setActiveSectionId(displayPage.sections[0]?.id ?? null);
    if (!showToc || typeof IntersectionObserver === 'undefined') {
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries.find((entry) => entry.isIntersecting);
        if (visible?.target.id.startsWith('section-')) {
          setActiveSectionId(visible.target.id.slice('section-'.length));
        }
      },
      { rootMargin: '-80px 0px -65% 0px', threshold: 0 }
    );
    for (const sec of displayPage.sections) {
      const el = document.getElementById(`section-${sec.id}`);
      if (el) observer.observe(el);
    }
    return () => observer.disconnect();
  }, [displayCategory.id, displayPage.id, sectionIdsKey, showToc]);

  const currentActiveSection = activeSectionId ?? displayPage.sections[0]?.id ?? null;

  return (
    <section data-testid="handbook-view">
      <div
        className={cn(
          'grid grid-cols-1 items-start gap-8 min-[901px]:grid-cols-[320px_1fr]',
          showToc &&
            'xl:grid-cols-[280px_minmax(0,1fr)_200px] xl:gap-6 min-[1440px]:grid-cols-[320px_minmax(0,1fr)_220px] min-[1440px]:gap-8'
        )}
      >
        {/* Sticky 2-Level Sidebar Navigation */}
        <aside
          className="static max-h-none overflow-y-visible rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md [scrollbar-color:var(--ae-border)_transparent] [scrollbar-width:thin] min-[901px]:sticky min-[901px]:top-[7.25rem] min-[901px]:max-h-[calc(100vh-8.5rem)] min-[901px]:overflow-y-auto [&::-webkit-scrollbar-thumb]:rounded-full [&::-webkit-scrollbar-thumb]:bg-border [&::-webkit-scrollbar-track]:bg-transparent [&::-webkit-scrollbar]:w-1.5"
          aria-label="Docs navigation"
        >
          <div className="mb-3 border-b border-border pb-2 text-xs font-bold uppercase tracking-[0.08em] text-ink-muted">
            Deep-Dive Docs
          </div>

          <div className="relative mb-4">
            <input
              type="search"
              className="box-border w-full rounded-md border border-border bg-canvas py-2 pr-8 pl-3 text-[0.8125rem] text-ink focus:border-accent focus:outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
              placeholder="Search docs topics..."
              aria-label="Search docs"
              value={searchQuery}
              onChange={handleSearchChange}
              data-testid="handbook-search-input"
            />
            {searchQuery && (
              <button
                type="button"
                className="absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer border-none bg-transparent p-1 text-sm leading-none text-ink-muted hover:text-ink"
                onClick={handleClearSearch}
                aria-label="Clear search"
                data-testid="handbook-clear-search-btn"
              >
                ✕
              </button>
            )}
          </div>

          {searchQuery && (
            <div
              className="mb-3 text-xs font-semibold text-accent"
              data-testid="search-results-count"
            >
              {filteredFlatPages.length === 1
                ? '1 page matches'
                : `${filteredFlatPages.length} pages match`}
            </div>
          )}

          {filteredCategories.length === 0 ? (
            <div
              className="px-2 py-6 text-center text-sm text-ink-muted"
              role="status"
              data-testid="empty-search-state"
            >
              No topics match &quot;{searchQuery}&quot;.
            </div>
          ) : (
            <div className="flex flex-col gap-4" data-testid="handbook-nav-list">
              {filteredCategories.map((cat) => (
                <div
                  key={cat.id}
                  className="handbook-category-group flex flex-col gap-1"
                  data-testid={`handbook-category-${cat.id}`}
                >
                  <div className="flex items-center gap-[0.35rem] px-[0.35rem] py-1 text-xs font-bold uppercase tracking-[0.06em] text-ink">
                    <span>{cat.number}.</span>
                    <span>{cat.title}</span>
                  </div>
                  <ul className="ml-[0.35rem] flex list-none flex-col gap-[0.15rem] border-l border-border pl-2">
                    {cat.pages.map((page) => {
                      const isActive =
                        cat.id === displayCategory.id && page.id === displayPage.id;
                      return (
                        <li key={page.id}>
                          <a
                            href={`#/docs/${cat.id}/${page.id}`}
                            className={cn(
                              'handbook-nav-link flex items-center gap-2 rounded-md px-[0.6rem] py-[0.4rem] text-[0.8125rem] no-underline transition-[color,background-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline',
                              isActive
                                ? 'active bg-surface-elevated font-semibold text-accent'
                                : 'font-medium text-ink-muted'
                            )}
                            aria-current={isActive ? 'page' : undefined}
                            onClick={handleClearSearch}
                            data-testid={`handbook-nav-link-${cat.id}-${page.id}`}
                          >
                            {page.title}
                          </a>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              ))}
            </div>
          )}
        </aside>

        {/* Main Article Content */}
        <article
          className="rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md sm:p-10"
          data-testid="handbook-article"
        >
          <div
            className="mb-4 inline-block rounded-md border border-border bg-surface-elevated px-[0.65rem] py-1 font-mono text-[0.8125rem] font-semibold text-accent"
            data-testid="handbook-category-badge"
          >
            {displayCategory.number}. {displayCategory.title.toUpperCase()}
          </div>
          <h1 className="mb-6 text-[2rem] font-extrabold leading-[1.25] text-ink">
            {displayPage.title}
          </h1>
          <div className="leading-[1.7] text-ink [&_p]:mb-5">
            <p>
              <RichInlineText text={displayPage.summary} />
            </p>

            {/* Optional Inline Section Table of Contents (shown below 1280px) */}
            {showToc && (
              <nav
                className="my-6 mb-10 rounded-lg border border-border bg-canvas px-6 py-5 xl:hidden"
                aria-label="Section table of contents"
              >
                <div className="mb-3 text-xs font-bold uppercase tracking-[0.08em] text-accent">
                  On This Page
                </div>
                <ul className="m-0 flex list-none flex-col gap-[0.4rem] p-0">
                  {displayPage.sections.map((sec) => (
                    <li key={sec.id}>
                      <a
                        href={`#/docs/${displayCategory.id}/${displayPage.id}#section-${sec.id}`}
                        className={cn(
                          'text-sm no-underline transition-[color] duration-150 ease-out hover:text-ink hover:underline',
                          currentActiveSection === sec.id
                            ? 'active font-semibold text-accent'
                            : 'text-ink-muted'
                        )}
                        onClick={(e) => handleTocClick(e, sec.id)}
                      >
                        {sec.title}
                      </a>
                    </li>
                  ))}
                </ul>
              </nav>
            )}

            {/* Render Page Subsections */}
            <div>
              {displayPage.sections.map((sec) => (
                <section
                  key={sec.id}
                  id={`section-${sec.id}`}
                  className="mt-10 scroll-mt-[7.5rem] border-t border-border pt-8 first-of-type:mt-8 first-of-type:border-t-0 first-of-type:pt-0"
                  aria-labelledby={`heading-${sec.id}`}
                  data-testid={`section-${sec.id}`}
                >
                  <h2
                    id={`heading-${sec.id}`}
                    className="mb-4 text-2xl font-bold leading-[1.3] text-ink"
                  >
                    {sec.title}
                  </h2>

                  {sec.lead && (
                    <p className="mb-5 text-[1.05rem] font-medium leading-[1.6] text-ink">
                      <RichInlineText text={sec.lead} />
                    </p>
                  )}

                  {sec.diagram && <HandbookDiagramView diagram={sec.diagram} />}

                  {sec.paragraphs.map((p, idx) => (
                    <p key={idx}>
                      <RichInlineText text={p} />
                    </p>
                  ))}

                  {sec.callout &&
                    isPreActionCallout(sec.callout) &&
                    renderCallout(sec.id, sec.callout)}

                  {sec.steps && sec.steps.length > 0 && (
                    <ol className="section-steps m-0 my-5 mb-7 list-none p-0 leading-[1.65] text-ink [counter-reset:handbook-step] [&>li]:relative [&>li]:pb-[1.1rem] [&>li]:pl-10 [&>li]:[counter-increment:handbook-step] [&>li:last-child]:pb-0 [&>li]:before:absolute [&>li]:before:top-[0.1rem] [&>li]:before:left-0 [&>li]:before:inline-flex [&>li]:before:size-[1.65rem] [&>li]:before:items-center [&>li]:before:justify-center [&>li]:before:rounded-full [&>li]:before:border [&>li]:before:border-[rgb(var(--ae-accent-rgb)/0.45)] [&>li]:before:bg-[rgb(var(--ae-accent-rgb)/0.14)] [&>li]:before:font-mono [&>li]:before:text-xs [&>li]:before:font-bold [&>li]:before:text-accent [&>li]:before:content-[counter(handbook-step)] [&>li:not(:last-child)]:after:absolute [&>li:not(:last-child)]:after:top-[1.9rem] [&>li:not(:last-child)]:after:bottom-[0.15rem] [&>li:not(:last-child)]:after:left-[0.8rem] [&>li:not(:last-child)]:after:w-[1.5px] [&>li:not(:last-child)]:after:bg-border [&>li:not(:last-child)]:after:content-['']">
                      {sec.steps.map((step, idx) => (
                        <li key={idx}>
                          <RichInlineText text={step} />
                        </li>
                      ))}
                    </ol>
                  )}

                  {sec.bullets && sec.bullets.length > 0 && (
                    <ul className="section-bullets my-4 mb-6 ml-6 list-disc leading-[1.65] text-ink [&>li]:mb-2">
                      {sec.bullets.map((bullet, idx) => (
                        <li key={idx}>
                          <RichInlineText text={bullet} boldLeadIn />
                        </li>
                      ))}
                    </ul>
                  )}

                  {sec.tables &&
                    sec.tables.length > 0 &&
                    sec.tables.map((table, tIdx) => (
                      <div
                        key={tIdx}
                        className="my-6 overflow-x-auto rounded-[0.625rem] border border-border bg-canvas"
                        data-testid={`table-${sec.id}-${tIdx}`}
                      >
                        <table className="w-full border-collapse text-left text-sm leading-[1.5] [&_caption]:border-b [&_caption]:border-border [&_caption]:bg-surface-elevated [&_caption]:px-4 [&_caption]:py-[0.65rem] [&_caption]:text-left [&_caption]:text-xs [&_caption]:font-bold [&_caption]:uppercase [&_caption]:tracking-[0.06em] [&_caption]:text-ink-muted [&_caption]:[caption-side:top] [&_tbody_tr:hover]:bg-[rgb(var(--ae-surface-elevated-rgb)/0.45)] [&_tbody_tr:last-child_td]:border-b-0 [&_td]:border-b [&_td]:border-border [&_td]:px-[0.9rem] [&_td]:py-[0.65rem] [&_td]:align-top [&_th]:border-b [&_th]:border-border [&_th]:px-[0.9rem] [&_th]:py-[0.65rem] [&_th]:align-top [&_thead_th]:whitespace-nowrap [&_thead_th]:bg-surface-elevated [&_thead_th]:font-bold [&_thead_th]:text-ink">
                          {table.caption && (
                            <caption>
                              <RichInlineText text={table.caption} />
                            </caption>
                          )}
                          <thead>
                            <tr>
                              {table.headers.map((header, hIdx) => (
                                <th key={hIdx} scope="col">
                                  <RichInlineText text={header} />
                                </th>
                              ))}
                            </tr>
                          </thead>
                          <tbody>
                            {table.rows.map((row, rIdx) => (
                              <tr key={rIdx}>
                                {row.map((cell, cIdx) => (
                                  <td key={cIdx}>
                                    <RichInlineText text={cell} />
                                  </td>
                                ))}
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    ))}

                  {sec.codeSnippets && sec.codeSnippets.length > 0 && (
                    <div className="my-5">
                      {sec.codeSnippets.map((snippet, idx) => {
                        const snippetKey = `${sec.id}-${idx}`;
                        const isCopied = isSnippetCopied(snippetKey);
                        const isFailed = isSnippetFailed(snippetKey);

                        return (
                          <div
                            key={idx}
                            className="overflow-hidden rounded-lg border border-border bg-canvas"
                            data-testid={`code-block-${snippetKey}`}
                          >
                            <div className="flex items-center justify-between border-b border-border bg-[rgb(var(--ae-surface-elevated-rgb)/0.5)] px-[0.85rem] py-[0.4rem] font-mono text-xs text-ink-muted">
                              <span>{snippet.caption || snippet.language || 'bash'}</span>
                              <button
                                type="button"
                                className={cn(
                                  'inline-flex cursor-pointer items-center gap-2 rounded-md border px-[0.85rem] py-2 text-[0.8125rem] font-semibold transition-[background-color,border-color,color] duration-150 ease-out',
                                  isCopied
                                    ? 'copied border-ok bg-ok text-canvas'
                                    : isFailed
                                      ? 'failed border-danger bg-surface-elevated text-danger'
                                      : 'border-border bg-surface-elevated text-ink hover:border-accent hover:text-accent'
                                )}
                                onClick={() => handleCopy(snippetKey, snippet.code)}
                                aria-label={`Copy code for ${sec.title}`}
                                data-testid={`copy-btn-${snippetKey}`}
                              >
                                <span aria-hidden="true">
                                  {isCopied ? '✓' : isFailed ? '⚠️' : '📋'}
                                </span>
                                <span>
                                  {isCopied
                                    ? 'Copied to Clipboard!'
                                    : isFailed
                                      ? 'Copy failed, select manually'
                                      : 'Copy Code'}
                                </span>
                              </button>
                            </div>
                            <pre className="overflow-x-auto p-5 font-mono text-sm leading-[1.6] text-ink">
                              <HighlightedCode code={snippet.code} language={snippet.language} />
                            </pre>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {sec.checkpoint && (
                    <div
                      className="my-5 mb-6 rounded-lg border-[0.5px] border-l-4 border-[rgb(var(--ae-ok-rgb)/0.35)] border-l-ok bg-[rgb(var(--ae-ok-rgb)/0.08)] px-[1.15rem] py-[0.9rem] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md"
                      data-testid={`checkpoint-${sec.id}`}
                    >
                      <div className="mb-[0.35rem] flex items-center gap-[0.45rem] text-[0.8125rem] font-bold uppercase tracking-[0.05em] text-ok">
                        <svg
                          className="size-4 shrink-0"
                          viewBox="0 0 16 16"
                          fill="none"
                          aria-hidden="true"
                        >
                          <circle cx="8" cy="8" r="6.5" stroke="currentColor" strokeWidth="1.4" />
                          <path
                            d="M5.25 8.25 7.1 10.1 10.9 6.1"
                            stroke="currentColor"
                            strokeWidth="1.5"
                            strokeLinecap="round"
                            strokeLinejoin="round"
                          />
                        </svg>
                        <span>Expected Result</span>
                      </div>
                      <div className="text-sm leading-[1.55] text-ink">
                        <RichInlineText text={sec.checkpoint} />
                      </div>
                    </div>
                  )}

                  {sec.callout &&
                    !isPreActionCallout(sec.callout) &&
                    renderCallout(sec.id, sec.callout)}
                </section>
              ))}
            </div>
          </div>

          {displayPage.relatedPages && displayPage.relatedPages.length > 0 && (
            <nav
              className="mt-10 rounded-lg border border-border bg-canvas px-6 py-5"
              aria-label="Related docs pages"
              data-testid="handbook-related"
            >
              <div className="mb-3 text-xs font-bold uppercase tracking-[0.08em] text-accent">
                Related Pages
              </div>
              <ul className="m-0 flex list-none flex-wrap gap-[0.6rem] p-0">
                {displayPage.relatedPages.map((link) => (
                  <li key={`${link.categoryId}/${link.pageId}`}>
                    <a
                      href={`#/docs/${link.categoryId}/${link.pageId}`}
                      className="inline-flex items-center gap-2 rounded-md border border-border bg-surface px-3 py-[0.4rem] text-sm font-medium text-ink no-underline transition-[border-color,color,background-color] duration-150 ease-out hover:border-accent hover:bg-surface-elevated hover:text-accent hover:no-underline"
                      onClick={handleClearSearch}
                      data-testid={`related-link-${link.categoryId}-${link.pageId}`}
                    >
                      <span>{link.label}</span>
                      {link.relation && (
                        <span className="handbook-relation-badge rounded border border-border bg-surface-elevated px-[0.4rem] py-[0.1rem] font-mono text-[0.6875rem] font-semibold uppercase tracking-[0.04em] text-ink-muted">
                          {link.relation}
                        </span>
                      )}
                    </a>
                  </li>
                ))}
              </ul>
            </nav>
          )}

          {/* Linear Prev/Next Page Pagination */}
          <nav
            className="mt-12 flex justify-between gap-4 border-t border-border pt-6"
            aria-label="Page pagination"
          >
            {prevEntry ? (
              <a
                href={`#/docs/${prevEntry.category.id}/${prevEntry.page.id}`}
                className="inline-flex items-center gap-2 rounded-lg border border-border bg-surface px-6 py-3 font-bold text-ink no-underline transition-[background-color,border-color,color] duration-150 ease-out hover:border-accent hover:bg-surface-elevated hover:text-accent hover:no-underline"
                aria-label="Previous page"
                onClick={handleClearSearch}
                data-testid="prev-page-btn"
              >
                ← {prevEntry.page.title}
              </a>
            ) : (
              <div />
            )}
            {nextEntry ? (
              <a
                href={`#/docs/${nextEntry.category.id}/${nextEntry.page.id}`}
                className="inline-flex items-center gap-2 rounded-lg border border-border bg-surface px-6 py-3 font-bold text-ink no-underline transition-[background-color,border-color,color] duration-150 ease-out hover:border-accent hover:bg-surface-elevated hover:text-accent hover:no-underline"
                aria-label="Next page"
                onClick={handleClearSearch}
                data-testid="next-page-btn"
              >
                {nextEntry.page.title} →
              </a>
            ) : (
              <div />
            )}
          </nav>
        </article>

        {/* Sticky Right-Hand On This Page Rail (desktop >= 1280px) */}
        {showToc && (
          <aside
            className="hidden xl:sticky xl:top-[7.25rem] xl:block xl:max-h-[calc(100vh-8.5rem)] xl:overflow-y-auto xl:border-l xl:border-border xl:px-[0.9rem] xl:py-3"
            aria-label="On this page"
            data-testid="handbook-toc-rail"
          >
            <div className="mb-[0.65rem] text-[0.7rem] font-bold uppercase tracking-[0.08em] text-ink-muted">
              On This Page
            </div>
            <ul className="m-0 flex list-none flex-col gap-[0.35rem] p-0">
              {displayPage.sections.map((sec) => {
                const isActive = currentActiveSection === sec.id;
                return (
                  <li key={sec.id}>
                    <a
                      href={`#/docs/${displayCategory.id}/${displayPage.id}#section-${sec.id}`}
                      className={cn(
                        'block border-l-2 px-2 py-[0.2rem] text-[0.8rem] leading-[1.35] no-underline transition-[color,border-color] duration-150 ease-out hover:text-ink hover:no-underline',
                        isActive
                          ? 'active border-l-accent font-semibold text-accent'
                          : 'border-l-transparent text-ink-muted'
                      )}
                      aria-current={isActive ? 'location' : undefined}
                      onClick={(e) => handleTocClick(e, sec.id)}
                    >
                      {sec.title}
                    </a>
                  </li>
                );
              })}
            </ul>
          </aside>
        )}
      </div>
    </section>
  );
}
