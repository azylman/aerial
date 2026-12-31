import { useEffect, useState } from 'react';
import {
  Badge,
  Banner,
  type BannerTone,
  Card,
  cn,
  CodeBlock,
  Heading,
  Icon,
  IconBadge,
  Link,
  Sidebar,
  Table,
  Text,
} from '@aerial/ui';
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
import { HighlightedTokens, RichInlineText } from './HandbookRichText';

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

const CALLOUT_TONE_MAP: Record<ChapterCallout['type'], BannerTone> = {
  note: 'info',
  tip: 'ok',
  warning: 'warn',
  important: 'accent',
};

function renderCallout(sectionId: string, callout: ChapterCallout) {
  return (
    <Banner
      tone={CALLOUT_TONE_MAP[callout.type]}
      role="note"
      title={callout.title}
      className="my-6"
      data-testid={`callout-${sectionId}`}
    >
      <Text as="div" tone="muted">
        <RichInlineText text={callout.text} />
      </Text>
    </Banner>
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
  const [activeSectionId, setActiveSectionId] = useState<string | null>(null);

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

  const { category: displayCategory, page: displayPage } = resolveHandbookRoute(
    categoryId,
    pageId,
    categories
  );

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
      observer.observe(document.getElementById(`section-${sec.id}`)!);
    }
    return () => observer.disconnect();
  }, [displayCategory.id, displayPage.id, sectionIdsKey, showToc]);

  const currentActiveSection = activeSectionId ?? displayPage.sections[0]?.id ?? null;

  return (
    <section data-testid="handbook-view">
      <div
        className={cn(
          'grid grid-cols-1 items-start gap-8 min-[901px]:grid-cols-[240px_minmax(0,1fr)] min-[901px]:gap-10',
          showToc && 'xl:grid-cols-[240px_minmax(0,72ch)_210px] xl:justify-center xl:gap-10'
        )}
      >
        {/* Sticky 2-Level Sidebar Navigation */}
        <div className="w-full min-[901px]:sticky min-[901px]:top-28 min-[901px]:max-h-[calc(100vh-8.5rem)] min-[901px]:overflow-y-auto">
          <Sidebar
            side="left"
            width="md"
            sticky={false}
            aria-label="Docs navigation"
            className="w-full"
          >
          <div className="py-1 [scrollbar-width:thin] min-[901px]:pr-3">
          <div className="mb-4 border-b border-border pb-2.5">
            <Text as="div" size="xs" tone="muted" weight="semibold" mono uppercase>
              Deep-Dive Docs
            </Text>
          </div>

          <div className="flex flex-col gap-5" data-testid="handbook-nav-list">
            {categories.map((cat) => (
              <div
                key={cat.id}
                className="handbook-category-group flex flex-col gap-1"
                data-testid={`handbook-category-${cat.id}`}
              >
                <div className="px-2 py-1">
                  <Text as="div" size="xs" tone="muted" weight="semibold" mono uppercase className="flex items-center gap-1.5">
                    <span>{cat.number}.</span>
                    <span>{cat.title}</span>
                  </Text>
                </div>
                <ul className="ml-2 flex list-none flex-col gap-0.5 border-l border-border pl-2">
                  {cat.pages.map((page) => {
                    const isActive =
                      cat.id === displayCategory.id && page.id === displayPage.id;
                    return (
                      <li key={page.id}>
                        <Link
                          variant="subtle"
                          active={isActive}
                          href={`#/docs/${cat.id}/${page.id}`}
                          className={cn('handbook-nav-link w-full', isActive && 'active')}
                          data-testid={`handbook-nav-link-${cat.id}-${page.id}`}
                        >
                          {page.title}
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </div>
          </div>
          </Sidebar>
        </div>

        {/* Main Article Content */}
        <article
          className="min-w-0 max-w-[72ch] py-1 sm:py-2"
          data-testid="handbook-article"
        >
          <Badge
            tone="accent"
            size="md"
            className="mb-4"
            data-testid="handbook-category-badge"
          >
            {displayCategory.number}. {displayCategory.title.toUpperCase()}
          </Badge>
          <Heading level={1} size="3xl" className="mb-6">
            {displayPage.title}
          </Heading>
          <div className="leading-relaxed text-ink [&_p]:mb-5">
            <p>
              <RichInlineText text={displayPage.summary} />
            </p>

            {/* Optional Inline Section Table of Contents (shown below 1280px) */}
            {showToc && (
              <Card
                render={<nav aria-label="Section table of contents" />}
                className="my-6 mb-10 gap-3 xl:hidden"
              >
                <Text as="div" size="xs" tone="accent" weight="semibold" mono uppercase>
                  On This Page
                </Text>
                <ul className="m-0 flex list-none flex-col gap-1.5 p-0 text-sm">
                  {displayPage.sections.map((sec) => (
                    <li key={sec.id}>
                      <Link
                        variant={currentActiveSection === sec.id ? 'default' : 'subtle'}
                        href={`#/docs/${displayCategory.id}/${displayPage.id}#section-${sec.id}`}
                        className={cn(currentActiveSection === sec.id && 'active')}
                        onClick={(e) => handleTocClick(e, sec.id)}
                      >
                        <span className={cn(currentActiveSection === sec.id && 'font-semibold')}>
                          {sec.title}
                        </span>
                      </Link>
                    </li>
                  ))}
                </ul>
              </Card>
            )}

            {/* Render Page Subsections */}
            <div>
              {displayPage.sections.map((sec) => (
                <section
                  key={sec.id}
                  id={`section-${sec.id}`}
                  className="mt-10 scroll-mt-28 border-t border-border pt-8 first-of-type:mt-8 first-of-type:border-t-0 first-of-type:pt-0"
                  aria-labelledby={`heading-${sec.id}`}
                  data-testid={`section-${sec.id}`}
                >
                  <Heading
                    level={2}
                    size="2xl"
                    id={`heading-${sec.id}`}
                    className="mb-4"
                  >
                    {sec.title}
                  </Heading>

                  {sec.lead && (
                    <Text size="base" weight="medium" className="mb-5">
                      <RichInlineText text={sec.lead} />
                    </Text>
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
                    <ol className="section-steps m-0 my-5 mb-7 flex list-none flex-col p-0 leading-relaxed text-ink">
                      {sec.steps.map((step, idx) => {
                        const isLast = idx === sec.steps!.length - 1;
                        return (
                          <li key={idx} className={cn('relative flex items-start gap-3', !isLast && 'pb-4')}>
                            <div className="flex shrink-0 flex-col items-center self-stretch">
                              <IconBadge tone="accent" size="sm" aria-hidden="true">
                                <Text as="span" size="xs" tone="accent" weight="bold" mono>
                                  {idx + 1}
                                </Text>
                              </IconBadge>
                              {!isLast ? (
                                <span aria-hidden="true" className="mt-1 w-px flex-1 bg-border" />
                              ) : null}
                            </div>
                            <div className="min-w-0 flex-1 pt-1">
                              <RichInlineText text={step} />
                            </div>
                          </li>
                        );
                      })}
                    </ol>
                  )}

                  {sec.bullets && sec.bullets.length > 0 && (
                    <ul className="section-bullets my-4 mb-6 ml-6 list-disc leading-relaxed text-ink [&>li]:mb-2">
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
                        className="my-6"
                        data-testid={`table-${sec.id}-${tIdx}`}
                      >
                        <Table.Root>
                          {table.caption && (
                            <Table.Caption>
                              <RichInlineText text={table.caption} />
                            </Table.Caption>
                          )}
                          <Table.Header>
                            <Table.Row>
                              {table.headers.map((header, hIdx) => (
                                <Table.Head key={hIdx}>
                                  <RichInlineText text={header} />
                                </Table.Head>
                              ))}
                            </Table.Row>
                          </Table.Header>
                          <Table.Body>
                            {table.rows.map((row, rIdx) => (
                              <Table.Row key={rIdx}>
                                {row.map((cell, cIdx) => (
                                  <Table.Cell key={cIdx}>
                                    <RichInlineText text={cell} />
                                  </Table.Cell>
                                ))}
                              </Table.Row>
                            ))}
                          </Table.Body>
                        </Table.Root>
                      </div>
                    ))}

                  {sec.codeSnippets && sec.codeSnippets.length > 0 && (
                    <div className="my-5 flex flex-col gap-5">
                      {sec.codeSnippets.map((snippet, idx) => {
                        const snippetKey = `${sec.id}-${idx}`;

                        return (
                          <CodeBlock
                            key={`${displayCategory.id}-${displayPage.id}-${snippetKey}`}
                            label={snippet.caption || snippet.language || 'bash'}
                            language={snippet.language || 'bash'}
                            copyText={snippet.code}
                            copyLabel="Copy Code"
                            copyAriaLabel={`Copy code for ${sec.title}`}
                            copiedLabel="Copied to Clipboard!"
                            copyFailedLabel="Copy failed, select manually"
                            copyTestId={`copy-btn-${snippetKey}`}
                            data-testid={`code-block-${snippetKey}`}
                          >
                            <HighlightedTokens code={snippet.code} language={snippet.language} />
                          </CodeBlock>
                        );
                      })}
                    </div>
                  )}

                  {sec.checkpoint && (
                    <Banner
                      tone="ok"
                      role="note"
                      title={
                        <Text as="span" size="xs" tone="ok" weight="semibold" mono uppercase>
                          Expected Result
                        </Text>
                      }
                      className="my-5 mb-6"
                      data-testid={`checkpoint-${sec.id}`}
                    >
                      <Text as="div" size="sm">
                        <RichInlineText text={sec.checkpoint} />
                      </Text>
                    </Banner>
                  )}

                  {sec.callout &&
                    !isPreActionCallout(sec.callout) &&
                    renderCallout(sec.id, sec.callout)}
                </section>
              ))}
            </div>
          </div>

          {displayPage.relatedPages && displayPage.relatedPages.length > 0 && (
            <Card
              render={<nav aria-label="Related docs pages" />}
              className="mt-10 gap-3"
              data-testid="handbook-related"
            >
              <Text as="div" size="xs" tone="accent" weight="semibold" mono uppercase>
                Related Pages
              </Text>
              <ul className="m-0 flex list-none flex-wrap gap-2.5 p-0">
                {displayPage.relatedPages.map((link) => (
                  <li key={`${link.categoryId}/${link.pageId}`}>
                    <Card
                      variant="recessed"
                      interactive
                      render={
                        <a
                          href={`#/docs/${link.categoryId}/${link.pageId}`}
                          data-testid={`related-link-${link.categoryId}-${link.pageId}`}
                          className="no-underline"
                        />
                      }
                      className="flex-row items-center gap-2"
                    >
                      <span className="font-medium">{link.label}</span>
                      {link.relation && (
                        <Badge tone="neutral" size="sm" className="handbook-relation-badge">
                          {link.relation}
                        </Badge>
                      )}
                    </Card>
                  </li>
                ))}
              </ul>
            </Card>
          )}

          {/* Linear Prev/Next Page Pagination */}
          <nav
            className="mt-12 flex flex-col justify-between gap-4 border-t border-border pt-6 sm:flex-row"
            aria-label="Page pagination"
          >
            {prevEntry ? (
              <Card
                interactive
                render={
                  <a
                    href={`#/docs/${prevEntry.category.id}/${prevEntry.page.id}`}
                    aria-label="Previous page"
                    data-testid="prev-page-btn"
                    className="no-underline"
                  />
                }
                className="flex-row items-center gap-2"
              >
                <Icon name="arrow-left" size={15} />
                <span className="font-semibold">{prevEntry.page.title}</span>
              </Card>
            ) : (
              <div className="hidden sm:block" />
            )}
            {nextEntry ? (
              <Card
                interactive
                render={
                  <a
                    href={`#/docs/${nextEntry.category.id}/${nextEntry.page.id}`}
                    aria-label="Next page"
                    data-testid="next-page-btn"
                    className="no-underline"
                  />
                }
                className="flex-row items-center gap-2"
              >
                <span className="font-semibold">{nextEntry.page.title}</span>
                <Icon name="arrow-right" size={15} />
              </Card>
            ) : (
              <div className="hidden sm:block" />
            )}
          </nav>
        </article>

        {/* Sticky Right-Hand On This Page Rail (desktop >= 1280px) */}
        {showToc && (
          <div className="hidden xl:sticky xl:top-28 xl:block xl:max-h-[calc(100vh-8.5rem)] xl:w-52 xl:overflow-y-auto">
            <Sidebar
              side="right"
              width="sm"
              sticky={false}
              aria-label="On this page"
              data-testid="handbook-toc-rail"
              className="w-full"
            >
            <div className="py-1 pl-3.5 pr-1">
            <Text as="div" size="xs" tone="muted" weight="semibold" mono uppercase className="mb-2.5">
              On This Page
            </Text>
            <ul className="m-0 flex list-none flex-col gap-1 p-0">
              {displayPage.sections.map((sec) => {
                const isActive = currentActiveSection === sec.id;
                return (
                  <li key={sec.id}>
                    <Link
                      variant="subtle"
                      active={isActive}
                      href={`#/docs/${displayCategory.id}/${displayPage.id}#section-${sec.id}`}
                      className={cn('w-full', isActive && 'active')}
                      aria-current={isActive ? 'location' : undefined}
                      onClick={(e) => handleTocClick(e, sec.id)}
                    >
                      {sec.title}
                    </Link>
                  </li>
                );
              })}
            </ul>
            </div>
            </Sidebar>
          </div>
        )}
      </div>
    </section>
  );
}
