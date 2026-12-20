import { type MouseEvent, useEffect, useRef, useState } from 'react';
import aerialTileSvg from '@aerial-theme/aerial-tile.svg';
import { useAerialTheme } from './theme';
import { LandingView } from './components/LandingView';
import { HandbookView } from './components/HandbookView';
import { type ChangelogFilter, ChangelogView } from './components/ChangelogView';
import { HandbookSearchModal } from './components/HandbookSearchModal';
import {
  HANDBOOK_CATEGORIES,
  findPageBySection,
  resolveHandbookRoute,
} from './data/chapters';

export { useAerialTheme };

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
  const { theme, toggleTheme } = useAerialTheme();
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
    const activeTab = container.querySelector<HTMLElement>('.subbar-tab.active');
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
    <div className="site-shell" data-testid="site-shell">
      <a href="#main-content" className="skip-link" onClick={handleSkipToMain}>
        Skip to main content
      </a>
      {/* Top Navigation Bar */}
      <header ref={headerRef} className="site-navbar" role="banner">
        <div className="navbar-container">
          <a href="#/" className="navbar-brand" aria-label="Aerial Home" onClick={() => handleLandingNavClick()}>
            <span className="brand-badge" aria-hidden="true">
              <img
                className="brand-mark-svg"
                src={aerialTileSvg}
                alt=""
                width={32}
                height={32}
                aria-hidden="true"
              />
            </span>
            <span className="brand-name">AERIAL</span>
            <span className="brand-pill">v2.0</span>
          </a>

          <nav className="navbar-nav" aria-label="Main Navigation">
            <a
              href="#/"
              className={`nav-tab ${route.view === 'landing' ? 'active' : ''}`}
              aria-current={route.view === 'landing' ? 'page' : undefined}
              onClick={() => handleLandingNavClick()}
            >
              Overview
            </a>
            <a
              href="#/docs"
              className={`nav-tab ${route.view === 'docs' ? 'active' : ''}`}
              aria-current={route.view === 'docs' ? 'page' : undefined}
              data-testid="nav-link-handbook"
            >
              Docs
            </a>
            <a
              href="#/changelog"
              className={`nav-tab ${route.view === 'changelog' ? 'active' : ''}`}
              aria-current={route.view === 'changelog' ? 'page' : undefined}
              data-testid="nav-link-changelog"
            >
              Changelog
            </a>
          </nav>

          <div className="navbar-actions">
            <button
              type="button"
              className="action-btn navbar-search-btn"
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
              <span className="navbar-search-label">Search docs...</span>
              <kbd className="search-shortcut-badge" aria-hidden="true">
                {isMac ? '⌘K' : 'Ctrl K'}
              </kbd>
            </button>
            <a
              href="https://github.com/azylman/aerial"
              className="action-btn navbar-github-btn"
              target="_blank"
              rel="noopener noreferrer"
              aria-label="GitHub Repository"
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
              <span className="navbar-github-label">GitHub</span>
            </a>
            <button
              type="button"
              className="action-btn theme-toggle-btn"
              onClick={toggleTheme}
              aria-label={`Switch to ${theme === 'dark' ? 'light' : 'dark'} theme`}
              title={`Theme: ${theme === 'dark' ? 'Catppuccin Mocha' : 'Polar Slate'}`}
            >
              {theme === 'dark' ? '☀️' : '🌙'}
            </button>
          </div>
        </div>

        {/* Contextual Sub-Bar */}
        <div className="navbar-subbar">
          <div ref={subbarRef} className="navbar-subbar-inner">
            {route.view === 'landing' ? (
              <nav className="subbar-nav" aria-label="Overview sections">
                {LANDING_SUBBAR_LINKS.map((item) => {
                  const isIntro = item.id === 'intro';
                  const isActive = isIntro
                    ? !activeSection || activeSection === 'intro'
                    : activeSection === item.id;
                  return (
                    <a
                      key={item.id}
                      href={isIntro ? '#/' : `#${item.id}`}
                      className={`subbar-tab ${isActive ? 'active' : ''}`}
                      data-testid={item.testId}
                      onClick={() => handleLandingNavClick(isIntro ? undefined : item.id)}
                    >
                      {item.label}
                    </a>
                  );
                })}
              </nav>
            ) : route.view === 'changelog' ? (
              <nav className="subbar-nav" aria-label="Changelog sections">
                {(
                  [
                    { id: 'all', label: 'All Updates' },
                    { id: 'day', label: 'Daily (Last 7d)' },
                    { id: 'week', label: 'Weekly Rollups' },
                  ] as const
                ).map((item) => {
                  const isActive = changelogFilter === item.id;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      className={`subbar-tab subbar-tab-btn ${isActive ? 'active' : ''}`}
                      aria-pressed={isActive}
                      data-testid={`subbar-changelog-${item.id}`}
                      onClick={() => setChangelogFilter(item.id)}
                    >
                      {item.label}
                    </button>
                  );
                })}
              </nav>
            ) : (
              <nav className="subbar-nav" aria-label="Docs sections">
                {HANDBOOK_CATEGORIES.map((cat) => {
                  const isActive = cat.id === activeCategoryId;
                  return (
                    <a
                      key={cat.id}
                      href={`#/docs/${cat.id}/${cat.pages[0]!.id}`}
                      className={`subbar-tab ${isActive ? 'active' : ''}`}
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
        className={`site-main ${route.view === 'docs' ? 'site-main-docs' : ''}`}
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
      <footer className="site-footer" role="contentinfo">
        <div className="footer-content">
          <p>AERIAL // Self-Hosted Personal AI Agent in Discord — Apache-2.0</p>
          <div className="footer-links">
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
