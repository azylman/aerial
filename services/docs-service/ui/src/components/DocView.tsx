import { Badge, Banner, Button, CopyButton, IconButton, Skeleton, cn } from '@aerial/ui';
import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import type { DocEmbed, ParsedDocument } from '../markdown';
import { formatDocTitle } from '../sidebar';
import type { ThemeMode } from '../theme';
import { MermaidBlock } from './MermaidBlock';
import { ThemeToggle } from './ThemeToggle';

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
  readonly theme: ThemeMode;
  readonly onThemeChange: (next: ThemeMode) => void;
  readonly onOpenMobileMenu: () => void;
  readonly onOpenSearch: () => void;
  readonly onNavigate: (href: string) => void;
  readonly onRetry: () => void;
}

const MENU_ICON = (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <path d="M4 7h16M4 12h16M4 17h16" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
  </svg>
);

const SEARCH_ICON = (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <circle cx="11" cy="11" r="7" stroke="currentColor" strokeWidth="1.75" />
    <path d="m20 20-3.5-3.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
  </svg>
);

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
    <div className="my-5 overflow-hidden rounded-xl border border-border bg-surface-elevated">
      <div className="flex items-center justify-between gap-2 border-b border-border px-3.5 py-1.5">
        <span className="font-mono text-[11px] font-medium text-ink-muted uppercase">
          {lang || 'text'}
        </span>
        <CopyButton
          value={code}
          size="sm"
          variant="ghost"
          aria-label={`Copy ${lang || 'code'} snippet`}
        />
      </div>
      <pre className="docs-code-pre overflow-x-auto p-4">
        <code
          className={lang ? `hljs language-${lang}` : 'hljs'}
          dangerouslySetInnerHTML={{ __html: highlightedHtml }}
        />
      </pre>
    </div>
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
  readonly theme: ThemeMode;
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
  onThemeChange,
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
      <header
        aria-label="Page navigation"
        className="sticky top-0 z-20 border-b border-border bg-surface/95 px-4 py-3 backdrop-blur-sm sm:px-6 lg:px-10"
      >
        <div className="mx-auto flex max-w-4xl items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2.5">
            <IconButton
              variant="secondary"
              size="sm"
              aria-label="Open navigation menu"
              onClick={onOpenMobileMenu}
              className="lg:hidden"
            >
              {MENU_ICON}
            </IconButton>

            <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-sm">
              <a
                href="#/"
                onClick={(event) => {
                  event.preventDefault();
                  onNavigate('#/');
                }}
                className="shrink-0 font-medium text-ink-muted transition-colors duration-150 ease-out hover:text-ink motion-reduce:transition-none"
              >
                Aerial Docs
              </a>
              <span aria-hidden="true" className="text-ink-muted/60">
                /
              </span>
              <span className="min-w-0 truncate font-semibold text-ink">{pageTitle}</span>
            </nav>
          </div>

          <div className="flex shrink-0 items-center gap-2">
            <IconButton
              variant="secondary"
              size="sm"
              aria-label="Search docs"
              onClick={onOpenSearch}
              className="lg:hidden"
            >
              {SEARCH_ICON}
            </IconButton>
            <ThemeToggle theme={theme} onThemeChange={onThemeChange} />
          </div>
        </div>

        {h2Headings.length > 0 ? (
          <nav
            aria-label="On this page"
            className="docs-jump-pills mx-auto mt-2.5 flex max-w-4xl items-center gap-1.5 overflow-x-auto pb-0.5"
          >
            {h2Headings.map((heading) => {
              const isActive = heading.id === activeSectionId;
              return (
                <button
                  key={heading.id}
                  type="button"
                  aria-current={isActive ? 'true' : undefined}
                  onClick={() => {
                    setActiveSectionId(heading.id);
                    scrollToHeading(heading.id);
                  }}
                  className={cn(
                    'shrink-0 cursor-pointer rounded-full border px-2.5 py-1 text-xs font-medium whitespace-nowrap transition-[background-color,border-color,color] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none',
                    isActive
                      ? 'border-accent/40 bg-accent/15 text-accent'
                      : 'border-border bg-surface-elevated text-ink-muted hover:border-accent/40 hover:text-ink',
                  )}
                >
                  {heading.text}
                </button>
              );
            })}
          </nav>
        ) : null}
      </header>

      <main className="mx-auto w-full max-w-4xl flex-1 px-4 py-6 sm:px-6 sm:py-8 lg:px-10">
        {state.status === 'loading' ? (
          <div className="rounded-2xl border border-border bg-surface p-6 sm:p-8">
            <Skeleton variant="line" count={6} label="Loading documentation" />
          </div>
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
          <article
            onClick={handleArticleClick}
            className="rounded-2xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-6 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] sm:p-8 lg:p-10"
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
          </article>
        )}
      </main>
    </div>
  );
}
