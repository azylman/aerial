import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  App,
  parseRouteHash,
  resolveActiveLandingSection,
  resolveScrollSpyOffsetPx,
  syncLandingSectionHash,
  useAerialTheme,
} from './App';
import { HANDBOOK_CATEGORIES } from './data/chapters';
import {
  applyTheme,
  readStoredTheme,
  subscribeTheme,
  THEME_COLOR,
  THEME_STORAGE_KEY,
} from './theme';

describe('parseRouteHash', () => {
  it('parses empty and default hashes as landing view', () => {
    expect(parseRouteHash('')).toEqual({ view: 'landing' });
    expect(parseRouteHash('#')).toEqual({ view: 'landing' });
    expect(parseRouteHash('#/')).toEqual({ view: 'landing' });
    expect(parseRouteHash('#/unknown-route')).toEqual({ view: 'landing' });
  });

  it('parses landing section hashes correctly', () => {
    const landingSections = [
      'intro',
      'use-cases',
      'software-factory',
      'skill-refinement',
      'security',
      'tech-stack',
      'comparison',
      'quickstart',
      'faq',
    ];
    for (const section of landingSections) {
      expect(parseRouteHash(`#${section}`)).toEqual({ view: 'landing', sectionId: section });
      expect(parseRouteHash(`#/${section}`)).toEqual({ view: 'landing', sectionId: section });
    }
  });

  it('parses docs hashes correctly', () => {
    expect(parseRouteHash('#/docs')).toEqual({
      view: 'docs',
      categoryId: 'getting-started',
      pageId: 'closed-loop-thesis',
      sectionId: undefined,
    });
    expect(parseRouteHash('#/docs/')).toEqual({
      view: 'docs',
      categoryId: 'getting-started',
      pageId: 'closed-loop-thesis',
      sectionId: undefined,
    });
    expect(parseRouteHash('#/docs/architecture')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'two-repo-gitops',
      sectionId: undefined,
    });
    expect(parseRouteHash('#/docs/architecture/tiered-review')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'tiered-review',
      sectionId: undefined,
    });
    expect(parseRouteHash('#section-ingress-and-sessions')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'ingress-and-sessions',
      sectionId: 'ingress-and-sessions',
    });
    expect(
      parseRouteHash('#/docs/architecture/ingress-and-sessions#section-ingress-and-sessions')
    ).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'ingress-and-sessions',
      sectionId: 'ingress-and-sessions',
    });
    expect(parseRouteHash('#/docs/architecture/section-ingress-and-sessions')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'ingress-and-sessions',
      sectionId: 'ingress-and-sessions',
    });
    expect(parseRouteHash('#/docs/architecture#section-tiered-review')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'tiered-review',
      sectionId: 'tiered-review',
    });
    expect(parseRouteHash('#/docs/getting-started#section-tiered-review')).toEqual({
      view: 'docs',
      categoryId: 'getting-started',
      pageId: 'closed-loop-thesis',
      sectionId: 'tiered-review',
    });
    expect(parseRouteHash('#section-nonexistent-anchor')).toEqual({
      view: 'docs',
      categoryId: 'getting-started',
      pageId: 'closed-loop-thesis',
      sectionId: 'nonexistent-anchor',
    });
    expect(parseRouteHash('#/docs/architecture/cognitive-memory#other-anchor')).toEqual({
      view: 'docs',
      categoryId: 'architecture',
      pageId: 'cognitive-memory',
      sectionId: undefined,
    });
  });

  it('parses changelog hashes correctly', () => {
    expect(parseRouteHash('#/changelog')).toEqual({
      view: 'changelog',
      entryId: undefined,
    });
    expect(parseRouteHash('#/changelog/')).toEqual({
      view: 'changelog',
      entryId: undefined,
    });
    expect(parseRouteHash('#/changelog/2026-12-17')).toEqual({
      view: 'changelog',
      entryId: '2026-12-17',
    });
    expect(parseRouteHash('#/changelog/week-of-2026-12-07')).toEqual({
      view: 'changelog',
      entryId: 'week-of-2026-12-07',
    });
  });
});

function clearThemeCookies(): void {
  for (let i = 0; i < 3; i++) document.cookie = 'theme=; path=/; max-age=0';
}

describe('theme helpers and useAerialTheme', () => {
  let metaTag: HTMLMetaElement | null = null;

  beforeEach(() => {
    window.localStorage.clear();
    clearThemeCookies();
    applyTheme('dark');

    metaTag = document.querySelector('meta[name="theme-color"]');
    if (!metaTag) {
      metaTag = document.createElement('meta');
      metaTag.name = 'theme-color';
      metaTag.content = '#181825';
      document.head.appendChild(metaTag);
    }
  });

  afterEach(() => {
    cleanup();
    clearThemeCookies();
    if (metaTag && metaTag.parentNode) {
      metaTag.parentNode.removeChild(metaTag);
    }
  });

  it('reads stored theme from site mirror when cookie is absent', () => {
    clearThemeCookies();
    localStorage.setItem(THEME_STORAGE_KEY, 'light');
    expect(readStoredTheme()).toBe('light');
  });

  it('applies theme and handles localStorage quota error gracefully', () => {
    const setSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementationOnce(() => {
      throw new Error('QuotaExceededError');
    });

    applyTheme('light');

    expect(document.documentElement.dataset.theme).toBe('light');
    expect(document.documentElement.style.colorScheme).toBe('light');
    expect(metaTag?.content).toBe(THEME_COLOR.light);

    setSpy.mockRestore();
  });

  it('notifies subscribers and unsubscribes cleanly', () => {
    const listener = vi.fn();
    const unsub = subscribeTheme(listener);

    applyTheme('light');
    expect(listener).toHaveBeenCalledWith('light');

    unsub();
    listener.mockClear();
    applyTheme('dark');
    expect(listener).not.toHaveBeenCalled();
  });

  it('provides useAerialTheme hook with working toggle and setTheme', () => {
    function ThemeTestComponent() {
      const { theme, toggleTheme, setTheme } = useAerialTheme();
      return (
        <div>
          <span data-testid="current-theme">{theme}</span>
          <button type="button" onClick={toggleTheme} data-testid="toggle-btn">
            Toggle
          </button>
          <button type="button" onClick={() => setTheme('light')} data-testid="set-light-btn">
            Set Light
          </button>
        </div>
      );
    }

    render(<ThemeTestComponent />);
    expect(screen.getByTestId('current-theme').textContent).toBe('dark');

    fireEvent.click(screen.getByTestId('toggle-btn'));
    expect(screen.getByTestId('current-theme').textContent).toBe('light');

    fireEvent.click(screen.getByTestId('set-light-btn'));
    expect(screen.getByTestId('current-theme').textContent).toBe('light');

    fireEvent.click(screen.getByTestId('toggle-btn'));
    expect(screen.getByTestId('current-theme').textContent).toBe('dark');
  });
});

describe('App component', () => {
  beforeEach(() => {
    window.location.hash = '';
    applyTheme('dark');
  });

  afterEach(() => {
    cleanup();
    window.location.hash = '';
  });

  it('renders landing view by default', () => {
    render(<App />);
    expect(screen.getByTestId('landing-view')).toBeTruthy();
  });

  it('skip-to-content link focuses #main-content without changing the active docs route or hash', async () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      window.location.hash = '#/docs/architecture/tiered-review';
      render(<App />);

      const shell = screen.getByTestId('site-shell');
      const skipLink = screen.getByRole('link', { name: 'Skip to main content' });
      expect(shell.firstElementChild).toBe(skipLink);

      const main = document.getElementById('main-content');
      expect(main).toBeTruthy();

      expect(fireEvent.click(skipLink)).toBe(false);
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 0));
      });

      expect(window.location.hash).toBe('#/docs/architecture/tiered-review');
      expect(screen.getByTestId('handbook-view')).toBeTruthy();
      expect(document.activeElement).toBe(main);
      expect(scrollSpy).toHaveBeenCalledWith(main, { behavior: 'smooth' });
    } finally {
      if (originalScrollIntoView) {
        Element.prototype.scrollIntoView = originalScrollIntoView;
      } else {
        delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
      }
    }
  });

  it('applies site-main-docs class to main only on docs routes', () => {
    render(<App />);
    const main = document.getElementById('main-content');
    expect(main).toBeTruthy();
    expect(main?.classList.contains('site-main')).toBe(true);
    expect(main?.classList.contains('site-main-docs')).toBe(false);

    act(() => {
      window.location.hash = '#/docs';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(main?.classList.contains('site-main')).toBe(true);
    expect(main?.classList.contains('site-main-docs')).toBe(true);

    act(() => {
      window.location.hash = '#/';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(main?.classList.contains('site-main-docs')).toBe(false);
  });

  it('scrolls to top when route changes', () => {
    const scrollSpy = vi.fn();
    window.scrollTo = scrollSpy;

    render(<App />);
    expect(scrollSpy).toHaveBeenCalledWith(0, 0);

    scrollSpy.mockClear();
    act(() => {
      window.location.hash = '#/docs/getting-started';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    expect(scrollSpy).toHaveBeenCalledWith(0, 0);

    scrollSpy.mockClear();
    act(() => {
      window.location.hash = '#/intro';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    expect(scrollSpy).toHaveBeenCalledWith(0, 0);
    expect(screen.getByTestId('nav-link-intro').classList.contains('active')).toBe(true);
  });

  it('navigates to handbook view and switches pages via hashchange', () => {
    render(<App />);

    act(() => {
      window.location.hash = '#/docs/getting-started';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByTestId('handbook-category-badge').textContent).toBe('1. GETTING STARTED');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Architecture & Closed-Loop Thesis'
    );

    // First page has no previous page button, but has next page button
    expect(screen.queryByLabelText('Previous page')).toBeNull();
    const nextBtn = screen.getByLabelText('Next page');
    expect(nextBtn).toBeTruthy();
    expect(nextBtn.getAttribute('href')).toBe('#/docs/getting-started/cluster-bootstrap');

    // Switch to Category 5 (architecture / tiered-review)
    act(() => {
      window.location.hash = '#/docs/architecture/tiered-review';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-category-badge').textContent).toBe(
      '5. ARCHITECTURE DEEP-DIVE'
    );
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Tiered Complexity & Code Review Panel'
    );
    expect(screen.getByLabelText('Previous page')).toBeTruthy();
    expect(screen.getByLabelText('Next page')).toBeTruthy();

    // Switch to last page (reference / config-yaml-reference)
    act(() => {
      window.location.hash = '#/docs/reference/config-yaml-reference';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-category-badge').textContent).toBe('6. REFERENCE');
    expect(screen.getByLabelText('Previous page')).toBeTruthy();
    expect(screen.queryByLabelText('Next page')).toBeNull();
  });

  it('falls back to first page if unknown categoryId is requested in docs view', () => {
    render(<App />);

    act(() => {
      window.location.hash = '#/docs/nonexistent-category';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByTestId('handbook-category-badge').textContent).toBe('1. GETTING STARTED');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Architecture & Closed-Loop Thesis'
    );

    const nav = screen.getByRole('navigation', { name: 'Main Navigation' });
    const handbookLink = within(nav).getByTestId('nav-link-handbook');
    expect(handbookLink.getAttribute('href')).toBe('#/docs');
    expect(handbookLink.classList.contains('active')).toBe(true);
    expect(handbookLink.getAttribute('aria-current')).toBe('page');

    const footer = screen.getByRole('contentinfo');
    const footerHandbook = within(footer).getByRole('link', { name: 'Docs' });
    expect(footerHandbook.getAttribute('href')).toBe('#/docs');
  });

  it('opens owning page and scrolls to section when navigating directly to a section hash', () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      render(<App />);

      act(() => {
        window.location.hash = '#section-ingress-and-session-routing';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      expect(screen.getByTestId('handbook-view')).toBeTruthy();
      expect(screen.getByTestId('handbook-category-badge').textContent).toBe(
        '5. ARCHITECTURE DEEP-DIVE'
      );
      expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
        'Stateless Ingress & Durable Sessions'
      );
      const target = screen.getByTestId('section-ingress-and-session-routing');
      expect(target).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(target, { behavior: 'smooth' });
    } finally {
      if (originalScrollIntoView) {
        Element.prototype.scrollIntoView = originalScrollIntoView;
      } else {
        delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
      }
    }
  });

  it('smooth scrolls to landing sections when clicking navbar section links', () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      render(<App />);

      const subNav = screen.getByRole('navigation', { name: 'Overview sections' });

      // Check all 9 section links exist in sub-bar in exact order and target real landing sections
      const introLink = within(subNav).getByTestId('nav-link-intro');
      expect(introLink.getAttribute('href')).toBe('#/');
      expect(introLink.classList.contains('active')).toBe(true);
      expect(introLink.getAttribute('aria-current')).toBe('location');

      const useCasesLink = within(subNav).getByTestId('nav-link-use-cases');
      expect(useCasesLink.getAttribute('href')).toBe('#use-cases');

      const compLink = within(subNav).getByTestId('nav-link-comparison');
      expect(compLink.getAttribute('href')).toBe('#comparison');

      const factoryLink = within(subNav).getByTestId('nav-link-factory');
      expect(factoryLink.getAttribute('href')).toBe('#software-factory');

      const rrsiLink = within(subNav).getByTestId('nav-link-rrsi');
      expect(rrsiLink.getAttribute('href')).toBe('#skill-refinement');

      const securityLink = within(subNav).getByTestId('nav-link-security');
      expect(securityLink.getAttribute('href')).toBe('#security');

      const techStackLink = within(subNav).getByTestId('nav-link-tech-stack');
      expect(techStackLink.getAttribute('href')).toBe('#tech-stack');

      const quickLink = within(subNav).getByTestId('nav-link-quickstart');
      expect(quickLink.getAttribute('href')).toBe('#quickstart');

      const faqLink = within(subNav).getByTestId('nav-link-faq');
      expect(faqLink.getAttribute('href')).toBe('#faq');

      const sectionLinks = subNav.querySelectorAll<HTMLAnchorElement>('.subbar-tab');
      expect(sectionLinks).toHaveLength(9);
      expect(Array.from(sectionLinks).map((link) => link.getAttribute('href'))).toEqual([
        '#/',
        '#comparison',
        '#use-cases',
        '#software-factory',
        '#skill-refinement',
        '#security',
        '#tech-stack',
        '#quickstart',
        '#faq',
      ]);
      for (const link of sectionLinks) {
        const href = link.getAttribute('href');
        const targetId = href === '#/' ? 'intro' : href?.replace(/^#/, '');
        expect(targetId).toBeTruthy();
        expect(document.getElementById(targetId!)).toBeTruthy();
      }

      // Navigate to #use-cases
      act(() => {
        window.location.hash = '#use-cases';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      const sectionUseCases = screen.getByTestId('section-use-cases');
      expect(sectionUseCases).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(sectionUseCases, { behavior: 'smooth' });

      // Navigate to #skill-refinement
      scrollSpy.mockClear();
      act(() => {
        window.location.hash = '#skill-refinement';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      const sectionSkillRefinement = screen.getByTestId('section-skill-refinement');
      expect(sectionSkillRefinement).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(sectionSkillRefinement, { behavior: 'smooth' });

      // Navigate to #security
      scrollSpy.mockClear();
      act(() => {
        window.location.hash = '#security';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      const sectionSecurity = screen.getByTestId('section-security');
      expect(sectionSecurity).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(sectionSecurity, { behavior: 'smooth' });

      // Navigate to #tech-stack
      scrollSpy.mockClear();
      act(() => {
        window.location.hash = '#tech-stack';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      const sectionTechStack = screen.getByTestId('section-tech-stack');
      expect(sectionTechStack).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(sectionTechStack, { behavior: 'smooth' });

      // Navigate to #faq
      scrollSpy.mockClear();
      act(() => {
        window.location.hash = '#faq';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      const sectionFaq = screen.getByTestId('section-faq');
      expect(sectionFaq).toBeTruthy();
      expect(scrollSpy).toHaveBeenCalledWith(sectionFaq, { behavior: 'smooth' });
    } finally {
      if (originalScrollIntoView) {
        Element.prototype.scrollIntoView = originalScrollIntoView;
      } else {
        delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
      }
    }
  });

  it('toggles theme when clicking the theme button in navbar', () => {
    render(<App />);

    const themeBtn = screen.getByLabelText(/Switch to (light|dark) theme/i);
    expect(themeBtn.textContent).toBe('☀️');

    fireEvent.click(themeBtn);
    expect(screen.getByLabelText(/Switch to dark theme/i).textContent).toBe('🌙');

    fireEvent.click(screen.getByLabelText(/Switch to dark theme/i));
    expect(screen.getByLabelText(/Switch to light theme/i).textContent).toBe('☀️');
  });

  it('updates active navbar tab when scrolling up after jumping to FAQ and supports repeat clicks', () => {
    const scrollIntoViewSpy = vi.fn();
    const scrollToSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    const originalScrollTo = window.scrollTo;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollIntoViewSpy(this, ...args);
    };
    window.scrollTo = scrollToSpy;

    const sectionTops: Record<string, number> = {
      comparison: 500,
      'use-cases': 1000,
      'software-factory': 1500,
      'skill-refinement': 1900,
      security: 2300,
      quickstart: 2800,
      faq: 3400,
    };

    const rectSpy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.tagName === 'HEADER') {
        return {
          top: 0,
          bottom: 96,
          left: 0,
          right: 1000,
          width: 1000,
          height: 96,
          x: 0,
          y: 0,
          toJSON: () => ({}),
        };
      }
      const top = sectionTops[this.id] ?? 9999;
      return {
        top,
        bottom: top + 500,
        left: 0,
        right: 1000,
        width: 1000,
        height: 500,
        x: 0,
        y: top,
        toJSON: () => ({}),
      };
    });

    try {
      render(<App />);
      const nav = screen.getByRole('navigation', { name: 'Main Navigation' });
      const overviewLink = within(nav).getByRole('link', { name: 'Overview' });
      const subNav = screen.getByRole('navigation', { name: 'Overview sections' });
      const introLink = within(subNav).getByTestId('nav-link-intro');
      const useCasesLink = within(subNav).getByTestId('nav-link-use-cases');
      const comparisonLink = within(subNav).getByTestId('nav-link-comparison');
      const rrsiLink = within(subNav).getByTestId('nav-link-rrsi');
      const securityLink = within(subNav).getByTestId('nav-link-security');
      const faqLink = within(subNav).getByTestId('nav-link-faq');

      // Intro tab is active on initial load at y = 0
      expect(introLink.classList.contains('active')).toBe(true);

      // Jump to FAQ via hash
      act(() => {
        window.location.hash = '#faq';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });
      expect(faqLink.classList.contains('active')).toBe(true);
      expect(introLink.classList.contains('active')).toBe(false);
      expect(overviewLink.classList.contains('active')).toBe(true);

      // Scroll up to Security
      sectionTops.comparison = -1800;
      sectionTops['use-cases'] = -1300;
      sectionTops['software-factory'] = -800;
      sectionTops['skill-refinement'] = -400;
      sectionTops.security = 80;
      sectionTops.quickstart = 600;
      sectionTops.faq = 1200;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(securityLink.classList.contains('active')).toBe(true);
      expect(faqLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('#security');

      // Scroll up to RRSI
      sectionTops.comparison = -1400;
      sectionTops['use-cases'] = -900;
      sectionTops['software-factory'] = -400;
      sectionTops['skill-refinement'] = 80;
      sectionTops.security = 500;
      sectionTops.quickstart = 1000;
      sectionTops.faq = 1600;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(rrsiLink.classList.contains('active')).toBe(true);
      expect(securityLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('#skill-refinement');

      // Scroll up to Comparison
      sectionTops.comparison = 80;
      sectionTops['use-cases'] = 600;
      sectionTops['software-factory'] = 1100;
      sectionTops['skill-refinement'] = 1500;
      sectionTops.security = 1900;
      sectionTops.quickstart = 2400;
      sectionTops.faq = 3000;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(comparisonLink.classList.contains('active')).toBe(true);
      expect(rrsiLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('#comparison');

      // Scroll up to top (above Comparison) -> Intro & Overview become active again and clear hash
      sectionTops.comparison = 500;
      sectionTops['use-cases'] = 1000;
      sectionTops['software-factory'] = 1500;
      sectionTops['skill-refinement'] = 1900;
      sectionTops.security = 2300;
      sectionTops.quickstart = 2800;
      sectionTops.faq = 3400;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(introLink.classList.contains('active')).toBe(true);
      expect(overviewLink.classList.contains('active')).toBe(true);
      expect(comparisonLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('');

      // Clicking FAQ again while hash is still #faq scrolls to FAQ and activates it
      scrollIntoViewSpy.mockClear();
      fireEvent.click(faqLink);
      expect(faqLink.classList.contains('active')).toBe(true);
      expect(introLink.classList.contains('active')).toBe(false);
      expect(scrollIntoViewSpy).toHaveBeenCalledWith(screen.getByTestId('section-faq'), { behavior: 'smooth' });

      // Clicking Intro scrolls back to top and activates Intro
      scrollToSpy.mockClear();
      fireEvent.click(introLink);
      expect(introLink.classList.contains('active')).toBe(true);
      expect(faqLink.classList.contains('active')).toBe(false);
      expect(scrollToSpy).toHaveBeenCalledWith(0, 0);

      // Clicking Overview scrolls back to top and activates Overview
      scrollToSpy.mockClear();
      fireEvent.click(overviewLink);
      expect(overviewLink.classList.contains('active')).toBe(true);
      expect(introLink.classList.contains('active')).toBe(true);
      expect(scrollToSpy).toHaveBeenCalledWith(0, 0);

      // Clicking footer Overview link also scrolls to top
      scrollToSpy.mockClear();
      fireEvent.click(within(screen.getByRole('contentinfo')).getByRole('link', { name: 'Overview' }));
      expect(scrollToSpy).toHaveBeenCalledWith(0, 0);

      // Clicking brand link also scrolls to top
      scrollToSpy.mockClear();
      fireEvent.click(screen.getByRole('link', { name: 'Aerial Home' }));
      expect(scrollToSpy).toHaveBeenCalledWith(0, 0);

      // Clicking Use Cases, Comparison, RRSI, and Security from landing activates them, and clicking while in docs view is a no-op until hashchange
      fireEvent.click(useCasesLink);
      expect(useCasesLink.classList.contains('active')).toBe(true);

      fireEvent.click(comparisonLink);
      expect(comparisonLink.classList.contains('active')).toBe(true);

      fireEvent.click(rrsiLink);
      expect(rrsiLink.classList.contains('active')).toBe(true);

      fireEvent.click(securityLink);
      expect(securityLink.classList.contains('active')).toBe(true);
      expect(scrollIntoViewSpy).toHaveBeenCalledWith(screen.getByTestId('section-security'), { behavior: 'smooth' });

      act(() => {
        window.location.hash = '#/docs/getting-started';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });
      expect(screen.getByTestId('handbook-view')).toBeTruthy();
      expect(screen.queryByRole('navigation', { name: 'Overview sections' })).toBeNull();

      // Clicking brand link while on docs view hits the non-landing guard cleanly
      scrollToSpy.mockClear();
      fireEvent.click(screen.getByRole('link', { name: 'Aerial Home' }));
      expect(scrollToSpy).not.toHaveBeenCalled();
    } finally {
      rectSpy.mockRestore();
      window.scrollTo = originalScrollTo;
      if (originalScrollIntoView) {
        Element.prototype.scrollIntoView = originalScrollIntoView;
      } else {
        delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
      }
    }
  });

  it('renders consistent 2-tab top bar and contextual 6-category handbook sub-bar on docs routes', () => {
    render(<App />);

    // Landing route: 3 top tabs + 8 Overview sub-bar links
    const mainNav = screen.getByRole('navigation', { name: 'Main Navigation' });
    expect(within(mainNav).getAllByRole('link').map((l) => l.textContent)).toEqual([
      'Overview',
      'Docs',
      'Changelog',
    ]);
    expect(within(mainNav).getByRole('link', { name: 'Overview' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('navigation', { name: 'Overview sections' })).toBeTruthy();

    // Navigate to #/docs/reference/config-reference
    act(() => {
      window.location.hash = '#/docs/reference/config-reference';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    // Top bar still has strictly 3 tabs
    expect(within(mainNav).getAllByRole('link').map((l) => l.textContent)).toEqual([
      'Overview',
      'Docs',
      'Changelog',
    ]);

    // Sub-bar switches to all 6 HANDBOOK_CATEGORIES tabs
    const handbookSubNav = screen.getByRole('navigation', { name: 'Docs sections' });
    const catLinks = handbookSubNav.querySelectorAll<HTMLAnchorElement>('.subbar-tab');
    expect(catLinks).toHaveLength(HANDBOOK_CATEGORIES.length);

    for (const cat of HANDBOOK_CATEGORIES) {
      const link = within(handbookSubNav).getByTestId(`subbar-cat-${cat.id}`);
      expect(link.getAttribute('href')).toBe(`#/docs/${cat.id}/${cat.pages[0]!.id}`);
      if (cat.id === 'reference') {
        expect(link.classList.contains('active')).toBe(true);
        expect(link.getAttribute('aria-current')).toBe('page');
      } else {
        expect(link.classList.contains('active')).toBe(false);
        expect(link.getAttribute('aria-current')).toBeNull();
      }
    }
  });

  it('navigates to changelog view and updates contextual sub-bar filters', () => {
    render(<App />);

    act(() => {
      window.location.hash = '#/changelog';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('changelog-view')).toBeTruthy();
    const mainNav = screen.getByRole('navigation', { name: 'Main Navigation' });
    const changelogLink = within(mainNav).getByTestId('nav-link-changelog');
    expect(changelogLink.classList.contains('active')).toBe(true);
    expect(changelogLink.getAttribute('aria-current')).toBe('page');

    const changelogSubGroup = screen.getByRole('group', { name: 'Changelog filters' });
    const dailyTab = within(changelogSubGroup).getByTestId('subbar-changelog-day');
    fireEvent.click(dailyTab);
    expect(dailyTab.hasAttribute('data-pressed')).toBe(true);
    expect(dailyTab.getAttribute('aria-pressed')).toBe('true');
    // Re-clicking active toggle keeps it selected
    fireEvent.click(dailyTab);
    expect(dailyTab.getAttribute('aria-pressed')).toBe('true');

    // Deep link to a changelog entry ID
    act(() => {
      window.location.hash = '#/changelog/2026-12-17';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    expect(screen.getByTestId('changelog-view')).toBeTruthy();
  });

  it('opens and toggles handbook search modal via navbar button, Cmd/Ctrl+K, and / shortcut', () => {
    render(<App />);

    const searchBtn = screen.getByTestId('navbar-search-btn');
    expect(searchBtn.getAttribute('aria-label')).toBe('Search docs');
    expect(searchBtn.textContent).toContain('Search docs...');
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();

    // Open via navbar button
    fireEvent.click(searchBtn);
    expect(screen.getByRole('dialog', { name: 'Search docs' })).toBeTruthy();

    // Close via Cmd+K toggle
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();

    // Open via Ctrl+K toggle
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    expect(screen.getByRole('dialog', { name: 'Search docs' })).toBeTruthy();

    // Close via Escape
    fireEvent.keyDown(screen.getByTestId('handbook-search-dialog'), { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();

    // "/" shortcut does NOT open when focused inside an input
    const tempInput = document.createElement('input');
    document.body.appendChild(tempInput);
    tempInput.focus();
    fireEvent.keyDown(tempInput, { key: '/' });
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();
    tempInput.remove();

    // "/" shortcut opens when not in an editable element
    fireEvent.keyDown(window, { key: '/' });
    expect(screen.getByRole('dialog', { name: 'Search docs' })).toBeTruthy();

    // Closing via the close button closes the modal
    fireEvent.click(screen.getByTestId('handbook-search-close'));
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();

    // Closing via backdrop also closes the modal
    fireEvent.click(searchBtn);
    fireEvent.click(screen.getByTestId('handbook-search-backdrop'));
    expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();
  });

  it('scrolls active subbar tab into view when clipped on either edge', () => {
    const origClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
    const origOffsetLeft = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetLeft');
    const origOffsetWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth');
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 200 });
    Object.defineProperty(HTMLElement.prototype, 'offsetLeft', { configurable: true, get: () => 300 });
    Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 100 });
    try {
      render(<App />);
      const subbarContainer = screen.getByRole('navigation', { name: 'Overview sections' }).parentElement!;
      expect(subbarContainer.scrollLeft).toBe(200);

      // Move viewport past tabLeft so tabLeft < viewLeft triggers left scroll
      subbarContainer.scrollLeft = 400;
      act(() => {
        window.location.hash = '#faq';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });
      expect(subbarContainer.scrollLeft).toBe(300);
    } finally {
      if (origClientWidth) Object.defineProperty(HTMLElement.prototype, 'clientWidth', origClientWidth);
      if (origOffsetLeft) Object.defineProperty(HTMLElement.prototype, 'offsetLeft', origOffsetLeft);
      if (origOffsetWidth) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', origOffsetWidth);
    }
  });

  it('shows Mac shortcut badge when running on macOS platform', () => {
    const platformSpy = vi.spyOn(window.navigator, 'platform', 'get').mockReturnValue('MacIntel');
    try {
      render(<App />);
      expect(screen.getByTestId('navbar-search-btn').textContent).toContain('⌘K');
    } finally {
      platformSpy.mockRestore();
    }
  });
});

describe('resolveActiveLandingSection', () => {
  const sections = [
    { id: 'use-cases', top: 400 },
    { id: 'software-factory', top: 1000 },
    { id: 'comparison', top: 1600 },
    { id: 'quickstart', top: 2200 },
    { id: 'faq', top: 2800 },
  ];

  it('returns undefined when empty or when above the first section', () => {
    expect(resolveActiveLandingSection([])).toBeUndefined();
    expect(resolveActiveLandingSection(sections)).toBeUndefined();
  });

  it('returns the last section whose top is at or above the offset', () => {
    const scrolled = [
      { id: 'use-cases', top: -800 },
      { id: 'software-factory', top: -200 },
      { id: 'comparison', top: 100 },
      { id: 'quickstart', top: 700 },
      { id: 'faq', top: 1300 },
    ];
    expect(resolveActiveLandingSection(scrolled)).toBe('comparison');
    expect(resolveActiveLandingSection(scrolled, { offsetPx: 50 })).toBe('software-factory');
  });

  it('selects the last section when scrolled to the bottom of the page', () => {
    expect(resolveActiveLandingSection(sections, { atBottom: true })).toBe('faq');
  });
});

describe('resolveScrollSpyOffsetPx', () => {
  it('exceeds computed scroll-margin-top and header height with headroom', () => {
    const header = document.createElement('header');
    vi.spyOn(header, 'getBoundingClientRect').mockReturnValue({
      top: 0,
      bottom: 108,
      left: 0,
      right: 1000,
      width: 1000,
      height: 108,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    const section = document.createElement('section');
    section.style.scrollMarginTop = '150px';
    document.body.appendChild(section);
    try {
      expect(resolveScrollSpyOffsetPx(null, null)).toBe(120);
      expect(resolveScrollSpyOffsetPx(header, null)).toBe(132);
      expect(resolveScrollSpyOffsetPx(header, section)).toBe(174);
    } finally {
      section.remove();
    }
  });
});

describe('syncLandingSectionHash', () => {
  afterEach(() => {
    window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}`);
  });

  it('updates and clears window.location.hash via replaceState without redundant writes', () => {
    const replaceSpy = vi.spyOn(window.history, 'replaceState');
    try {
      syncLandingSectionHash(undefined);
      expect(replaceSpy).not.toHaveBeenCalled();

      syncLandingSectionHash('comparison');
      expect(window.location.hash).toBe('#comparison');
      expect(replaceSpy).toHaveBeenCalledTimes(1);

      syncLandingSectionHash('comparison');
      expect(replaceSpy).toHaveBeenCalledTimes(1);

      syncLandingSectionHash(undefined);
      expect(window.location.hash).toBe('');
      expect(replaceSpy).toHaveBeenCalledTimes(2);
    } finally {
      replaceSpy.mockRestore();
    }
  });
});
