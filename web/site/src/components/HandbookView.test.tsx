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
            bullets: ['Hermetic verification bullet item'],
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
    expect(bySummary).toHaveLength(1);
    expect(bySummary[0]!.id).toBe('getting-started');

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

    const byBullet = filterCategories(FIXTURE_CATEGORIES, 'Hermetic verification bullet');
    expect(byBullet).toHaveLength(1);
    expect(byBullet[0]!.id).toBe('overview');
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
    expect(screen.getByTestId('handbook-category-badge').textContent).toBe('1. GETTING STARTED');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Architecture & Closed-Loop Thesis'
    );

    const sidebar = screen.getByTestId('handbook-nav-list');
    expect(sidebar.querySelectorAll('.handbook-category-group')).toHaveLength(6);
    expect(sidebar.querySelectorAll('.handbook-nav-link')).toHaveLength(29);

    expect(screen.queryByTestId('prev-page-btn')).toBeNull();
    const nextBtn = screen.getByTestId('next-page-btn');
    expect(nextBtn.getAttribute('href')).toBe('#/docs/getting-started/cluster-bootstrap');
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
    expect(nextBtn.getAttribute('href')).toBe('#/docs/using-and-customizing/multi-engine-cli');
  });

  it('clears active search and displays routed page when categoryId or pageId changes', () => {
    const { rerender } = render(
      <HandbookView categoryId="getting-started" pageId="closed-loop-thesis" />
    );

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'Vikunja' } });

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Shared Task Graph & DAG Queue'
    );

    rerender(<HandbookView categoryId="getting-started" pageId="first-hour" />);

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('First-Hour Walkthrough');
    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
  });

  it('clears active search when a pagination link is clicked', () => {
    render(<HandbookView categoryId="architecture" pageId="gateway-routing" />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'Vikunja' } });

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Shared Task Graph & DAG Queue'
    );

    const prevBtn = screen.getByTestId('prev-page-btn');
    fireEvent.click(prevBtn);

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Gateway Routing & Service Discovery'
    );
    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
  });

  it('filters categories and pages via instant client-side search', () => {
    render(<HandbookView categories={FIXTURE_CATEGORIES} />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'CoreDNS' } });

    expect(screen.getByTestId('search-results-count').textContent).toContain('1 page matches');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Infisical Machine Identity');

    fireEvent.change(searchInput, { target: { value: 'summary' } });
    expect(screen.getByTestId('search-results-count').textContent).toContain('pages match');

    const clearBtn = screen.getByTestId('handbook-clear-search-btn');
    fireEvent.click(clearBtn);

    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Fixture Thesis Page');
  });

  it('shows empty search state when query matches zero topics', () => {
    render(<HandbookView />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'nonexistent-topic-query-123' } });

    expect(screen.getByTestId('empty-search-state')).toBeTruthy();
    expect(screen.getByTestId('empty-search-state').textContent).toContain(
      'No topics match "nonexistent-topic-query-123".'
    );
    expect(screen.queryByTestId('handbook-nav-list')).toBeNull();
  });

  it('renders rich section elements and TOC with custom categories', () => {
    render(
      <HandbookView
        categoryId="overview"
        pageId="closed-loop-thesis"
        categories={FIXTURE_CATEGORIES}
      />
    );

    const toc = screen.getByRole('navigation', { name: 'Section table of contents' });
    expect(within(toc).getByText('Synthetic Thesis Section')).toBeTruthy();
    expect(within(toc).getByText('Second Subsection')).toBeTruthy();

    expect(screen.getByText('Synthetic lead paragraph for testing.')).toBeTruthy();
    expect(screen.getByText('Hermetic verification bullet item')).toBeTruthy();
    expect(screen.getByTestId('code-block-closed-loop-thesis-0')).toBeTruthy();
    expect(screen.getByTestId('code-block-closed-loop-thesis-1').textContent).toContain('bash');
    expect(screen.getByTestId('callout-closed-loop-thesis')).toBeTruthy();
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

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(writeText).toHaveBeenCalledWith(
      expect.stringContaining('./scripts/verify.sh --staged')
    );
    expect(copyBtn.textContent).toContain('Copied to Clipboard!');
    expect(copyBtn.classList.contains('copied')).toBe(true);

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
    expect(copyBtn.classList.contains('copied')).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1100);
    });

    expect(copyBtn.textContent).toContain('Copy Code');
    expect(copyBtn.classList.contains('copied')).toBe(false);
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
    expect(copyBtn.classList.contains('failed')).toBe(true);

    act(() => {
      vi.advanceTimersByTime(2600);
    });

    expect(copyBtn.textContent).toContain('Copy Code');
    expect(copyBtn.classList.contains('failed')).toBe(false);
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
    expect(copyBtn.classList.contains('failed')).toBe(true);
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
});

describe('handbook content integrity', () => {
  const INTERNAL_CODENAME_RE = /\b(eri|coven|haro|vanadis|synapse|pjev|senses|prospera)\b/i;

  function collectHandbookStrings(categories: readonly HandbookCategory[]): string[] {
    const texts: string[] = [];
    for (const category of categories) {
      texts.push(category.title, category.summary);
      for (const page of category.pages) {
        texts.push(page.title, page.summary);
        for (const section of page.sections) {
          texts.push(section.title);
          if (section.lead !== undefined) {
            texts.push(section.lead);
          }
          texts.push(...section.paragraphs);
          if (section.bullets) {
            texts.push(...section.bullets);
          }
          if (section.callout) {
            texts.push(section.callout.title, section.callout.text);
          }
          if (section.codeSnippets) {
            for (const snippet of section.codeSnippets) {
              texts.push(snippet.code);
              if (snippet.caption !== undefined) {
                texts.push(snippet.caption);
              }
            }
          }
        }
      }
    }
    return texts;
  }

  it('contains 6 categories and 29 pages with unique IDs', () => {
    expect(HANDBOOK_CATEGORIES).toHaveLength(6);

    const categoryIds = HANDBOOK_CATEGORIES.map((category) => category.id);
    expect(new Set(categoryIds).size).toBe(6);

    const pages = HANDBOOK_CATEGORIES.flatMap((category) => category.pages);
    expect(pages).toHaveLength(29);

    const pageIds = pages.map((page) => page.id);
    expect(new Set(pageIds).size).toBe(29);
  });

  it('has at least 2 subsections per page and at least 1 non-empty paragraph per subsection', () => {
    for (const category of HANDBOOK_CATEGORIES) {
      for (const page of category.pages) {
        expect(page.sections.length, `${category.id}/${page.id} sections`).toBeGreaterThanOrEqual(2);
        for (const section of page.sections) {
          expect(
            section.paragraphs.length,
            `${category.id}/${page.id}#${section.id} paragraphs`
          ).toBeGreaterThanOrEqual(1);
          for (const paragraph of section.paragraphs) {
            expect(
              paragraph.trim().length,
              `${category.id}/${page.id}#${section.id} non-empty paragraph`
            ).toBeGreaterThan(0);
          }
        }
      }
    }
  });

  it('contains zero placeholder "Coming soon." strings or internal service codenames', () => {
    const texts = collectHandbookStrings(HANDBOOK_CATEGORIES);
    for (const text of texts) {
      expect(text).not.toContain('Coming soon.');
      expect(text).not.toMatch(INTERNAL_CODENAME_RE);
    }
  });
});
