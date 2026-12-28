import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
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

    // Re-opening resets query and captures active element cleanly
    rerender(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);
    expect(document.activeElement).toBe(screen.getByTestId('handbook-search-palette-input'));

    rerender(<HandbookSearchModal isOpen={false} onClose={onClose} searchIndex={MOCK_INDEX} />);
    expect(document.activeElement).toBe(trigger);

    trigger.remove();
  });

  it('handles opening cleanly when document.activeElement is null', () => {
    const activeDesc = Object.getOwnPropertyDescriptor(Document.prototype, 'activeElement');
    Object.defineProperty(document, 'activeElement', { configurable: true, get: () => null });
    try {
      const { rerender } = render(
        <HandbookSearchModal isOpen={true} onClose={vi.fn()} searchIndex={MOCK_INDEX} />,
      );
      expect(screen.getByRole('dialog', { name: 'Search docs' })).toBeTruthy();
      rerender(<HandbookSearchModal isOpen={false} onClose={vi.fn()} searchIndex={MOCK_INDEX} />);
      expect(screen.queryByRole('dialog', { name: 'Search docs' })).toBeNull();
    } finally {
      if (activeDesc) {
        Object.defineProperty(document, 'activeElement', activeDesc);
      } else {
        delete (document as { activeElement?: unknown }).activeElement;
      }
    }
  });

  it('closes on backdrop click, close button click, and Escape', () => {
    const onClose = vi.fn();
    render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

    fireEvent.click(screen.getByTestId('handbook-search-dialog'));
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('handbook-search-backdrop'));
    expect(onClose).toHaveBeenCalledTimes(1);

    const closeBtn = screen.getByTestId('handbook-search-close');
    fireEvent.click(closeBtn);
    expect(onClose).toHaveBeenCalledTimes(2);

    const input = screen.getByTestId('handbook-search-palette-input');
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it('shows initial state, empty state, and highlighted results with polite live status and combobox semantics', () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />,
    );

    expect(screen.getByTestId('handbook-search-initial')).toBeTruthy();
    const status = screen.getByTestId('handbook-search-status');
    expect(status.getAttribute('aria-live')).toBe('polite');

    const input = screen.getByRole('combobox', { name: 'Search docs query' }) as HTMLInputElement;
    expect(input.getAttribute('data-testid')).toBe('handbook-search-palette-input');

    fireEvent.change(input, { target: { value: 'nonexistentxyz' } });
    expect(screen.getByTestId('handbook-search-empty')).toBeTruthy();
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
    const results = screen.getByRole('listbox', { name: 'Docs search results' });
    expect(results.querySelectorAll('mark').length).toBeGreaterThan(0);
    // Ensure zero interactive anchors are nested inside role="option"
    expect(results.querySelectorAll('[role="option"] a').length).toBe(0);

    fireEvent.change(input, { target: { value: 'Verify k3s Health' } });
    expect(status.textContent).toBe('1 result for "Verify k3s Health"');
  });

  it('supports keyboard wraparound, hover sync, Enter selection, and click navigation', async () => {
    const scrollSpy = vi.fn();
    const originalScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element, ...args: unknown[]) {
      scrollSpy(this, ...args);
    };

    try {
      const onClose = vi.fn();
      render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

      const input = screen.getByRole('combobox', { name: 'Search docs query' });
      fireEvent.change(input, { target: { value: 'k3s' } });

      const item0 = screen.getByTestId('handbook-search-item-0');
      const item1 = screen.getByTestId('handbook-search-item-1');

      // ArrowDown -> highlights item 0, then item 1
      fireEvent.keyDown(input, { key: 'ArrowDown' });
      await waitFor(() => expect(item0.hasAttribute('data-highlighted')).toBe(true));
      expect(input.getAttribute('aria-activedescendant')).toBe(item0.id);

      fireEvent.keyDown(input, { key: 'ArrowDown' });
      await waitFor(() => expect(item1.hasAttribute('data-highlighted')).toBe(true));
      expect(input.getAttribute('aria-activedescendant')).toBe(item1.id);

      // ArrowDown wraps -> item 0
      fireEvent.keyDown(input, { key: 'ArrowDown' });
      await waitFor(() => expect(item0.hasAttribute('data-highlighted')).toBe(true));

      // ArrowUp wraps -> item 1
      fireEvent.keyDown(input, { key: 'ArrowUp' });
      await waitFor(() => expect(item1.hasAttribute('data-highlighted')).toBe(true));

      // Pointer hover syncs back to item 0
      fireEvent.mouseMove(item0);
      await waitFor(() => expect(item0.hasAttribute('data-highlighted')).toBe(true));

      // Enter on close button does NOT navigate
      const closeBtn = screen.getByTestId('handbook-search-close');
      fireEvent.keyDown(closeBtn, { key: 'Enter' });
      expect(window.location.hash).toBe('');

      // Enter in input navigates to active hit and closes
      fireEvent.keyDown(input, { key: 'Enter' });
      expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-install-k3s');
      expect(onClose).toHaveBeenCalledTimes(1);

      // Clicking a result option also navigates and closes
      fireEvent.click(item1);
      expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-verify-k3s');
      expect(onClose).toHaveBeenCalledTimes(2);

      // Clicking the same result again when hash already matches scrolls directly to the section
      const sectionEl = document.createElement('section');
      sectionEl.id = 'section-verify-k3s';
      document.body.appendChild(sectionEl);
      scrollSpy.mockClear();
      fireEvent.click(item1);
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
