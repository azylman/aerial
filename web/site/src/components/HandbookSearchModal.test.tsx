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

    const input = screen.getByTestId('handbook-search-input');
    expect(document.activeElement).toBe(input);

    rerender(<HandbookSearchModal isOpen={false} onClose={onClose} searchIndex={MOCK_INDEX} />);
    expect(document.activeElement).toBe(trigger);

    trigger.remove();
  });

  it('closes on backdrop click, close button click, and Escape key, but not on dialog click', () => {
    const onClose = vi.fn();
    render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

    fireEvent.click(screen.getByTestId('handbook-search-dialog'));
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('handbook-search-backdrop'));
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('handbook-search-close'));
    expect(onClose).toHaveBeenCalledTimes(2);

    fireEvent.keyDown(screen.getByTestId('handbook-search-dialog'), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it('shows initial state, empty state, and highlighted results with polite live status', () => {
    render(<HandbookSearchModal isOpen={true} onClose={vi.fn()} searchIndex={MOCK_INDEX} />);

    expect(screen.getByTestId('handbook-search-initial')).toBeTruthy();
    const status = screen.getByTestId('handbook-search-status');
    expect(status.getAttribute('aria-live')).toBe('polite');

    const input = screen.getByTestId('handbook-search-input');
    // ArrowDown with no results is a safe no-op
    fireEvent.keyDown(input, { key: 'ArrowDown' });

    fireEvent.change(input, { target: { value: 'nonexistentxyz' } });
    expect(screen.getByTestId('handbook-search-empty')).toBeTruthy();
    expect(status.textContent).toContain('No results for "nonexistentxyz"');

    fireEvent.change(input, { target: { value: 'k3s' } });
    expect(status.textContent).toBe('2 results for "k3s"');
    const results = screen.getByTestId('handbook-search-results');
    expect(results.querySelectorAll('mark').length).toBeGreaterThan(0);

    fireEvent.change(input, { target: { value: 'Verify k3s Health' } });
    expect(status.textContent).toBe('1 result for "Verify k3s Health"');
  });

  it('supports ArrowDown/ArrowUp wraparound, pointer hover sync, Enter navigation, and link click', () => {
    const onClose = vi.fn();
    render(<HandbookSearchModal isOpen={true} onClose={onClose} searchIndex={MOCK_INDEX} />);

    const input = screen.getByTestId('handbook-search-input');
    fireEvent.change(input, { target: { value: 'k3s' } });

    const item0 = screen.getByTestId('handbook-search-item-0');
    const item1 = screen.getByTestId('handbook-search-item-1');
    expect(item0.classList.contains('active')).toBe(true);
    expect(item1.classList.contains('active')).toBe(false);

    // ArrowDown -> item 1
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    expect(item1.classList.contains('active')).toBe(true);

    // ArrowDown wraps -> item 0
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    expect(item0.classList.contains('active')).toBe(true);

    // ArrowUp wraps -> item 1
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    expect(item1.classList.contains('active')).toBe(true);

    // Pointer hover syncs back to item 0
    fireEvent.mouseEnter(item0);
    expect(item0.classList.contains('active')).toBe(true);

    // Unrelated key with results is a safe no-op
    fireEvent.keyDown(input, { key: 'Tab' });
    expect(item0.classList.contains('active')).toBe(true);

    // Enter navigates to active hit and closes
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-install-k3s');
    expect(onClose).toHaveBeenCalledTimes(1);

    // Clicking a result link also navigates and closes
    const link1 = item1.querySelector('a')!;
    fireEvent.click(link1);
    expect(window.location.hash).toBe('#/docs/getting-started/bootstrap#section-verify-k3s');
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
