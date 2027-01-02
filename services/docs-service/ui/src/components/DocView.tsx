import {
  AppHeader,
  Badge,
  Banner,
  type BannerTone,
  Button,
  Card,
  CodeBlock as UiCodeBlock,
  Icon,
  Link,
  Skeleton,
  Table,
  Text,
  ThemeToggle,
  type ResolvedAerialTheme,
} from '@aerial/ui';
import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
} from 'react';
import { createPortal } from 'react-dom';
import type { CalloutType, DocEmbed, ParsedDocument } from '../markdown';
import { formatDocTitle } from '../sidebar';
import { MermaidBlock } from './MermaidBlock';

export type DocViewState =
  | { readonly status: 'loading'; readonly filePath: string }
  | { readonly status: 'error'; readonly filePath: string; readonly message: string }
  | {
      readonly status: 'ready';
      readonly filePath: string;
      readonly doc: ParsedDocument;
      readonly notFound: boolean;
    };

export interface DocViewProps {
  readonly state: DocViewState;
  readonly anchorId: string | null;
  readonly theme: ResolvedAerialTheme;
  readonly onOpenMobileMenu: () => void;
  readonly onOpenSearch: () => void;
  readonly onNavigate: (href: string) => void;
  readonly onRetry: () => void;
}

function HighlightedCodeBlock({
  code,
  lang,
  highlightedHtml,
}: {
  readonly code: string;
  readonly lang: string;
  readonly highlightedHtml: string;
}) {
  return (
    <UiCodeBlock
      language={lang || 'text'}
      copyText={code}
      className="my-5"
    >
      <span
        className={lang ? `hljs language-${lang}` : 'hljs'}
        dangerouslySetInnerHTML={{ __html: highlightedHtml }}
      />
    </UiCodeBlock>
  );
}

interface PortalTarget {
  readonly el: Element;
  readonly embed: DocEmbed;
}

interface PortalTracker {
  readonly begin: (token: symbol) => void;
  readonly end: (token: symbol) => void;
}

const PortalTrackerContext = createContext<PortalTracker | null>(null);

const CALLOUT_TONE_MAP: Readonly<Record<CalloutType, BannerTone>> = {
  note: 'info',
  tip: 'ok',
  important: 'accent',
  warning: 'warn',
  caution: 'danger',
};

const TABLE_ALIGN_CLASSES: Readonly<Record<'left' | 'center' | 'right', string>> = {
  left: 'text-left',
  center: 'text-center',
  right: 'text-right',
};

function renderEmbed(
  embed: DocEmbed,
  embeds: Readonly<Record<string, DocEmbed>>,
  theme: ResolvedAerialTheme,
) {
  switch (embed.kind) {
    case 'mermaid':
      return <MermaidBlock code={embed.code} theme={theme} />;
    case 'code':
      return (
        <HighlightedCodeBlock
          code={embed.code}
          lang={embed.lang}
          highlightedHtml={embed.highlightedHtml}
        />
      );
    case 'callout':
      return (
        <Banner
          tone={CALLOUT_TONE_MAP[embed.calloutType]}
          title={embed.label}
          role="note"
          data-callout={embed.calloutType}
          className="my-5"
        >
          {embed.bodyHtml.trim().length > 0 ? (
            <EmbeddedHtmlBlock
              html={embed.bodyHtml}
              embeds={embeds}
              theme={theme}
              className="docs-prose my-0"
            />
          ) : null}
        </Banner>
      );
    case 'table':
      return (
        <Table.Root containerClassName="my-4">
          <Table.Header>
            <Table.Row>
              {embed.headers.map((cell, index) => (
                <Table.Head
                  key={index}
                  className={cell.align ? TABLE_ALIGN_CLASSES[cell.align] : undefined}
                >
                  <span dangerouslySetInnerHTML={{ __html: cell.html }} />
                </Table.Head>
              ))}
            </Table.Row>
          </Table.Header>
          <Table.Body>
            {embed.rows.map((row, rowIndex) => (
              <Table.Row key={rowIndex}>
                {row.map((cell, cellIndex) => (
                  <Table.Cell
                    key={cellIndex}
                    className={cell.align ? TABLE_ALIGN_CLASSES[cell.align] : undefined}
                  >
                    <span dangerouslySetInnerHTML={{ __html: cell.html }} />
                  </Table.Cell>
                ))}
              </Table.Row>
            ))}
          </Table.Body>
        </Table.Root>
      );
  }
}

/**
 * Keeps DOMPurify-sanitized HTML as real browser DOM (preserving boolean attributes such as
 * checked/disabled/open and inline SVG case/namespaces) and portals interactive code, Mermaid,
 * callout Banner, and GFM Table blocks into validated placeholder elements.
 */
function EmbeddedHtmlBlock({
  html,
  embeds,
  theme,
  className = 'docs-prose my-4 first:mt-0 last:mb-0',
}: {
  readonly html: string;
  readonly embeds: Readonly<Record<string, DocEmbed>>;
  readonly theme: ResolvedAerialTheme;
  readonly className?: string;
}) {
  const tracker = useContext(PortalTrackerContext);
  const containerRef = useRef<HTMLDivElement>(null);
  const tokenRef = useRef<symbol>(Symbol('doc-embed-block'));
  const blockKey = useMemo(() => ({ html, embeds }), [html, embeds]);
  const [portalState, setPortalState] = useState<{
    readonly key: typeof blockKey;
    readonly targets: readonly PortalTarget[];
  } | null>(null);
  const settled = portalState?.key === blockKey;

  useLayoutEffect(() => {
    tracker?.begin(tokenRef.current);
    const root = containerRef.current;
    if (!root) {
      return;
    }
    const used = new Set<string>();
    const found: PortalTarget[] = [];
    for (const el of root.querySelectorAll('[data-doc-embed]')) {
      const id = el.getAttribute('data-doc-embed');
      if (id && Object.hasOwn(embeds, id) && !used.has(id)) {
        used.add(id);
        found.push({ el, embed: embeds[id]! });
      } else {
        el.removeAttribute('data-doc-embed');
      }
    }
    setPortalState({ key: blockKey, targets: found });
  }, [blockKey, embeds, tracker]);

  useEffect(() => {
    if (!settled || !tracker) {
      return;
    }
    tracker.end(tokenRef.current);
  }, [settled, tracker]);

  const targets = settled ? portalState.targets : [];

  return (
    <>
      <div
        ref={containerRef}
        className={className}
        dangerouslySetInnerHTML={{ __html: html }}
      />
      {targets.map(({ el, embed }) =>
        createPortal(renderEmbed(embed, embeds, theme), el, embed.id),
      )}
    </>
  );
}

function scrollToHeading(id: string): void {
  const target = document.getElementById(id);
  if (!target || typeof target.scrollIntoView !== 'function') {
    return;
  }
  const prefersReduced =
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  target.scrollIntoView({
    behavior: prefersReduced ? 'auto' : 'smooth',
    block: 'start',
  });
}

export function DocView({
  state,
  anchorId,
  theme,
  onOpenMobileMenu,
  onOpenSearch,
  onNavigate,
  onRetry,
}: DocViewProps) {
  const [activeSectionId, setActiveSectionId] = useState<string | null>(null);
  const [readyDoc, setReadyDoc] = useState<ParsedDocument | null>(null);

  const currentDoc = state.status === 'ready' ? state.doc : null;
  const hasHtmlEmbeds =
    currentDoc !== null &&
    currentDoc.blocks.some((block) => block.kind === 'html' && block.embeds !== undefined);

  const portalTracker = useMemo<PortalTracker | null>(() => {
    if (!currentDoc || !hasHtmlEmbeds) {
      return null;
    }
    const pending = new Set<symbol>();
    return {
      begin(token: symbol) {
        pending.add(token);
      },
      end(token: symbol) {
        pending.delete(token);
        if (pending.size === 0) {
          setReadyDoc(currentDoc);
        }
      },
    };
  }, [currentDoc, hasHtmlEmbeds]);

  const portalsReady =
    state.status === 'ready' && (!hasHtmlEmbeds || readyDoc === state.doc);

  const h2Headings = useMemo(
    () =>
      state.status === 'ready'
        ? state.doc.headings.filter((heading) => heading.level === 2)
        : [],
    [state],
  );

  const pageTitle =
    state.status === 'ready'
      ? state.doc.title ?? formatDocTitle(state.filePath)
      : formatDocTitle(state.filePath);

  useEffect(() => {
    if (state.status !== 'ready') {
      setActiveSectionId(null);
      return;
    }
    const firstH2 = state.doc.headings.find((h) => h.level === 2)?.id ?? null;
    setActiveSectionId(anchorId ?? firstH2);
  }, [state, anchorId]);

  useEffect(() => {
    if (state.status !== 'ready' || !portalsReady || !anchorId) {
      return;
    }
    scrollToHeading(anchorId);
  }, [state, portalsReady, anchorId]);

  useEffect(() => {
    if (state.status !== 'ready' || !portalsReady || h2Headings.length === 0) {
      return;
    }
    const visible = new Set<string>();
    const ids = h2Headings.map((h) => h.id);
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) {
            visible.add(entry.target.id);
          } else {
            visible.delete(entry.target.id);
          }
        }
        const firstVisible = ids.find((id) => visible.has(id));
        if (firstVisible) {
          setActiveSectionId(firstVisible);
        }
      },
      { rootMargin: '-14% 0px -68% 0px', threshold: [0, 1] },
    );

    for (const id of ids) {
      const el = document.getElementById(id);
      if (el) {
        observer.observe(el);
      }
    }

    return () => {
      observer.disconnect();
    };
  }, [state, portalsReady, h2Headings]);

  const handleArticleClick = (event: MouseEvent<HTMLElement>) => {
    const target = event.target instanceof Element ? event.target.closest('a') : null;
    if (!target) {
      return;
    }
    const href = target.getAttribute('href');
    if (href && href.startsWith('#/')) {
      event.preventDefault();
      onNavigate(href);
    }
  };

  return (
    <div className="flex min-w-0 flex-1 flex-col">
      <AppHeader
        sticky
        maxWidth="default"
        aria-label="Document header"
      >
        <div className="flex w-full min-w-0 flex-col gap-2.5 py-2.5">
          <div className="flex min-w-0 items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-2.5">
              <Button
                iconOnly
                touchTarget
                variant="secondary"
                size="sm"
                aria-label="Open navigation menu"
                onClick={onOpenMobileMenu}
                className="lg:hidden"
              >
                <Icon name="menu" size={16} />
              </Button>

              <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-sm">
                <Link
                  variant="subtle"
                  href="#/"
                  onClick={(event) => {
                    event.preventDefault();
                    onNavigate('#/');
                  }}
                  className="shrink-0"
                >
                  Aerial Docs
                </Link>
                <Text as="span" size="sm" tone="subtle" aria-hidden="true">
                  /
                </Text>
                <Text
                  as="span"
                  size="sm"
                  weight="semibold"
                  truncate
                  aria-current="page"
                  className="min-w-0"
                >
                  {pageTitle}
                </Text>
              </nav>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              <Button
                iconOnly
                touchTarget
                variant="secondary"
                size="sm"
                aria-label="Search docs"
                onClick={onOpenSearch}
                className="lg:hidden"
              >
                <Icon name="search" size={16} />
              </Button>
              <ThemeToggle className="shrink-0" />
            </div>
          </div>

          {h2Headings.length > 0 ? (
            <nav
              aria-label="On this page"
              className="flex min-w-0 items-center gap-1.5 overflow-x-auto overscroll-contain pb-0.5"
            >
              {h2Headings.map((heading) => {
                const isActive = heading.id === activeSectionId;
                return (
                  <Button
                    key={heading.id}
                    variant={isActive ? 'secondary' : 'ghost'}
                    size="sm"
                    aria-current={isActive ? 'true' : undefined}
                    onClick={() => {
                      setActiveSectionId(heading.id);
                      scrollToHeading(heading.id);
                    }}
                  >
                    {heading.text}
                  </Button>
                );
              })}
            </nav>
          ) : null}
        </div>
      </AppHeader>

      <main className="mx-auto w-full min-w-0 max-w-4xl flex-1 px-4 py-6 sm:px-6 sm:py-8 lg:px-10 safe-pb">
        {state.status === 'loading' ? (
          <Card>
            <Skeleton variant="line" count={6} label="Loading documentation" />
          </Card>
        ) : state.status === 'error' ? (
          <Banner
            tone="danger"
            title="Unable to load document"
            action={
              <Button variant="secondary" size="sm" onClick={onRetry}>
                Retry
              </Button>
            }
          >
            {state.message}
          </Banner>
        ) : (
          <Card
            render={<article />}
            onClick={handleArticleClick}
            className="block"
          >
            {state.notFound ? (
              <div className="mb-4 flex flex-wrap items-center gap-2">
                <Badge tone="warn" className="shrink-0">
                  404
                </Badge>
                <Text as="span" size="xs" tone="muted" mono className="min-w-0 break-all">
                  {state.filePath}
                </Text>
              </div>
            ) : null}

            <PortalTrackerContext.Provider value={portalTracker}>
            {state.doc.blocks.map((block) => {
              if (block.kind === 'html') {
                return block.embeds ? (
                  <EmbeddedHtmlBlock
                    key={`${state.filePath}:${block.id}`}
                    html={block.html}
                    embeds={block.embeds}
                    theme={theme}
                  />
                ) : (
                  <div
                    key={block.id}
                    className="docs-prose my-4 first:mt-0 last:mb-0"
                    dangerouslySetInnerHTML={{ __html: block.html }}
                  />
                );
              }
              if (block.kind === 'mermaid') {
                return <MermaidBlock key={block.id} code={block.code} theme={theme} />;
              }
              return (
                <HighlightedCodeBlock
                  key={block.id}
                  code={block.code}
                  lang={block.lang}
                  highlightedHtml={block.highlightedHtml}
                />
              );
            })}
            </PortalTrackerContext.Provider>
          </Card>
        )}
      </main>
    </div>
  );
}
