import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  filterCategories,
  findPageBySection,
  HANDBOOK_CATEGORIES,
  type HandbookCategory,
  resolveHandbookRoute,
} from '../data/chapters';
import { HandbookView } from './HandbookView';

const FIXTURE_CATEGORIES: readonly HandbookCategory[] = [
  {
    id: 'overview',
    number: 1,
    title: 'Fixture Overview',
    summary: 'Synthetic overview summary for rich rendering and filter coverage.',
    pages: [
      {
        id: 'closed-loop-thesis',
        title: 'Fixture Thesis Page',
        summary: 'Synthetic thesis page summary.',
        sections: [
          {
            id: 'closed-loop-thesis',
            title: 'Synthetic Thesis Section',
            lead: 'Synthetic lead paragraph for testing.',
            paragraphs: ['Synthetic body paragraph mentioning single-service ownership.'],
            steps: ['Run staged verification before submitting.'],
            bullets: ['Hermetic verification: bullet item with `verify.sh`'],
            tables: [
              {
                caption: 'Synthetic Spec Table',
                headers: ['Setting', 'Default'],
                rows: [['`verify_mode`', '**strict**']],
              },
            ],
            diagram: {
              id: 'two-repo-gitops',
              caption: 'Two-repo GitOps sync diagram',
            },
            checkpoint: 'All `verify.sh` checks exit with status `0`.',
            codeSnippets: [
              {
                language: 'bash',
                caption: 'Hermetic staged verification workflow',
                code: './scripts/verify.sh --staged',
              },
              {
                code: 'echo fallback-lang',
              },
            ],
            callout: {
              type: 'important',
              title: 'Synthetic Callout Title',
              text: 'Synthetic callout body text for search and rendering.',
            },
          },
          {
            id: 'second-subsection',
            title: 'Second Subsection',
            paragraphs: ['Additional details for TOC rendering.'],
            steps: ['Confirm cluster state before rotating credentials.'],
            callout: {
              type: 'warning',
              title: 'Pre-Action Warning',
              text: 'Do not rotate credentials during an active rollout.',
            },
          },
        ],
        relatedPages: [
          {
            categoryId: 'getting-started',
            pageId: 'secrets-and-auth',
            label: 'Infisical Machine Identity',
            relation: 'how-to',
          },
          {
            categoryId: 'overview',
            pageId: 'closed-loop-thesis',
            label: 'Self Reference Without Badge',
          },
        ],
      },
    ],
  },
  {
    id: 'getting-started',
    number: 2,
    title: 'Fixture Getting Started',
    summary: 'Second synthetic category for pagination and search fallback.',
    pages: [
      {
        id: 'secrets-and-auth',
        title: 'Infisical Machine Identity',
        summary: 'Second page summary.',
        sections: [
          {
            id: 'secrets-and-auth',
            title: 'Infisical Machine Identity',
            paragraphs: ['Second category body text.'],
            codeSnippets: [
              {
                language: 'yaml',
                caption: 'CoreDNS rewrite configuration',
                code: 'kind: ConfigMap',
              },
            ],
            callout: {
              type: 'tip',
              title: 'Resource Adoption Safeguard',
              text: 'Prevent Flux kustomize-controller from deleting active workloads.',
            },
          },
        ],
      },
    ],
  },
];

describe('handbook data helpers', () => {
  it('resolves valid and fallback routes cleanly', () => {
    expect(resolveHandbookRoute()).toEqual({
      category: HANDBOOK_CATEGORIES[0],
      page: HANDBOOK_CATEGORIES[0]!.pages[0],
    });
    expect(resolveHandbookRoute('architecture')).toEqual({
      category: HANDBOOK_CATEGORIES[4],
      page: HANDBOOK_CATEGORIES[4]!.pages[0],
    });
    expect(resolveHandbookRoute('architecture', 'tiered-review').page.id).toBe('tiered-review');
    expect(resolveHandbookRoute('architecture', 'missing-page').page.id).toBe('two-repo-gitops');
    expect(resolveHandbookRoute('missing-category', 'missing-page').page.id).toBe(
      'closed-loop-thesis'
    );
  });

  it('finds pages by page id or subsection id', () => {
    expect(findPageBySection('tiered-review')).toEqual({
      categoryId: 'architecture',
      pageId: 'tiered-review',
    });
    expect(findPageBySection('second-subsection', FIXTURE_CATEGORIES)).toEqual({
      categoryId: 'overview',
      pageId: 'closed-loop-thesis',
    });
    expect(findPageBySection('nonexistent-id')).toBeUndefined();
  });
});

describe('filterCategories helper', () => {
  it('returns all categories when query is empty or whitespace', () => {
    expect(filterCategories(HANDBOOK_CATEGORIES, '')).toHaveLength(HANDBOOK_CATEGORIES.length);
    expect(filterCategories(HANDBOOK_CATEGORIES, '   ')).toHaveLength(HANDBOOK_CATEGORIES.length);
  });

  it('matches category by title, summary, and number formatting', () => {
    const byTitle = filterCategories(HANDBOOK_CATEGORIES, 'Day-2 Operations');
    expect(byTitle).toHaveLength(1);
    expect(byTitle[0]!.id).toBe('operations');
    expect(byTitle[0]!.pages).toHaveLength(4);

    const bySummary = filterCategories(HANDBOOK_CATEGORIES, 'bootstrap a k3s cluster');
    const gettingStartedMatch = bySummary.find((c) => c.id === 'getting-started');
    expect(gettingStartedMatch).toBeTruthy();
    expect(gettingStartedMatch!.pages).toHaveLength(HANDBOOK_CATEGORIES[0]!.pages.length);

    const cat1 = filterCategories(HANDBOOK_CATEGORIES, 'category 1');
    expect(cat1).toHaveLength(1);
    expect(cat1[0]!.number).toBe(1);

    const ch2 = filterCategories(HANDBOOK_CATEGORIES, 'ch. 2');
    expect(ch2).toHaveLength(1);
    expect(ch2[0]!.number).toBe(2);

    const cat3 = filterCategories(HANDBOOK_CATEGORIES, 'cat 3');
    expect(cat3).toHaveLength(1);
    expect(cat3[0]!.number).toBe(3);
  });

  it('matches page by title, summary, and subsection contents', () => {
    const byPageTitle = filterCategories(FIXTURE_CATEGORIES, 'Fixture Thesis Page');
    expect(byPageTitle).toHaveLength(1);
    expect(byPageTitle[0]!.id).toBe('overview');
    expect(byPageTitle[0]!.pages[0]!.sections).toHaveLength(2);

    const byPageSummary = filterCategories(FIXTURE_CATEGORIES, 'Synthetic thesis page summary');
    expect(byPageSummary).toHaveLength(1);
    expect(byPageSummary[0]!.id).toBe('overview');

    const bySectionTitle = filterCategories(FIXTURE_CATEGORIES, 'Second Subsection');
    expect(bySectionTitle).toHaveLength(1);
    expect(bySectionTitle[0]!.pages[0]!.sections).toHaveLength(1);

    const bySectionLead = filterCategories(FIXTURE_CATEGORIES, 'Synthetic lead paragraph');
    expect(bySectionLead).toHaveLength(1);
    expect(bySectionLead[0]!.id).toBe('overview');

    const byParagraph = filterCategories(FIXTURE_CATEGORIES, 'single-service ownership');
    expect(byParagraph).toHaveLength(1);
    expect(byParagraph[0]!.id).toBe('overview');

    const byStep = filterCategories(FIXTURE_CATEGORIES, 'staged verification before submitting');
    expect(byStep).toHaveLength(1);
    expect(byStep[0]!.id).toBe('overview');

    const byBullet = filterCategories(FIXTURE_CATEGORIES, 'Hermetic verification');
    expect(byBullet).toHaveLength(1);
    expect(byBullet[0]!.id).toBe('overview');

    const byCheckpoint = filterCategories(FIXTURE_CATEGORIES, 'exit with status');
    expect(byCheckpoint).toHaveLength(1);
    expect(byCheckpoint[0]!.id).toBe('overview');

    const byDiagramCaption = filterCategories(FIXTURE_CATEGORIES, 'GitOps sync diagram');
    expect(byDiagramCaption).toHaveLength(1);
    expect(byDiagramCaption[0]!.id).toBe('overview');

    const byTableCaption = filterCategories(FIXTURE_CATEGORIES, 'Synthetic Spec Table');
    expect(byTableCaption).toHaveLength(1);
    expect(byTableCaption[0]!.id).toBe('overview');

    const byTableHeader = filterCategories(FIXTURE_CATEGORIES, 'Setting');
    expect(byTableHeader).toHaveLength(1);
    expect(byTableHeader[0]!.id).toBe('overview');

    const byTableCell = filterCategories(FIXTURE_CATEGORIES, 'verify_mode');
    expect(byTableCell).toHaveLength(1);
    expect(byTableCell[0]!.id).toBe('overview');
  });

  it('matches subsection by code snippet code/caption and callout title/text', () => {
    const byCode = filterCategories(FIXTURE_CATEGORIES, 'verify.sh --staged');
    expect(byCode).toHaveLength(1);
    expect(byCode[0]!.id).toBe('overview');

    const byCaption = filterCategories(FIXTURE_CATEGORIES, 'CoreDNS rewrite configuration');
    expect(byCaption).toHaveLength(1);
    expect(byCaption[0]!.id).toBe('getting-started');

    const byCalloutTitle = filterCategories(FIXTURE_CATEGORIES, 'Synthetic Callout Title');
    expect(byCalloutTitle).toHaveLength(1);
    expect(byCalloutTitle[0]!.id).toBe('overview');

    const byCalloutText = filterCategories(FIXTURE_CATEGORIES, 'prevent Flux kustomize-controller');
    expect(byCalloutText).toHaveLength(1);
    expect(byCalloutText[0]!.id).toBe('getting-started');
  });
});

describe('HandbookView component', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('renders 2-level sidebar with 6 categories and default first page when props are omitted', () => {
    render(<HandbookView />);

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByTestId('handbook-category-badge').textContent).toBe('1. Getting Started');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Architecture & Closed-Loop Thesis'
    );

    const sidebar = screen.getByTestId('handbook-nav-list');
    expect(sidebar.querySelectorAll('[data-testid^="handbook-category-"]')).toHaveLength(6);
    expect(sidebar.querySelectorAll('[data-testid^="handbook-nav-link-"]')).toHaveLength(31);

    expect(screen.queryByTestId('prev-page-btn')).toBeNull();
    const nextBtn = screen.getByTestId('next-page-btn');
    expect(nextBtn.getAttribute('href')).toBe('#/docs/getting-started/cluster-bootstrap');
    expect(nextBtn.getAttribute('aria-label')).toBe(
      `Next page: ${nextBtn.textContent?.trim()}`
    );
  });

  it('hides TOC and renders cleanly when a page has no sections', () => {
    const emptySectionCategories: readonly HandbookCategory[] = [
      {
        id: 'overview',
        number: 1,
        title: 'Empty',
        summary: 'Empty category summary.',
        pages: [
          {
            id: 'empty-page',
            title: 'Empty Page',
            summary: 'Summary with no subsections.',
            sections: [],
          },
        ],
      },
    ];

    render(
      <HandbookView
        categoryId="overview"
        pageId="empty-page"
        categories={emptySectionCategories}
      />
    );

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Empty Page');
    expect(screen.queryByTestId('handbook-toc-rail')).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Section table of contents' })).toBeNull();
  });

  it('hides redundant On This Page TOC when a single section matches page title', () => {
    render(
      <HandbookView
        categoryId="getting-started"
        pageId="secrets-and-auth"
        categories={FIXTURE_CATEGORIES}
      />
    );

    expect(screen.queryByRole('navigation', { name: 'Section table of contents' })).toBeNull();
    expect(screen.getByTestId('section-secrets-and-auth').textContent).toContain(
      'Second category body text.'
    );
  });

  it('supports cross-category linear Prev/Next pagination', () => {
    render(<HandbookView categoryId="getting-started" pageId="first-hour" />);

    const prevBtn = screen.getByTestId('prev-page-btn');
    const nextBtn = screen.getByTestId('next-page-btn');
    expect(prevBtn.getAttribute('href')).toBe('#/docs/getting-started/configuration');
    expect(prevBtn.getAttribute('aria-label')).toBe(
      `Previous page: ${prevBtn.textContent?.trim()}`
    );
    expect(nextBtn.getAttribute('href')).toBe('#/docs/using-and-customizing/multi-engine-cli');
    expect(nextBtn.getAttribute('aria-label')).toBe(
      `Next page: ${nextBtn.textContent?.trim()}`
    );
  });

  it('updates rendered page when categoryId or pageId changes', () => {
    const { rerender } = render(
      <HandbookView categoryId="getting-started" pageId="closed-loop-thesis" />
    );

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Architecture & Closed-Loop Thesis'
    );

    rerender(<HandbookView categoryId="getting-started" pageId="first-hour" />);

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('First-Hour Walkthrough');
  });

  it('renders rich section elements and TOC with custom categories', () => {
    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    expect(
      screen.getByTestId('handbook-nav-link-overview-closed-loop-thesis').getAttribute('aria-current')
    ).toBe('page');
    expect(
      screen
        .getByTestId('handbook-nav-link-getting-started-secrets-and-auth')
        .getAttribute('aria-current')
    ).toBeNull();

    const toc = screen.getByRole('navigation', { name: 'Section table of contents' });
    expect(within(toc).getByText('Synthetic Thesis Section')).toBeTruthy();
    expect(within(toc).getByText('Second Subsection')).toBeTruthy();

    expect(screen.getByText('Synthetic lead paragraph for testing.')).toBeTruthy();
    expect(screen.getByText('Run staged verification before submitting.')).toBeTruthy();
    expect(screen.getByText('Hermetic verification:')).toBeTruthy();
    expect(screen.getByTestId('table-closed-loop-thesis-0')).toBeTruthy();
    expect(screen.getByTestId('diagram-two-repo-gitops')).toBeTruthy();
    expect(screen.getByTestId('checkpoint-closed-loop-thesis')).toBeTruthy();
    expect(screen.getByTestId('handbook-toc-rail')).toBeTruthy();
    expect(screen.getByTestId('code-block-closed-loop-thesis-0')).toBeTruthy();
    expect(screen.getByTestId('code-block-closed-loop-thesis-1').textContent).toContain('bash');
    expect(screen.getByTestId('callout-closed-loop-thesis')).toBeTruthy();
  });

  it('tracks active section in the right-rail TOC via IntersectionObserver and clicks', () => {
    let observerCallback: ((entries: IntersectionObserverEntry[]) => void) | null = null;
    const disconnect = vi.fn();
    const observe = vi.fn();

    class MockIntersectionObserver {
      constructor(cb: (entries: IntersectionObserverEntry[]) => void) {
        observerCallback = cb;
      }
      observe = observe;
      disconnect = disconnect;
      unobserve = vi.fn();
    }

    vi.stubGlobal('IntersectionObserver', MockIntersectionObserver);

    try {
      render(
        <HandbookView
          categoryId="overview"
          pageId="closed-loop-thesis"
          categories={FIXTURE_CATEGORIES}
        />
      );

      expect(observe).toHaveBeenCalled();
      const rail = screen.getByTestId('handbook-toc-rail');
      const secondLink = within(rail).getByText('Second Subsection');
      expect(secondLink.hasAttribute('data-active')).toBe(false);

      const secondSection = document.getElementById('section-second-subsection')!;
      act(() => {
        observerCallback?.([
          { isIntersecting: false, target: secondSection } as unknown as IntersectionObserverEntry,
        ]);
      });
      expect(secondLink.hasAttribute('data-active')).toBe(false);

      act(() => {
        observerCallback?.([
          { isIntersecting: true, target: secondSection } as unknown as IntersectionObserverEntry,
        ]);
      });

      expect(secondLink.getAttribute('data-active')).toBe('true');
      expect(secondLink.getAttribute('aria-current')).toBe('location');

      const firstLink = within(rail).getByText('Synthetic Thesis Section');
      fireEvent.click(firstLink);
      expect(firstLink.getAttribute('data-active')).toBe('true');
      expect(secondLink.hasAttribute('data-active')).toBe(false);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('places warning and important callouts before steps/bullets/code and keeps tip/note after code', () => {
    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const importantSection = screen.getByTestId('section-closed-loop-thesis');
    const importantCallout = screen.getByTestId('callout-closed-loop-thesis');
    const importantSteps = within(importantSection).getByTestId('steps-closed-loop-thesis');
    const importantBullets = within(importantSection).getByTestId('bullets-closed-loop-thesis');
    const importantCode = screen.getByTestId('code-block-closed-loop-thesis-0');

    expect(
      importantCallout.compareDocumentPosition(importantSteps) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
    expect(
      importantSteps.compareDocumentPosition(importantBullets) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
    expect(
      importantBullets.compareDocumentPosition(importantCode) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();

    const warningSection = screen.getByTestId('section-second-subsection');
    const warningCallout = screen.getByTestId('callout-second-subsection');
    const warningSteps = within(warningSection).getByTestId('steps-second-subsection');
    expect(
      warningCallout.compareDocumentPosition(warningSteps) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();

    cleanup();

    render(
      <HandbookView
        categoryId="getting-started"
        pageId="secrets-and-auth"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const tipCode = screen.getByTestId('code-block-secrets-and-auth-0');
    const tipCallout = screen.getByTestId('callout-secrets-and-auth');
    expect(
      tipCode.compareDocumentPosition(tipCallout) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
  });

  it('renders related pages with optional relation badge', () => {
    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const relatedNav = screen.getByTestId('handbook-related');
    const withBadge = within(relatedNav).getByTestId(
      'related-link-getting-started-secrets-and-auth'
    );
    expect(withBadge.getAttribute('href')).toBe('#/docs/getting-started/secrets-and-auth');
    expect(withBadge.textContent).toContain('Infisical Machine Identity');
    expect(withBadge.querySelector('[data-tone="neutral"]')?.textContent).toBe('how-to');

    const withoutBadge = within(relatedNav).getByTestId(
      'related-link-overview-closed-loop-thesis'
    );
    expect(withoutBadge.querySelector('[data-tone="neutral"]')).toBeNull();
  });

  it('handles code copying successfully and restores state after timeout', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText,
      },
    });

    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const copyBtn = screen.getByTestId('copy-btn-closed-loop-thesis-0');
    expect(copyBtn.textContent).toContain('Copy Code');
    expect(copyBtn.getAttribute('aria-label')).toBe(
      'Copy code for Hermetic staged verification workflow'
    );

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(writeText).toHaveBeenCalledWith(
      expect.stringContaining('./scripts/verify.sh --staged')
    );
    expect(copyBtn.textContent).toContain('Copied to Clipboard!');
    expect(copyBtn.getAttribute('data-copied')).toBe('true');

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(copyBtn.textContent).toContain('Copied to Clipboard!');

    await act(async () => {
      fireEvent.click(copyBtn);
    });
    expect(copyBtn.textContent).toContain('Copied to Clipboard!');

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(copyBtn.textContent).toContain('Copied to Clipboard!');
    expect(copyBtn.getAttribute('data-copied')).toBe('true');

    act(() => {
      vi.advanceTimersByTime(1100);
    });

    expect(copyBtn.textContent).toContain('Copy Code');
    expect(copyBtn.getAttribute('data-copied')).toBeNull();
  });

  it('handles clipboard failure gracefully', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('Clipboard permission denied'));
    Object.assign(navigator, {
      clipboard: {
        writeText,
      },
    });

    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const copyBtn = screen.getByTestId('copy-btn-closed-loop-thesis-0');

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(copyBtn.textContent).toContain('Copy failed, select manually');
    expect(copyBtn.getAttribute('data-failed')).toBe('true');

    act(() => {
      vi.advanceTimersByTime(2600);
    });

    expect(copyBtn.textContent).toContain('Copy Code');
    expect(copyBtn.getAttribute('data-failed')).toBeNull();
  });

  it('handles missing navigator.clipboard gracefully', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
      writable: true,
    });

    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const copyBtn = screen.getByTestId('copy-btn-closed-loop-thesis-0');

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(copyBtn.textContent).toContain('Copy failed, select manually');
    expect(copyBtn.getAttribute('data-failed')).toBe('true');
  });

  it('smooth scrolls on plain left-click in TOC, but preserves default navigation on modified clicks', () => {
    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const toc = screen.getByRole('navigation', { name: 'Section table of contents' });
    const tocLink = within(toc).getByText('Synthetic Thesis Section');

    const targetSection = document.getElementById('section-closed-loop-thesis');
    expect(targetSection).toBeTruthy();
    const scrollSpy = vi.fn();
    if (targetSection) {
      targetSection.scrollIntoView = scrollSpy;
    }

    const plainClick = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    tocLink.dispatchEvent(plainClick);
    expect(plainClick.defaultPrevented).toBe(true);
    expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth' });

    scrollSpy.mockClear();
    const metaClick = new MouseEvent('click', {
      bubbles: true,
      cancelable: true,
      button: 0,
      metaKey: true,
    });
    tocLink.dispatchEvent(metaClick);
    expect(metaClick.defaultPrevented).toBe(false);
    expect(scrollSpy).not.toHaveBeenCalled();

    const ctrlClick = new MouseEvent('click', {
      bubbles: true,
      cancelable: true,
      button: 0,
      ctrlKey: true,
    });
    tocLink.dispatchEvent(ctrlClick);
    expect(ctrlClick.defaultPrevented).toBe(false);
    expect(scrollSpy).not.toHaveBeenCalled();

    const middleClick = new MouseEvent('click', {
      bubbles: true,
      cancelable: true,
      button: 1,
    });
    tocLink.dispatchEvent(middleClick);
    expect(middleClick.defaultPrevented).toBe(false);
    expect(scrollSpy).not.toHaveBeenCalled();

    const getByIdSpy = vi.spyOn(document, 'getElementById').mockReturnValueOnce(null);
    const missingTargetClick = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    tocLink.dispatchEvent(missingTargetClick);
    expect(missingTargetClick.defaultPrevented).toBe(true);
    getByIdSpy.mockRestore();
  });

  it('builds accessible copy button labels for single and multiple captionless snippets', () => {
    const categories: readonly HandbookCategory[] = [
      {
        id: 'snippets',
        number: 1,
        title: 'Snippets',
        summary: 'Snippet labels.',
        pages: [
          {
            id: 'copy-labels',
            title: 'Copy Labels',
            summary: 'Check aria-label formatting.',
            sections: [
              {
                id: 'single-snippet',
                title: 'Single Snippet',
                paragraphs: [],
                codeSnippets: [{ code: 'echo one' }],
              },
              {
                id: 'multi-snippet',
                title: 'Multi Snippet',
                paragraphs: [],
                codeSnippets: [
                  { code: 'echo first' },
                  { code: 'echo second' },
                ],
              },
            ],
          },
        ],
      },
    ];

    render(
      <HandbookView
        categoryId="snippets"
        pageId="copy-labels"
        categories={categories}
      />
    );

    expect(screen.getByTestId('copy-btn-single-snippet-0').getAttribute('aria-label')).toBe(
      'Copy code for Single Snippet'
    );
    expect(screen.getByTestId('copy-btn-multi-snippet-0').getAttribute('aria-label')).toBe(
      'Copy code for Multi Snippet (1 of 2)'
    );
    expect(screen.getByTestId('copy-btn-multi-snippet-1').getAttribute('aria-label')).toBe(
      'Copy code for Multi Snippet (2 of 2)'
    );
  });

  it('skips observing missing section elements when IntersectionObserver is present', () => {
    const observe = vi.fn();
    const disconnect = vi.fn();
    const originalIO = globalThis.IntersectionObserver;
    class MockIntersectionObserver {
      observe = observe;
      disconnect = disconnect;
      unobserve = vi.fn();
      takeRecords = vi.fn(() => []);
    }
    globalThis.IntersectionObserver = MockIntersectionObserver as unknown as typeof IntersectionObserver;
    const getByIdSpy = vi.spyOn(document, 'getElementById').mockReturnValue(null);

    try {
      const { unmount } = render(
        <HandbookView
          categoryId="getting-started"
          pageId="closed-loop-thesis"
        />
      );
      expect(observe).not.toHaveBeenCalled();
      unmount();
      expect(disconnect).toHaveBeenCalledTimes(1);
    } finally {
      getByIdSpy.mockRestore();
      globalThis.IntersectionObserver = originalIO;
    }
  });
});

describe('handbook content integrity', () => {
  it('has unique category and page IDs', () => {
    const categoryIds = HANDBOOK_CATEGORIES.map((category) => category.id);
    expect(new Set(categoryIds).size).toBe(categoryIds.length);

    const pageIds = HANDBOOK_CATEGORIES.flatMap((category) => category.pages).map(
      (page) => page.id
    );
    expect(new Set(pageIds).size).toBe(pageIds.length);
  });

  it('has unique section IDs and no duplicate relatedPages links per page', () => {
    const allSectionIds: string[] = [];
    for (const category of HANDBOOK_CATEGORIES) {
      for (const page of category.pages) {
        const pageSectionIds = page.sections.map((sec) => sec.id);
        expect(pageSectionIds).not.toContain(page.id);
        allSectionIds.push(...pageSectionIds);

        const relatedKeys = (page.relatedPages ?? []).map(
          (link) => `${link.categoryId}/${link.pageId}`
        );
        expect(new Set(relatedKeys).size).toBe(relatedKeys.length);
      }
    }
    expect(new Set(allSectionIds).size).toBe(allSectionIds.length);
  });

  it('resolves every relatedPages link to an existing category and page ID', () => {
    const validPages = new Set(
      HANDBOOK_CATEGORIES.flatMap((category) =>
        category.pages.map((page) => `${category.id}/${page.id}`)
      )
    );

    for (const category of HANDBOOK_CATEGORIES) {
      for (const page of category.pages) {
        for (const link of page.relatedPages ?? []) {
          expect(validPages.has(`${link.categoryId}/${link.pageId}`)).toBe(true);
        }
      }
    }
  });
});
