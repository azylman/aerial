import {
  AppHeader,
  Badge,
  Banner,
  Button,
  Card,
  CodeBlock as UiCodeBlock,
  Icon,
  Link,
  Skeleton,
  ThemeToggle,
  cn,
  type ResolvedAerialTheme,
} from '@aerial/ui';
import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import type { DocEmbed, ParsedDocument } from '../markdown';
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

function CodeBlock({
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
        className={cn('[tab-size:2]', lang ? `hljs language-${lang}` : 'hljs')}
        dangerouslySetInnerHTML={{ __html: highlightedHtml }}
      />
    </UiCodeBlock>
  );
}

interface PortalTarget {
  readonly el: Element;
  readonly embed: DocEmbed;
}

/**
 * Keeps DOMPurify-sanitized HTML as real browser DOM (preserving boolean attributes such as
 * checked/disabled/open and inline SVG case/namespaces) and portals interactive code/Mermaid
 * blocks into validated placeholder elements.
 */
function EmbeddedHtmlBlock({
  html,
  embeds,
  theme,
}: {
  readonly html: string;
  readonly embeds: Readonly<Record<string, DocEmbed>>;
  readonly theme: ResolvedAerialTheme;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [targets, setTargets] = useState<readonly PortalTarget[]>([]);

  useLayoutEffect(() => {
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
    setTargets(found);
  }, [html, embeds]);

  return (
    <>
      <div
        ref={containerRef}
        className="docs-prose my-4 first:mt-0 last:mb-0"
        dangerouslySetInnerHTML={{ __html: html }}
      />
      {targets.map(({ el, embed }) =>
        createPortal(
          embed.kind === 'mermaid' ? (
            <MermaidBlock code={embed.code} theme={theme} />
          ) : (
            <CodeBlock
              code={embed.code}
              lang={embed.lang}
              highlightedHtml={embed.highlightedHtml}
            />
          ),
          el,
          embed.id,
        ),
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

  const h2Headings =
    state.status === 'ready' ? state.doc.headings.filter((heading) => heading.level === 2) : [];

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

    if (anchorId) {
      scrollToHeading(anchorId);
    }
  }, [state, anchorId]);

  useEffect(() => {
    if (state.status !== 'ready' || h2Headings.length === 0) {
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
  }, [state, h2Headings]);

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
        variant="bar"
        sticky
        maxWidth="md"
        aria-label="Page navigation"
      >
        <div className="flex w-full flex-col gap-2.5 py-2.5">
          <div className="flex items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-2.5">
              <Button
                iconOnly
                variant="secondary"
                size="sm"
                aria-label="Open navigation menu"
                onClick={onOpenMobileMenu}
                className="lg:hidden"
              >
                <Icon name="menu" size={16} strokeWidth={1.75} />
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
                <span aria-hidden="true" className="text-ink-subtle">
                  /
                </span>
                <span className="min-w-0 truncate font-semibold text-ink">{pageTitle}</span>
              </nav>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              <Button
                iconOnly
                variant="secondary"
                size="sm"
                aria-label="Search docs"
                onClick={onOpenSearch}
                className="lg:hidden"
              >
                <Icon name="search" size={16} strokeWidth={1.75} />
              </Button>
              <ThemeToggle size="sm" className="shrink-0" />
            </div>
          </div>

          {h2Headings.length > 0 ? (
            <nav
              aria-label="On this page"
              className="flex items-center gap-1.5 overflow-x-auto pb-0.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
            >
              {h2Headings.map((heading) => {
                const isActive = heading.id === activeSectionId;
                return (
                  <Button
                    key={heading.id}
                    variant={isActive ? 'secondary' : 'ghost'}
                    size="xs"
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

      <main className="mx-auto w-full max-w-4xl flex-1 px-4 py-6 sm:px-6 sm:py-8 lg:px-10">
        {state.status === 'loading' ? (
          <Card padding="lg">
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
            padding="lg"
            render={<article />}
            onClick={handleArticleClick}
            className="block"
          >
            {state.notFound ? (
              <div className="mb-4 flex items-center gap-2">
                <Badge tone="warn" size="sm">
                  404
                </Badge>
                <span className="font-mono text-xs text-ink-muted">{state.filePath}</span>
              </div>
            ) : null}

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
                <CodeBlock
                  key={block.id}
                  code={block.code}
                  lang={block.lang}
                  highlightedHtml={block.highlightedHtml}
                />
              );
            })}
          </Card>
        )}
      </main>
    </div>
  );
}
