import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { filterChapters, HANDBOOK_CHAPTERS, type HandbookChapter } from '../data/chapters';
import { HandbookView } from './HandbookView';

const FIXTURE_CHAPTERS: readonly HandbookChapter[] = [
  {
    id: 'overview',
    number: 1,
    title: 'Fixture Overview',
    summary: 'Synthetic overview summary for rich rendering and filter coverage.',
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
    ],
  },
  {
    id: 'getting-started',
    number: 2,
    title: 'Fixture Getting Started',
    summary: 'Second synthetic chapter for pagination and search fallback.',
    sections: [
      {
        id: 'infisical-secrets',
        title: 'Infisical Machine Identity',
        paragraphs: ['Second chapter body text.'],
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
];

describe('filterChapters helper', () => {
  it('returns all chapters when query is empty or whitespace', () => {
    expect(filterChapters(HANDBOOK_CHAPTERS, '')).toHaveLength(HANDBOOK_CHAPTERS.length);
    expect(filterChapters(HANDBOOK_CHAPTERS, '   ')).toHaveLength(HANDBOOK_CHAPTERS.length);
  });

  it('matches chapter by title and summary', () => {
    const byTitle = filterChapters(HANDBOOK_CHAPTERS, 'Autonomous Software Factory');
    expect(byTitle).toHaveLength(1);
    expect(byTitle[0]!.id).toBe('software-factory');

    const bySummary = filterChapters(HANDBOOK_CHAPTERS, 'and architecture philosophy');
    expect(bySummary).toHaveLength(1);
    expect(bySummary[0]!.id).toBe('overview');
    expect(bySummary[0]!.sections).toHaveLength(HANDBOOK_CHAPTERS[0]!.sections.length);
  });

  it('matches chapter by chapter number formatting', () => {
    const ch1 = filterChapters(HANDBOOK_CHAPTERS, 'chapter 1');
    expect(ch1).toHaveLength(1);
    expect(ch1[0]!.number).toBe(1);

    const ch2 = filterChapters(HANDBOOK_CHAPTERS, 'ch. 2');
    expect(ch2).toHaveLength(1);
    expect(ch2[0]!.number).toBe(2);

    const ch3 = filterChapters(HANDBOOK_CHAPTERS, 'ch 3');
    expect(ch3).toHaveLength(1);
    expect(ch3[0]!.number).toBe(3);

    // Fragments like 'apt' should not trigger numberMatch across all chapters
    const aptMatches = filterChapters(HANDBOOK_CHAPTERS, 'apt');
    expect(aptMatches.length).toBeLessThan(HANDBOOK_CHAPTERS.length);
  });

  it('matches section by title, lead, paragraphs, and bullets', () => {
    const bySectionTitle = filterChapters(FIXTURE_CHAPTERS, 'Infisical Machine Identity');
    expect(bySectionTitle).toHaveLength(1);
    expect(bySectionTitle[0]!.id).toBe('getting-started');

    const bySectionLead = filterChapters(FIXTURE_CHAPTERS, 'Synthetic lead paragraph');
    expect(bySectionLead).toHaveLength(1);
    expect(bySectionLead[0]!.id).toBe('overview');

    const byParagraph = filterChapters(FIXTURE_CHAPTERS, 'single-service ownership');
    expect(byParagraph).toHaveLength(1);
    expect(byParagraph[0]!.id).toBe('overview');

    const byBullet = filterChapters(FIXTURE_CHAPTERS, 'Hermetic verification bullet');
    expect(byBullet).toHaveLength(1);
    expect(byBullet[0]!.id).toBe('overview');
  });

  it('matches section by code snippet code and caption', () => {
    const byCode = filterChapters(FIXTURE_CHAPTERS, 'verify.sh --staged');
    expect(byCode).toHaveLength(1);
    expect(byCode[0]!.id).toBe('overview');

    const byCaption = filterChapters(FIXTURE_CHAPTERS, 'CoreDNS rewrite configuration');
    expect(byCaption).toHaveLength(1);
    expect(byCaption[0]!.id).toBe('getting-started');
  });

  it('matches section by callout title and text', () => {
    const byCalloutTitle = filterChapters(FIXTURE_CHAPTERS, 'Synthetic Callout Title');
    expect(byCalloutTitle).toHaveLength(1);
    expect(byCalloutTitle[0]!.id).toBe('overview');

    const byCalloutText = filterChapters(FIXTURE_CHAPTERS, 'prevent Flux kustomize-controller');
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

  it('preserves all 7 chapters and renders Coming soon placeholders for every section', () => {
    expect(HANDBOOK_CHAPTERS).toHaveLength(7);
    for (const ch of HANDBOOK_CHAPTERS) {
      expect(ch.sections.length).toBeGreaterThan(0);
      for (const sec of ch.sections) {
        expect(sec.paragraphs).toEqual(['Coming soon.']);
        expect(sec.lead).toBeUndefined();
        expect(sec.bullets).toBeUndefined();
        expect(sec.codeSnippets).toBeUndefined();
        expect(sec.callout).toBeUndefined();
      }
    }

    render(<HandbookView />);

    expect(screen.getByTestId('handbook-view')).toBeTruthy();
    expect(screen.getByText('CHAPTER 1')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview & Why Aerial');

    const toc = screen.getByRole('navigation', { name: 'Section table of contents' });
    expect(within(toc).getByText('The Closed-Loop Thesis')).toBeTruthy();

    const firstSection = screen.getByTestId('section-closed-loop-thesis');
    expect(firstSection.textContent).toContain('Coming soon.');

    expect(screen.queryByTestId('prev-chapter-btn')).toBeNull();
    const nextBtn = screen.getByTestId('next-chapter-btn');
    expect(nextBtn.getAttribute('href')).toBe('#/docs/getting-started');
  });

  it('renders specific requested chapter and pagination buttons', () => {
    render(<HandbookView chapterId="application-platform" />);

    expect(screen.getByText('CHAPTER 3')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'The Self-Hosted Application Platform'
    );

    const prevBtn = screen.getByTestId('prev-chapter-btn');
    const nextBtn = screen.getByTestId('next-chapter-btn');
    expect(prevBtn.getAttribute('href')).toBe('#/docs/getting-started');
    expect(nextBtn.getAttribute('href')).toBe('#/docs/software-factory');
  });

  it('clears active search and displays routed chapter when chapterId changes', () => {
    const { rerender } = render(<HandbookView chapterId="overview" />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'Ariga Atlas' } });

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'The Autonomous Software Factory'
    );

    rerender(<HandbookView chapterId="getting-started" />);

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'Getting Started & Two-Repo GitOps'
    );
    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
  });

  it('clears active search when a pagination link is clicked so linked chapter appears', () => {
    render(<HandbookView chapterId="application-platform" />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'Ariga Atlas' } });

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'The Autonomous Software Factory'
    );

    const prevBtn = screen.getByTestId('prev-chapter-btn');
    fireEvent.click(prevBtn);

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'The Self-Hosted Application Platform'
    );
    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
  });

  it('filters chapters and sections via instant client-side search', () => {
    render(<HandbookView />);

    const searchInput = screen.getByTestId('handbook-search-input');
    fireEvent.change(searchInput, { target: { value: 'Ariga Atlas' } });

    expect(screen.getByTestId('search-results-count').textContent).toContain('1 chapter matches');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'The Autonomous Software Factory'
    );

    fireEvent.change(searchInput, { target: { value: 'GitOps' } });
    expect(screen.getByTestId('search-results-count').textContent).toContain('chapters match');

    const clearBtn = screen.getByTestId('handbook-clear-search-btn');
    fireEvent.click(clearBtn);

    expect(screen.queryByTestId('handbook-clear-search-btn')).toBeNull();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview & Why Aerial');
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

  it('renders rich section elements (lead, bullets, code snippets, callout) with custom chapters', () => {
    render(<HandbookView chapterId="overview" chapters={FIXTURE_CHAPTERS} />);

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

    render(<HandbookView chapterId="overview" chapters={FIXTURE_CHAPTERS} />);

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

    render(<HandbookView chapterId="overview" chapters={FIXTURE_CHAPTERS} />);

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

    render(<HandbookView chapterId="overview" chapters={FIXTURE_CHAPTERS} />);

    const copyBtn = screen.getByTestId('copy-btn-closed-loop-thesis-0');

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(copyBtn.textContent).toContain('Copy failed, select manually');
    expect(copyBtn.classList.contains('failed')).toBe(true);
  });

  it('smooth scrolls on plain left-click in TOC, but preserves default navigation on modified clicks', () => {
    render(<HandbookView chapterId="overview" />);

    const toc = screen.getByRole('navigation', { name: 'Section table of contents' });
    const tocLink = within(toc).getByText('The Closed-Loop Thesis');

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
