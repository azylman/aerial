import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HandbookSearchModal } from './HandbookSearchModal';
import { buildHandbookSearchIndex } from '../data/handbookSearch';
import type { HandbookCategory } from '../data/chapters';

const MOCK_CATEGORIES: readonly HandbookCategory[] = [
  {
    id: 'getting-started',
    number: 1,
    title: 'Getting Started',
    summary: 'Quickstart guide.',
    pages: [
      {
        id: 'bootstrap',
        title: 'Cluster Bootstrap',
        summary: 'Initialize the cluster.',
        sections: [
          {
            id: 'install-k3s',
            title: 'Install k3s',
            lead: 'Run the bootstrap command to initialize k3s.',
            paragraphs: ['Verify nodes join the cluster cleanly.'],
          },
          {
            id: 'verify-k3s',
            title: 'Verify k3s Health',
            lead: 'Confirm k3s pods are ready.',
            paragraphs: ['Check node status after bootstrap.'],
          },
        ],
      },
    ],
  },
];

const MOCK_INDEX = buildHandbookSearchIndex(MOCK_CATEGORIES);

describe('HandbookSearchModal', () => {
  beforeEach(() => {
    window.location.hash = '';
  });

  afterEach(() => {
    cleanup();
    window.location.hash = '';
  });

  it('renders nothing when closed', () => {
    const { container } = render(
      <HandbookSearchModal isOpen={false} onClose={vi.fn()} searchIndex={MOCK_INDEX} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('auto-focuses input when opened and restores focus to previous element on close', () => {
    const trigger = document.createElement('button');
    trigger.textContent = 'Trigger';
    document.body.appendChild(trigger);
    trigger.focus();
    expect(document.activeElement).toBe(trigger);

    const onClose = vi.fn();
    const { rerender } = render(
      <HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />,
    );

    const input = screen.getByTestId('handbook-search-palette-input');
    expect(document.activeElement).toBe(input);

    rerender(<HandbookSearchModal isOpen={false} onClose={onClose} searchIndex={MOCK_INDEX} />);
    expect(document.activeElement).toBe(trigger);

    trigger.remove();
  });

  it('closes on backdrop click, close button click, and window Escape, and traps Tab focus', () => {
    const onClose = vi.fn();
    render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

    fireEvent.click(screen.getByTestId('handbook-search-dialog'));
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('handbook-search-backdrop'));
    expect(onClose).toHaveBeenCalledTimes(1);

    const closeBtn = screen.getByTestId('handbook-search-close');
    fireEvent.click(closeBtn);
    expect(onClose).toHaveBeenCalledTimes(2);

    // Escape closes via window listener even when focus is on body
    document.body.focus();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(3);

    // Tab wraps from last focusable to first and Shift+Tab wraps from first to last
    const input = screen.getByTestId('handbook-search-palette-input');
    closeBtn.focus();
    fireEvent.keyDown(window, { key: 'Tab' });
    expect(document.activeElement).toBe(input);

    fireEvent.keyDown(window, { key: 'Tab', shiftKey: true });
    expect(document.activeElement).toBe(closeBtn);
  });

  it('shows initial state, empty state, and highlighted results with polite live status', () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />,
    );

    expect(screen.getByRole('dialog', { name: 'Search docs' })).toBeTruthy();
    const initial = screen.getByTestId('handbook-search-initial');
    expect(initial.textContent).toContain('30 Docs pages');
    const status = screen.getByTestId('handbook-search-status');
    expect(status.getAttribute('aria-live')).toBe('polite');
    expect(status.textContent).toBe('Type to search across all Docs pages.');

    const input = screen.getByTestId('handbook-search-palette-input') as HTMLInputElement;
    expect(input.getAttribute('placeholder')).toBe('Search Docs pages, commands, or concepts...');
    expect(input.getAttribute('aria-label')).toBe('Search docs query');
    fireEvent.change(input, { target: { value: 'nonexistentxyz' } });
    const empty = screen.getByTestId('handbook-search-empty');
    expect(empty.textContent).toContain('No matching Docs sections found.');
    expect(status.textContent).toContain('No results for "nonexistentxyz"');

    // Pressing Enter with zero results must not close or change hash
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onClose).not.toHaveBeenCalled();
    expect(window.location.hash).toBe('');

    // Re-rendering with a new onClose callback preserves query while open
    const nextOnClose = vi.fn();
    rerender(<HandbookSearchModal isOpen={true} onClose={nextOnClose} searchIndex={MOCK_INDEX} />);
    expect(input.value).toBe('nonexistentxyz');

    fireEvent.change(input, { target: { value: 'k3s' } });
    expect(status.textContent).toBe('2 results for "k3s"');
    const results = screen.getByTestId('handbook-search-results');
    expect(results.getAttribute('aria-label')).toBe('Docs search results');
    expect(results.querySelectorAll('mark').length).toBeGreaterThan(0);

    fireEvent.change(input, { target: { value: 'Verify k3s Health' } });
    expect(status.textContent).toBe('1 result for "Verify k3s Health"');
  });

  it('supports keyboard wraparound with scrollIntoView, hover/focus sync, and Enter only from input', () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      const onClose = vi.fn();
      render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

      const input = screen.getByTestId('handbook-search-palette-input');
      fireEvent.change(input, { target: { value: 'k3s' } });

      const item0 = screen.getByTestId('handbook-search-item-0');
      const item1 = screen.getByTestId('handbook-search-item-1');
      expect(item0.classList.contains('active')).toBe(true);
      expect(item1.classList.contains('active')).toBe(false);

      // ArrowDown -> item 1 and scrolls into view
      fireEvent.keyDown(input, { key: 'ArrowDown' });
      expect(item1.classList.contains('active')).toBe(true);
      expect(scrollSpy).toHaveBeenCalledWith(item1, { block: 'nearest' });

      // ArrowDown wraps -> item 0
      fireEvent.keyDown(input, { key: 'ArrowDown' });
      expect(item0.classList.contains('active')).toBe(true);

      // ArrowUp wraps -> item 1
      fireEvent.keyDown(input, { key: 'ArrowUp' });
      expect(item1.classList.contains('active')).toBe(true);

      // Pointer hover syncs back to item 0 without scrolling
      scrollSpy.mockClear();
      fireEvent.mouseEnter(item0);
      expect(item0.classList.contains('active')).toBe(true);
      expect(scrollSpy).not.toHaveBeenCalled();

      // Focusing a result link syncs activeIndex without scrolling
      const link1 = item1.querySelector('a')!;
      fireEvent.focus(link1);
      expect(item1.classList.contains('active')).toBe(true);
      expect(scrollSpy).not.toHaveBeenCalled();

      // Enter on close button does NOT navigate
      const closeBtn = screen.getByTestId('handbook-search-close');
      fireEvent.keyDown(closeBtn, { key: 'Enter' });
      expect(window.location.hash).toBe('');

      // Unrelated key in input is a safe no-op
      fireEvent.mouseEnter(item0);
      fireEvent.keyDown(input, { key: 'Tab' });
      expect(item0.classList.contains('active')).toBe(true);

      // Enter in input navigates to active hit and closes
      fireEvent.keyDown(input, { key: 'Enter' });
      expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-install-k3s');
      expect(onClose).toHaveBeenCalledTimes(1);

      // Clicking a result link also navigates and closes
      fireEvent.click(link1);
      expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-verify-k3s');
      expect(onClose).toHaveBeenCalledTimes(2);

      // Clicking the same result again when hash already matches scrolls directly to the section
      const sectionEl = document.createElement('section');
      sectionEl.id = 'section-verify-k3s';
      document.body.appendChild(sectionEl);
      scrollSpy.mockClear();
      fireEvent.click(link1);
      expect(scrollSpy).toHaveBeenCalledWith(sectionEl, { behavior: 'smooth' });
      sectionEl.remove();
    } finally {
      if (originalScrollIntoView) {
        Element.prototype.scrollIntoView = originalScrollIntoView;
      } else {
        delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
      }
    }
  });
});
