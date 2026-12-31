import { type MouseEvent, useEffect, useRef, useState } from 'react';
import aerialTileSvg from '@aerial-theme/aerial-tile.svg';
import { Badge, Button, cn, IconButton, Kbd, ThemeToggle, Toggle, ToggleGroup } from '@aerial/ui';
import '@aerial-theme/aerial-theme.js';
import { LandingView } from './components/LandingView';
import { HandbookView } from './components/HandbookView';
import { type ChangelogFilter, ChangelogView } from './components/ChangelogView';
import { HandbookSearchModal } from './components/HandbookSearchModal';
import {
  HANDBOOK_CATEGORIES,
  findPageBySection,
  resolveHandbookRoute,
} from './data/chapters';

export type RouteView = 'landing' | 'docs' | 'changelog';

export interface RouteState {
  view: RouteView;
  categoryId?: string | undefined;
  pageId?: string | undefined;
  sectionId?: string | undefined;
  entryId?: string | undefined;
}

export const LANDING_SECTIONS = [
  'intro',
  'comparison',
  'use-cases',
  'software-factory',
  'skill-refinement',
  'security',
  'tech-stack',
  'quickstart',
  'faq',
] as const;

export type LandingSectionId = (typeof LANDING_SECTIONS)[number];

/**
 * Parses location hash into RouteState.
 * Supports:
 *   - '#/' or '' -> landing view
 *   - '#/docs' or '#/docs/' -> docs view (first category & first page)
 *   - '#/docs/:categoryId' -> docs view (category's first page)
 *   - '#/docs/:categoryId/:pageId' -> docs view (specific page)
 *   - '#/docs/:categoryId/:pageId#section-:id' -> docs view with section anchor
 *   - '#section-:id' -> docs view resolved by section/page ID
 */
export function parseRouteHash(hash: string): RouteState {
  const clean = hash.replace(/^#\/?/, '').trim();
  if (!clean) {
    return { view: 'landing' };
  }

  if ((LANDING_SECTIONS as readonly string[]).includes(clean)) {
    return { view: 'landing', sectionId: clean };
  }

  // Handle direct section anchor links (e.g. #section-<id>)
  if (clean.startsWith('section-')) {
    const sectionId = clean.replace(/^section-/, '');
    const found = findPageBySection(sectionId);
    const resolved = found
      ? { categoryId: found.categoryId, pageId: found.pageId }
      : (() => {
          const fallback = resolveHandbookRoute();
          return { categoryId: fallback.category.id, pageId: fallback.page.id };
        })();
    return {
      view: 'docs',
      categoryId: resolved.categoryId,
      pageId: resolved.pageId,
      sectionId,
    };
  }

  let pathPart = clean;
  let sectionId: string | undefined;
  if (pathPart.includes('#')) {
    const [path, hashAnchor] = pathPart.split('#', 2);
    pathPart = path || '';
    if (hashAnchor?.startsWith('section-')) {
      sectionId = hashAnchor.replace(/^section-/, '');
    }
  }

  const parts = pathPart.split('/').filter(Boolean);
  if (parts[0] === 'changelog') {
    return {
      view: 'changelog',
      entryId: parts[1],
    };
  }
  if (parts[0] === 'docs') {
    let rawCategoryId = parts[1];
    let rawPageId = parts[2];
    if (!sectionId && rawPageId?.startsWith('section-')) {
      sectionId = rawPageId.replace(/^section-/, '');
      rawPageId = undefined;
    }
    if (sectionId && !rawPageId) {
      const found = findPageBySection(sectionId);
      if (found && (!rawCategoryId || found.categoryId === rawCategoryId)) {
        rawCategoryId = found.categoryId;
        rawPageId = found.pageId;
      }
    }
    const resolved = resolveHandbookRoute(rawCategoryId, rawPageId);
    return {
      view: 'docs',
      categoryId: resolved.category.id,
      pageId: resolved.page.id,
      sectionId,
    };
  }
  return { view: 'landing' };
}

export function useHashRoute(): RouteState {
  const [route, setRoute] = useState<RouteState>(() => parseRouteHash(window.location.hash));

  useEffect(() => {
    const handleHashChange = () => {
      setRoute(parseRouteHash(window.location.hash));
    };

    window.addEventListener('hashchange', handleHashChange);
    return () => {
      window.removeEventListener('hashchange', handleHashChange);
    };
  }, []);

  return route;
}

export const LANDING_NAV_SECTIONS = [
  'comparison',
  'use-cases',
  'software-factory',
  'skill-refinement',
  'security',
  'tech-stack',
  'quickstart',
  'faq',
] as const;

const LANDING_SUBBAR_LINKS: readonly {
  readonly id: 'intro' | (typeof LANDING_NAV_SECTIONS)[number];
  readonly label: string;
  readonly testId: string;
}[] = [
  { id: 'intro', label: 'Intro', testId: 'nav-link-intro' },
  { id: 'comparison', label: 'Comparison', testId: 'nav-link-comparison' },
  { id: 'use-cases', label: 'Use Cases', testId: 'nav-link-use-cases' },
  { id: 'software-factory', label: 'Pipeline', testId: 'nav-link-factory' },
  { id: 'skill-refinement', label: 'RRSI', testId: 'nav-link-rrsi' },
  { id: 'security', label: 'Security', testId: 'nav-link-security' },
  { id: 'tech-stack', label: 'Tech Stack', testId: 'nav-link-tech-stack' },
  { id: 'quickstart', label: 'Quickstart', testId: 'nav-link-quickstart' },
  { id: 'faq', label: 'FAQ', testId: 'nav-link-faq' },
];

export const SCROLL_SPY_OFFSET_PX = 120;
export const SCROLL_SPY_HEADROOM_PX = 24;

export function resolveScrollSpyOffsetPx(
  headerEl: HTMLElement | null,
  sectionEl?: HTMLElement | null,
): number {
  const headerHeight = headerEl ? headerEl.getBoundingClientRect().height : 0;
  const rawMargin = sectionEl ? parseFloat(window.getComputedStyle(sectionEl).scrollMarginTop) : 0;
  const scrollMarginTop = Number.isFinite(rawMargin) ? rawMargin : 0;
  const dynamicBase = Math.max(headerHeight, scrollMarginTop);
  return dynamicBase > 0
    ? Math.max(SCROLL_SPY_OFFSET_PX, Math.ceil(dynamicBase) + SCROLL_SPY_HEADROOM_PX)
    : SCROLL_SPY_OFFSET_PX;
}

export function resolveActiveLandingSection(
  sectionTops: readonly { id: string; top: number }[],
  options: { offsetPx?: number; atBottom?: boolean } = {},
): string | undefined {
  if (sectionTops.length === 0) {
    return undefined;
  }
  if (options.atBottom) {
    return sectionTops[sectionTops.length - 1]!.id;
  }
  const offsetPx = options.offsetPx ?? SCROLL_SPY_OFFSET_PX;
  let active: string | undefined;
  for (const { id, top } of sectionTops) {
    if (top <= offsetPx) {
      active = id;
    } else {
      break;
    }
  }
  return active;
}

export function syncLandingSectionHash(sectionId: string | undefined): void {
  const targetHash = sectionId ? `#${sectionId}` : '';
  if (window.location.hash === targetHash) {
    return;
  }
  const nextUrl = `${window.location.pathname}${window.location.search}${targetHash}`;
  window.history.replaceState(null, '', nextUrl);
}

export function App() {
  const route = useHashRoute();
  const [activeSection, setActiveSection] = useState<string | undefined>(route.sectionId);
  const [changelogFilter, setChangelogFilter] = useState<ChangelogFilter>('all');
  const [isSearchOpen, setIsSearchOpen] = useState(false);
  const headerRef = useRef<HTMLElement | null>(null);
  const subbarRef = useRef<HTMLDivElement | null>(null);
  const activeCategoryId = route.categoryId ?? HANDBOOK_CATEGORIES[0]!.id;
  const isMac = /Mac|iPhone|iPad|iPod/i.test(navigator.platform);

  useEffect(() => {
    const editableTags = new Set(['INPUT', 'TEXTAREA', 'SELECT']);
    const isEditableElement = (el: EventTarget | null): boolean =>
      el instanceof HTMLElement && (editableTags.has(el.tagName) || el.isContentEditable);

    const handleGlobalKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setIsSearchOpen((prev) => !prev);
        return;
      }
      if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey && !isEditableElement(e.target)) {
        e.preventDefault();
        setIsSearchOpen(true);
      }
    };

    window.addEventListener('keydown', handleGlobalKeyDown);
    return () => {
      window.removeEventListener('keydown', handleGlobalKeyDown);
    };
  }, []);

  useEffect(() => {
    setActiveSection(route.view === 'landing' ? route.sectionId : undefined);
    if (route.view === 'changelog' && route.entryId) {
      const target = document.getElementById(route.entryId);
      if (target) {
        if (typeof target.scrollIntoView === 'function') {
          target.scrollIntoView({ behavior: 'smooth' });
        }
        return;
      }
    }
    if (route.sectionId && route.sectionId !== 'intro') {
      const target =
        document.getElementById(route.sectionId) ||
        document.getElementById(`section-${route.sectionId}`);
      if (target) {
        if (typeof target.scrollIntoView === 'function') {
          target.scrollIntoView({ behavior: 'smooth' });
        }
        return;
      }
    }
    window.scrollTo(0, 0);
  }, [route.view, route.categoryId, route.pageId, route.sectionId, route.entryId]);

  useEffect(() => {
    if (route.view !== 'landing') {
      return;
    }

    const updateActiveSection = () => {
      const sectionTops: { id: string; top: number }[] = [];
      let firstSectionEl: HTMLElement | null = null;
      for (const id of LANDING_NAV_SECTIONS) {
        const el = document.getElementById(id);
        if (el) {
          if (!firstSectionEl) firstSectionEl = el;
          sectionTops.push({ id, top: el.getBoundingClientRect().top });
        }
      }
      const scrollHeight = document.documentElement.scrollHeight;
      const atBottom =
        scrollHeight > window.innerHeight &&
        window.scrollY > 0 &&
        window.innerHeight + window.scrollY >= scrollHeight - 2;
      const offsetPx = resolveScrollSpyOffsetPx(headerRef.current, firstSectionEl);
      const nextSection = resolveActiveLandingSection(sectionTops, { atBottom, offsetPx });
      setActiveSection(nextSection);
      syncLandingSectionHash(nextSection);
    };

    window.addEventListener('scroll', updateActiveSection, { passive: true });
    window.addEventListener('resize', updateActiveSection, { passive: true });
    return () => {
      window.removeEventListener('scroll', updateActiveSection);
      window.removeEventListener('resize', updateActiveSection);
    };
  }, [route.view]);

  const handleLandingNavClick = (sectionId?: string) => {
    if (route.view !== 'landing') {
      return;
    }
    setActiveSection(sectionId);
    if (!sectionId) {
      window.scrollTo(0, 0);
      return;
    }
    const target = document.getElementById(sectionId);
    if (target && typeof target.scrollIntoView === 'function') {
      target.scrollIntoView({ behavior: 'smooth' });
    }
  };

  const handleSkipToMain = (e: MouseEvent<HTMLAnchorElement>) => {
    e.preventDefault();
    const main = document.getElementById('main-content');
    if (main) {
      main.focus();
      if (typeof main.scrollIntoView === 'function') {
        main.scrollIntoView({ behavior: 'smooth' });
      }
    }
  };

  useEffect(() => {
    const container = subbarRef.current;
    if (!container) return;
    const activeTab = container.querySelector<HTMLElement>('.subbar-tab.active, .subbar-tab[data-pressed]');
    if (!activeTab) return;
    const tabLeft = activeTab.offsetLeft;
    const tabRight = tabLeft + activeTab.offsetWidth;
    const viewLeft = container.scrollLeft;
    const viewRight = viewLeft + container.clientWidth;
    if (tabLeft < viewLeft) {
      container.scrollLeft = tabLeft;
    } else if (tabRight > viewRight) {
      container.scrollLeft = tabRight - container.clientWidth;
    }
  }, [route.view, activeSection, activeCategoryId]);

  return (
    <div className="flex min-h-screen flex-col" data-testid="site-shell">
      <a
        href="#main-content"
        className="fixed -top-full left-3 z-[1000] rounded-md border-2 border-accent bg-surface px-4 py-2 text-sm font-bold text-ink no-underline shadow-md focus-visible:top-3 focus-visible:no-underline"
        onClick={handleSkipToMain}
      >
        Skip to main content
      </a>
      {/* Top Navigation Bar */}
      <header
        ref={headerRef}
        className="sticky top-0 z-[100] border-b border-border bg-canvas shadow-sm sm:bg-surface sm:backdrop-blur-md"
        role="banner"
      >
        <div className="mx-auto flex w-full max-w-[1600px] flex-nowrap items-center justify-between gap-1.5 px-2 py-2 sm:gap-4 sm:px-5 sm:py-[0.65rem] max-[380px]:gap-[0.3rem]">
          <a
            href="#/"
            className="flex shrink-0 items-center gap-1.5 text-base font-bold tracking-wide text-ink no-underline visited:text-ink hover:text-ink hover:no-underline focus-visible:text-ink focus-visible:no-underline sm:gap-2"
            aria-label="Aerial Home"
            onClick={() => handleLandingNavClick()}
          >
            <span className="inline-flex size-[1.625rem] shrink-0 items-center justify-center rounded-lg sm:size-8" aria-hidden="true">
              <img
                className="block size-[1.625rem] sm:size-8"
                src={aerialTileSvg}
                alt=""
                width={32}
                height={32}
                aria-hidden="true"
              />
            </span>
            <span className="hidden font-mono font-bold min-[440px]:inline">AERIAL</span>
            <Badge tone="neutral" size="sm" className="hidden sm:inline-flex">
              v2.0
            </Badge>
          </a>

          <nav className="flex min-w-0 items-center gap-1" aria-label="Main Navigation">
            <a
              href="#/"
              className={cn(
                'inline-flex items-center whitespace-nowrap rounded-md border-b-2 px-1.5 py-[0.3rem] text-sm font-semibold no-underline transition-[color,background-color,border-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline max-[380px]:px-1.5 sm:px-[0.55rem] sm:py-[0.35rem]',
                route.view === 'landing'
                  ? 'active border-current bg-surface-elevated text-accent'
                  : 'border-transparent text-ink-muted',
              )}
              aria-current={route.view === 'landing' ? 'page' : undefined}
              onClick={() => handleLandingNavClick()}
            >
              Overview
            </a>
            <a
              href="#/docs"
              className={cn(
                'inline-flex items-center whitespace-nowrap rounded-md border-b-2 px-1.5 py-[0.3rem] text-sm font-semibold no-underline transition-[color,background-color,border-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline max-[380px]:px-1.5 sm:px-[0.55rem] sm:py-[0.35rem]',
                route.view === 'docs'
                  ? 'active border-current bg-surface-elevated text-accent'
                  : 'border-transparent text-ink-muted',
              )}
              aria-current={route.view === 'docs' ? 'page' : undefined}
              data-testid="nav-link-handbook"
            >
              Docs
            </a>
            <a
              href="#/changelog"
              className={cn(
                'inline-flex items-center whitespace-nowrap rounded-md border-b-2 px-1.5 py-[0.3rem] text-sm font-semibold no-underline transition-[color,background-color,border-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline max-[380px]:px-1.5 sm:px-[0.55rem] sm:py-[0.35rem]',
                route.view === 'changelog'
                  ? 'active border-current bg-surface-elevated text-accent'
                  : 'border-transparent text-ink-muted',
              )}
              aria-current={route.view === 'changelog' ? 'page' : undefined}
              data-testid="nav-link-changelog"
            >
              Changelog
            </a>
          </nav>

          <div className="flex shrink-0 items-center gap-1.5 max-[380px]:gap-1 sm:gap-2">
            <IconButton
              variant="secondary"
              size="sm"
              className="sm:hidden"
              onClick={() => setIsSearchOpen(true)}
              aria-label="Search docs"
            >
              <svg
                width="15"
                height="15"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <circle cx="11" cy="11" r="8" />
                <line x1="21" y1="21" x2="16.65" y2="16.65" />
              </svg>
            </IconButton>
            <Button
              variant="secondary"
              size="sm"
              className="hidden sm:inline-flex sm:min-w-[12rem] sm:justify-start lg:min-w-[18rem]"
              onClick={() => setIsSearchOpen(true)}
              aria-label="Search docs"
              data-testid="navbar-search-btn"
            >
              <svg
                width="15"
                height="15"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <circle cx="11" cy="11" r="8" />
                <line x1="21" y1="21" x2="16.65" y2="16.65" />
              </svg>
              <span>Search docs...</span>
              <Kbd size="sm" className="ml-auto inline-flex" aria-hidden="true">
                {isMac ? '⌘K' : 'Ctrl K'}
              </Kbd>
            </Button>
            <IconButton
              variant="secondary"
              size="sm"
              className="sm:hidden"
              nativeButton={false}
              role="link"
              aria-label="GitHub Repository"
              render={
                <a
                  href="https://github.com/azylman/aerial"
                  target="_blank"
                  rel="noopener noreferrer"
                />
              }
            >
              <svg
                width="15"
                height="15"
                viewBox="0 0 24 24"
                fill="currentColor"
                aria-hidden="true"
              >
                <path d="M12 0C5.37 0 0 5.37 0 12c0 5.31 3.435 9.795 8.205 11.385.6.105.825-.255.825-.57 0-.285-.015-1.23-.015-2.235-3.015.555-3.795-.735-4.035-1.41-.135-.345-.72-1.41-1.23-1.695-.42-.225-1.02-.78-.015-.795.945-.015 1.62.87 1.845 1.23 1.08 1.815 2.805 1.305 3.495.99.105-.78.42-1.305.765-1.605-2.67-.3-5.46-1.335-5.46-5.925 0-1.305.465-2.385 1.23-3.225-.12-.3-.54-1.53.12-3.18 0 0 1.005-.315 3.3 1.23.96-.27 1.98-.405 3-.405s2.04.135 3 .405c2.295-1.56 3.3-1.23 3.3-1.23.66 1.65.24 2.88.12 3.18.765.84 1.23 1.905 1.23 3.225 0 4.605-2.805 5.625-5.475 5.925.435.375.81 1.095.81 2.22 0 1.605-.015 2.895-.015 3.3 0 .315.225.69.825.57A12.02 12.02 0 0 0 24 12c0-6.63-5.37-12-12-12z" />
              </svg>
            </IconButton>
            <Button
              variant="secondary"
              size="sm"
              className="hidden sm:inline-flex"
              nativeButton={false}
              role="link"
              render={
                <a
                  href="https://github.com/azylman/aerial"
                  target="_blank"
                  rel="noopener noreferrer"
                  aria-label="GitHub Repository"
                />
              }
            >
              <svg
                width="15"
                height="15"
                viewBox="0 0 24 24"
                fill="currentColor"
                aria-hidden="true"
              >
                <path d="M12 0C5.37 0 0 5.37 0 12c0 5.31 3.435 9.795 8.205 11.385.6.105.825-.255.825-.57 0-.285-.015-1.23-.015-2.235-3.015.555-3.795-.735-4.035-1.41-.135-.345-.72-1.41-1.23-1.695-.42-.225-1.02-.78-.015-.795.945-.015 1.62.87 1.845 1.23 1.08 1.815 2.805 1.305 3.495.99.105-.78.42-1.305.765-1.605-2.67-.3-5.46-1.335-5.46-5.925 0-1.305.465-2.385 1.23-3.225-.12-.3-.54-1.53.12-3.18 0 0 1.005-.315 3.3 1.23.96-.27 1.98-.405 3-.405s2.04.135 3 .405c2.295-1.56 3.3-1.23 3.3-1.23.66 1.65.24 2.88.12 3.18.765.84 1.23 1.905 1.23 3.225 0 4.605-2.805 5.625-5.475 5.925.435.375.81 1.095.81 2.22 0 1.605-.015 2.895-.015 3.3 0 .315.225.69.825.57A12.02 12.02 0 0 0 24 12c0-6.63-5.37-12-12-12z" />
              </svg>
              <span>GitHub</span>
            </Button>
            <ThemeToggle variant="icon" size="sm" />
          </div>
        </div>

        {/* Contextual Sub-Bar */}
        <div className="border-t border-border">
          <div
            ref={subbarRef}
            className="mx-auto w-full max-w-[1600px] overflow-x-auto px-3 py-1 [scrollbar-width:none] sm:px-5 sm:py-[0.35rem] [&::-webkit-scrollbar]:hidden"
          >
            {route.view === 'landing' ? (
              <nav className="flex min-w-max items-center gap-1" aria-label="Overview sections">
                {LANDING_SUBBAR_LINKS.map((item) => {
                  const isIntro = item.id === 'intro';
                  const isActive = isIntro
                    ? !activeSection || activeSection === 'intro'
                    : activeSection === item.id;
                  return (
                    <a
                      key={item.id}
                      href={isIntro ? '#/' : `#${item.id}`}
                      className={cn(
                        'subbar-tab inline-flex items-center whitespace-nowrap rounded-md border-b-2 px-[0.6rem] py-[0.3rem] text-sm font-semibold no-underline transition-[color,background-color,border-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
                        isActive
                          ? 'active border-current bg-surface-elevated text-accent'
                          : 'border-transparent text-ink-muted',
                      )}
                      aria-current={isActive ? 'location' : undefined}
                      data-testid={item.testId}
                      onClick={() => handleLandingNavClick(isIntro ? undefined : item.id)}
                    >
                      {item.label}
                    </a>
                  );
                })}
              </nav>
            ) : route.view === 'changelog' ? (
              <ToggleGroup
                variant="segmented"
                size="sm"
                value={[changelogFilter]}
                onValueChange={(values) => {
                  const next = values[0] as ChangelogFilter | undefined;
                  if (next) {
                    setChangelogFilter(next);
                  }
                }}
                aria-label="Changelog filters"
                className="min-w-max"
              >
                {(
                  [
                    { id: 'all', label: 'All Updates' },
                    { id: 'day', label: 'Daily (Last 7d)' },
                    { id: 'week', label: 'Weekly Rollups' },
                  ] as const
                ).map((item) => (
                  <Toggle
                    key={item.id}
                    value={item.id}
                    data-testid={`subbar-changelog-${item.id}`}
                    className="subbar-tab"
                  >
                    {item.label}
                  </Toggle>
                ))}
              </ToggleGroup>
            ) : (
              <nav className="flex min-w-max items-center gap-1" aria-label="Docs sections">
                {HANDBOOK_CATEGORIES.map((cat) => {
                  const isActive = cat.id === activeCategoryId;
                  return (
                    <a
                      key={cat.id}
                      href={`#/docs/${cat.id}/${cat.pages[0]!.id}`}
                      className={cn(
                        'subbar-tab inline-flex items-center whitespace-nowrap rounded-md border-b-2 px-[0.6rem] py-[0.3rem] text-sm font-semibold no-underline transition-[color,background-color,border-color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink hover:no-underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
                        isActive
                          ? 'active border-current bg-surface-elevated text-accent'
                          : 'border-transparent text-ink-muted',
                      )}
                      aria-current={isActive ? 'page' : undefined}
                      data-testid={`subbar-cat-${cat.id}`}
                    >
                      {cat.title}
                    </a>
                  );
                })}
              </nav>
            )}
          </div>
        </div>
      </header>

      {/* Main Content Area */}
      <main
        className={cn(
          'site-main mx-auto w-full max-w-[1280px] flex-1 px-4 pt-5 pb-8 sm:px-6 sm:py-10',
          route.view === 'docs' && 'site-main-docs max-w-[1600px]',
        )}
        id="main-content"
        tabIndex={-1}
      >
        {route.view === 'landing' ? (
          <LandingView />
        ) : route.view === 'changelog' ? (
          <ChangelogView
            activeEntryId={route.entryId}
            filter={changelogFilter}
            onFilterChange={setChangelogFilter}
          />
        ) : (
          <HandbookView categoryId={route.categoryId} pageId={route.pageId} />
        )}
      </main>

      {/* Site Footer */}
      <footer
        className="border-t border-border bg-surface px-6 py-10 text-center shadow-sm backdrop-blur-md"
        role="contentinfo"
      >
        <div className="mx-auto flex max-w-[1280px] flex-col items-center gap-3 text-sm text-ink-muted">
          <p>AERIAL // Self-Hosted Personal AI Agent in Discord — Apache-2.0</p>
          <div className="flex gap-6">
            <a href="#/" onClick={() => handleLandingNavClick()}>Overview</a>
            <a href="#/docs">Docs</a>
            <a href="#/changelog">Changelog</a>
            <a href="https://github.com/azylman/aerial" target="_blank" rel="noopener noreferrer">
              GitHub
            </a>
          </div>
        </div>
      </footer>

      <HandbookSearchModal isOpen={isSearchOpen} onClose={() => setIsSearchOpen(false)} />
    </div>
  );
}
