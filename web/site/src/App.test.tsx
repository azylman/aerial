import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  App,
  parseRouteHash,
  resolveActiveLandingSection,
  syncLandingSectionHash,
  useAerialTheme,
} from './App';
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
      'use-cases',
      'software-factory',
      'skill-refinement',
      'security',
      'observability',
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
    expect(parseRouteHash('#/docs')).toEqual({ view: 'docs', chapterId: 'overview', sectionId: undefined });
    expect(parseRouteHash('#/docs/')).toEqual({ view: 'docs', chapterId: 'overview', sectionId: undefined });
    expect(parseRouteHash('#/docs/software-factory')).toEqual({
      view: 'docs',
      chapterId: 'software-factory',
      sectionId: undefined,
    });
    expect(parseRouteHash('#section-stateless-ingress')).toEqual({
      view: 'docs',
      chapterId: 'multimodal-agent',
      sectionId: 'stateless-ingress',
    });
    expect(parseRouteHash('#/docs/multimodal-agent#section-stateless-ingress')).toEqual({
      view: 'docs',
      chapterId: 'multimodal-agent',
      sectionId: 'stateless-ingress',
    });
    expect(parseRouteHash('#/docs/multimodal-agent/section-stateless-ingress')).toEqual({
      view: 'docs',
      chapterId: 'multimodal-agent',
      sectionId: 'stateless-ingress',
    });
    expect(parseRouteHash('#section-nonexistent-anchor')).toEqual({
      view: 'docs',
      chapterId: 'overview',
      sectionId: 'nonexistent-anchor',
    });
    expect(parseRouteHash('#/docs/multimodal-agent#other-anchor')).toEqual({
      view: 'docs',
      chapterId: 'multimodal-agent',
      sectionId: undefined,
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

  it('scrolls to top when route changes', () => {
    const scrollSpy = vi.fn();
    window.scrollTo = scrollSpy;

    render(<App />);
    expect(scrollSpy).toHaveBeenCalledWith(0, 0);

    scrollSpy.mockClear();
    act(() => {
      window.location.hash = '#/docs/overview';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    expect(scrollSpy).toHaveBeenCalledWith(0, 0);
  });

  it('navigates to handbook view and switches chapters via hashchange', () => {
    render(<App />);

    act(() => {
      window.location.hash = '#/docs/overview';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByText('CHAPTER 1')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview & Why Aerial');

    // First chapter has no previous chapter button, but has next chapter button
    expect(screen.queryByLabelText('Previous chapter')).toBeNull();
    const nextBtn = screen.getByLabelText('Next chapter');
    expect(nextBtn).toBeTruthy();
    expect(nextBtn.getAttribute('href')).toBe('#/docs/getting-started');

    // Switch to Chapter 4 (software-factory)
    act(() => {
      window.location.hash = '#/docs/software-factory';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByText('CHAPTER 4')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('The Autonomous Software Factory');
    expect(screen.getByLabelText('Previous chapter')).toBeTruthy();
    expect(screen.getByLabelText('Next chapter')).toBeTruthy();

    // Switch to last chapter (customization-day2)
    act(() => {
      window.location.hash = '#/docs/customization-day2';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByText('CHAPTER 7')).toBeTruthy();
    expect(screen.getByLabelText('Previous chapter')).toBeTruthy();
    expect(screen.queryByLabelText('Next chapter')).toBeNull();
  });

  it('falls back to Chapter 1 if unknown chapterId is requested in docs view', () => {
    render(<App />);

    act(() => {
      window.location.hash = '#/docs/nonexistent-chapter';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByText('CHAPTER 1')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview & Why Aerial');

    const select = screen.getByLabelText('Chapter quick-jump') as HTMLSelectElement;
    expect(select.value).toBe('overview');

    const nav = screen.getByRole('navigation', { name: 'Main Navigation' });
    const handbookLink = within(nav).getByTestId('nav-link-handbook');
    expect(handbookLink.getAttribute('href')).toBe('#/docs');
    expect(handbookLink.classList.contains('active')).toBe(true);
    expect(handbookLink.getAttribute('aria-current')).toBe('page');

    const footer = screen.getByRole('contentinfo');
    expect(footer.textContent).toContain(
      'AERIAL // Homelab Application Platform, Software Factory & AI Agent — Apache-2.0',
    );
    const footerHandbook = within(footer).getByRole('link', { name: 'Handbook' });
    expect(footerHandbook.getAttribute('href')).toBe('#/docs');
  });

  it('handles chapter jump dropdown selection', () => {
    render(<App />);

    const select = screen.getByLabelText('Chapter quick-jump');
    fireEvent.change(select, { target: { value: 'application-platform' } });
    expect(window.location.hash).toBe('#/docs/application-platform');
  });

  it('opens owning chapter and scrolls to section when navigating directly to a section hash', () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      render(<App />);

      act(() => {
        window.location.hash = '#section-stateless-ingress';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });

      expect(screen.getByTestId('handbook-view')).toBeTruthy();
      expect(screen.getByText('CHAPTER 5')).toBeTruthy();
      expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('The Multimodal AI Agent');
      const target = screen.getByTestId('section-stateless-ingress');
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

      const nav = screen.getByRole('navigation', { name: 'Main Navigation' });

      // Check all 7 section links exist in navbar in exact order and target real landing sections
      const useCasesLink = within(nav).getByTestId('nav-link-use-cases');
      expect(useCasesLink.getAttribute('href')).toBe('#use-cases');

      const compLink = within(nav).getByTestId('nav-link-comparison');
      expect(compLink.getAttribute('href')).toBe('#comparison');

      const factoryLink = within(nav).getByTestId('nav-link-factory');
      expect(factoryLink.getAttribute('href')).toBe('#software-factory');

      const rrsiLink = within(nav).getByTestId('nav-link-rrsi');
      expect(rrsiLink.getAttribute('href')).toBe('#skill-refinement');

      const securityLink = within(nav).getByTestId('nav-link-security');
      expect(securityLink.getAttribute('href')).toBe('#security');

      const quickLink = within(nav).getByTestId('nav-link-quickstart');
      expect(quickLink.getAttribute('href')).toBe('#quickstart');

      const faqLink = within(nav).getByTestId('nav-link-faq');
      expect(faqLink.getAttribute('href')).toBe('#faq');

      const sectionLinks = nav.querySelectorAll<HTMLAnchorElement>('.nav-section-link');
      expect(sectionLinks).toHaveLength(7);
      expect(Array.from(sectionLinks).map((link) => link.getAttribute('href'))).toEqual([
        '#use-cases',
        '#comparison',
        '#software-factory',
        '#skill-refinement',
        '#security',
        '#quickstart',
        '#faq',
      ]);
      for (const link of sectionLinks) {
        const targetId = link.getAttribute('href')?.replace(/^#/, '');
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
      'use-cases': 500,
      comparison: 1000,
      'software-factory': 1500,
      'skill-refinement': 1900,
      security: 2300,
      quickstart: 2800,
      faq: 3400,
    };

    const rectSpy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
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
      const useCasesLink = within(nav).getByTestId('nav-link-use-cases');
      const comparisonLink = within(nav).getByTestId('nav-link-comparison');
      const rrsiLink = within(nav).getByTestId('nav-link-rrsi');
      const securityLink = within(nav).getByTestId('nav-link-security');
      const faqLink = within(nav).getByTestId('nav-link-faq');

      // Jump to FAQ via hash
      act(() => {
        window.location.hash = '#faq';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });
      expect(faqLink.classList.contains('active')).toBe(true);
      expect(overviewLink.classList.contains('active')).toBe(false);

      // Scroll up to Security
      sectionTops['use-cases'] = -1800;
      sectionTops.comparison = -1300;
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
      sectionTops['use-cases'] = -1400;
      sectionTops.comparison = -900;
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
      sectionTops['use-cases'] = -500;
      sectionTops.comparison = 80;
      sectionTops['software-factory'] = 600;
      sectionTops['skill-refinement'] = 1000;
      sectionTops.security = 1400;
      sectionTops.quickstart = 1900;
      sectionTops.faq = 2500;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(comparisonLink.classList.contains('active')).toBe(true);
      expect(rrsiLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('#comparison');

      // Scroll up to top (above Use Cases) -> Overview becomes active again and clears hash
      sectionTops['use-cases'] = 500;
      sectionTops.comparison = 1000;
      sectionTops['software-factory'] = 1500;
      sectionTops['skill-refinement'] = 1900;
      sectionTops.security = 2300;
      sectionTops.quickstart = 2800;
      sectionTops.faq = 3400;
      act(() => {
        window.dispatchEvent(new Event('scroll'));
      });
      expect(overviewLink.classList.contains('active')).toBe(true);
      expect(comparisonLink.classList.contains('active')).toBe(false);
      expect(window.location.hash).toBe('');

      // Clicking FAQ again while hash is still #faq scrolls to FAQ and activates it
      scrollIntoViewSpy.mockClear();
      fireEvent.click(faqLink);
      expect(faqLink.classList.contains('active')).toBe(true);
      expect(scrollIntoViewSpy).toHaveBeenCalledWith(screen.getByTestId('section-faq'), { behavior: 'smooth' });

      // Clicking Overview scrolls back to top and activates Overview
      scrollToSpy.mockClear();
      fireEvent.click(overviewLink);
      expect(overviewLink.classList.contains('active')).toBe(true);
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
        window.location.hash = '#/docs/overview';
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      });
      fireEvent.click(faqLink);
      expect(screen.getByTestId('handbook-view')).toBeTruthy();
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
