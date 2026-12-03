import { type ChangeEvent, useEffect, useRef, useState } from 'react';
import {
  type ChapterCallout,
  type CodeSnippet,
  type DiataxisRelation,
  filterCategories,
  type FlatHandbookPage,
  flattenHandbookPages,
  HANDBOOK_CATEGORIES,
  type HandbookCategory,
  type HandbookPage,
  type HandbookSubsection,
  type RelatedHandbookLink,
  resolveHandbookRoute,
} from '../data/chapters';

export { filterCategories, flattenHandbookPages, HANDBOOK_CATEGORIES, resolveHandbookRoute };
export type {
  ChapterCallout,
  CodeSnippet,
  DiataxisRelation,
  FlatHandbookPage,
  HandbookCategory,
  HandbookPage,
  HandbookSubsection,
  RelatedHandbookLink,
};

function isPreActionCallout(callout: ChapterCallout): boolean {
  return callout.type === 'warning' || callout.type === 'important';
}

function renderCallout(sectionId: string, callout: ChapterCallout) {
  return (
    <div className={`handbook-callout callout-${callout.type}`} data-testid={`callout-${sectionId}`}>
      <div className="callout-title">{callout.title}</div>
      <div className="callout-text">{callout.text}</div>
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
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [copyFailedKey, setCopyFailedKey] = useState<string | null>(null);
  const copyTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const prevRouteKeyRef = useRef<string>(`${categoryId ?? ''}/${pageId ?? ''}`);

  useEffect(() => {
    const nextRouteKey = `${categoryId ?? ''}/${pageId ?? ''}`;
    if (prevRouteKeyRef.current !== nextRouteKey) {
      prevRouteKeyRef.current = nextRouteKey;
      setSearchQuery('');
    }
  }, [categoryId, pageId]);

  useEffect(() => {
    return () => {
      if (copyTimeoutRef.current) {
        clearTimeout(copyTimeoutRef.current);
      }
    };
  }, []);

  const handleCopy = async (key: string, code: string) => {
    if (copyTimeoutRef.current) {
      clearTimeout(copyTimeoutRef.current);
      copyTimeoutRef.current = null;
    }
    try {
      if (!navigator.clipboard?.writeText) {
        throw new Error('Clipboard API not available');
      }
      await navigator.clipboard.writeText(code);
      setCopyFailedKey(null);
      setCopiedKey(key);
      copyTimeoutRef.current = setTimeout(() => {
        setCopiedKey(null);
        copyTimeoutRef.current = null;
      }, 2500);
    } catch {
      setCopiedKey(null);
      setCopyFailedKey(key);
      copyTimeoutRef.current = setTimeout(() => {
        setCopyFailedKey(null);
        copyTimeoutRef.current = null;
      }, 2500);
    }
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

  return (
    <section className="handbook-view" data-testid="handbook-view">
      <div className="handbook-container">
        {/* Sticky 2-Level Sidebar Navigation */}
        <aside className="handbook-sidebar" aria-label="Handbook navigation">
          <div className="handbook-sidebar-title">Deep-Dive Handbook</div>

          <div className="handbook-search-box">
            <input
              type="search"
              className="handbook-search-input"
              placeholder="Search handbook topics..."
              aria-label="Search handbook"
              value={searchQuery}
              onChange={handleSearchChange}
              data-testid="handbook-search-input"
            />
            {searchQuery && (
              <button
                type="button"
                className="handbook-clear-btn"
                onClick={handleClearSearch}
                aria-label="Clear search"
                data-testid="handbook-clear-search-btn"
              >
                ✕
              </button>
            )}
          </div>

          {searchQuery && (
            <div className="handbook-search-count" data-testid="search-results-count">
              {filteredFlatPages.length === 1
                ? '1 page matches'
                : `${filteredFlatPages.length} pages match`}
            </div>
          )}

          {filteredCategories.length === 0 ? (
            <div className="handbook-empty-search" role="status" data-testid="empty-search-state">
              No topics match &quot;{searchQuery}&quot;.
            </div>
          ) : (
            <div className="handbook-nav-groups" data-testid="handbook-nav-list">
              {filteredCategories.map((cat) => (
                <div
                  key={cat.id}
                  className="handbook-category-group"
                  data-testid={`handbook-category-${cat.id}`}
                >
                  <div className="handbook-category-heading">
                    <span>{cat.number}.</span>
                    <span>{cat.title}</span>
                  </div>
                  <ul className="handbook-page-list">
                    {cat.pages.map((page) => {
                      const isActive =
                        cat.id === displayCategory.id && page.id === displayPage.id;
                      return (
                        <li key={page.id}>
                          <a
                            href={`#/docs/${cat.id}/${page.id}`}
                            className={`handbook-nav-link ${isActive ? 'active' : ''}`}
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
        <article className="handbook-content" data-testid="handbook-article">
          <div className="chapter-badge" data-testid="handbook-category-badge">
            {displayCategory.number}. {displayCategory.title.toUpperCase()}
          </div>
          <h1 className="chapter-heading">{displayPage.title}</h1>
          <div className="chapter-body">
            <p className="chapter-summary">{displayPage.summary}</p>

            {/* Optional Section Table of Contents */}
            {showToc && (
              <nav className="section-toc" aria-label="Section table of contents">
                <div className="section-toc-title">On This Page</div>
                <ul className="section-toc-list">
                  {displayPage.sections.map((sec) => (
                    <li key={sec.id}>
                      <a
                        href={`#/docs/${displayCategory.id}/${displayPage.id}#section-${sec.id}`}
                        className="section-toc-link"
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
            <div className="handbook-sections-stream">
              {displayPage.sections.map((sec) => (
                <section
                  key={sec.id}
                  id={`section-${sec.id}`}
                  className="handbook-section"
                  aria-labelledby={`heading-${sec.id}`}
                  data-testid={`section-${sec.id}`}
                >
                  <h2 id={`heading-${sec.id}`} className="section-heading">
                    {sec.title}
                  </h2>

                  {sec.lead && <p className="section-lead">{sec.lead}</p>}

                  {sec.paragraphs.map((p, idx) => (
                    <p key={idx}>{p}</p>
                  ))}

                  {sec.callout &&
                    isPreActionCallout(sec.callout) &&
                    renderCallout(sec.id, sec.callout)}

                  {sec.steps && sec.steps.length > 0 && (
                    <ol className="section-steps">
                      {sec.steps.map((step, idx) => (
                        <li key={idx}>{step}</li>
                      ))}
                    </ol>
                  )}

                  {sec.bullets && sec.bullets.length > 0 && (
                    <ul className="section-bullets">
                      {sec.bullets.map((bullet, idx) => (
                        <li key={idx}>{bullet}</li>
                      ))}
                    </ul>
                  )}

                  {sec.codeSnippets && sec.codeSnippets.length > 0 && (
                    <div className="handbook-code-wrapper">
                      {sec.codeSnippets.map((snippet, idx) => {
                        const snippetKey = `${sec.id}-${idx}`;
                        const isCopied = copiedKey === snippetKey;
                        const isFailed = copyFailedKey === snippetKey;

                        return (
                          <div
                            key={idx}
                            className="terminal-code-block"
                            data-testid={`code-block-${snippetKey}`}
                          >
                            <div className="terminal-shell-bar">
                              <span className="shell-lang">
                                {snippet.caption || snippet.language || 'bash'}
                              </span>
                              <button
                                type="button"
                                className={`copy-code-btn ${isCopied ? 'copied' : ''} ${
                                  isFailed ? 'failed' : ''
                                }`}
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
                            <pre>
                              <code>{snippet.code}</code>
                            </pre>
                          </div>
                        );
                      })}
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
              className="handbook-related"
              aria-label="Related handbook pages"
              data-testid="handbook-related"
            >
              <div className="handbook-related-title">Related Pages</div>
              <ul className="handbook-related-list">
                {displayPage.relatedPages.map((link) => (
                  <li key={`${link.categoryId}/${link.pageId}`}>
                    <a
                      href={`#/docs/${link.categoryId}/${link.pageId}`}
                      className="handbook-related-link"
                      onClick={handleClearSearch}
                      data-testid={`related-link-${link.categoryId}-${link.pageId}`}
                    >
                      <span>{link.label}</span>
                      {link.relation && (
                        <span className={`handbook-relation-badge relation-${link.relation}`}>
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
          <nav className="chapter-nav-buttons" aria-label="Page pagination">
            {prevEntry ? (
              <a
                href={`#/docs/${prevEntry.category.id}/${prevEntry.page.id}`}
                className="btn-secondary"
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
                className="btn-secondary"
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
      </div>
    </section>
  );
}
