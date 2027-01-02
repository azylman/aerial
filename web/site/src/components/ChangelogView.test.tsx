import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChangelogView, renderInlineMarkdown } from './ChangelogView';

const SAMPLE_CHANGELOG = [
  '# Changelog',
  '',
  '## 2026-12-17',
  '### Breaking / Upgrade Notes',
  '- **Config Migration**: Rename `old_key` to `new_key` ([#4100](https://github.com/azylman/aerial/pull/4100))',
  '### Highlights',
  '- **Pages Changelog**: Added changelog tab ([#4101](https://github.com/azylman/aerial/pull/4101))',
  '',
  '## Week of 2026-12-07',
  '### Fixes',
  '- **Queue Recovery**: Fixed retry ordering ([#4050](https://github.com/azylman/aerial/pull/4050))',
  '',
  '## 2026-12-15',
  '- Unsectioned entry item',
].join('\n');

describe('ChangelogView', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders empty state for initial header-only changelog', () => {
    render(<ChangelogView raw={'# Changelog\n\nSubtitle.\n'} />);
    expect(screen.getByTestId('changelog-empty')).toBeTruthy();
    expect(screen.getByTestId('changelog-empty').getAttribute('role')).toBe('status');
    expect(screen.getByTestId('changelog-empty').getAttribute('aria-live')).toBe('polite');
    expect(screen.getByText('No changelog entries yet')).toBeTruthy();
  });

  it('renders entries with safe inline formatting, breaking callout, and filter toggle', () => {
    render(<ChangelogView raw={SAMPLE_CHANGELOG} activeEntryId="2026-12-17" />);

    const dailyEntry = screen.getByTestId('changelog-entry-2026-12-17');
    expect(dailyEntry.getAttribute('data-selected')).toBe('true');
    const breakingBanner = dailyEntry.querySelector('[data-tone="warn"]');
    expect(breakingBanner).toBeTruthy();
    expect(breakingBanner?.getAttribute('role')).toBe('note');
    expect(dailyEntry.querySelector('strong')?.textContent).toBe('Config Migration');
    expect(dailyEntry.querySelector('code')?.textContent).toBe('old_key');

    const prLink = screen.getByRole('link', { name: '#4100' });
    expect(prLink.getAttribute('href')).toBe('https://github.com/azylman/aerial/pull/4100');
    expect(prLink.getAttribute('target')).toBe('_blank');
    expect(prLink.getAttribute('rel')).toBe('noopener noreferrer');

    // Filter to Weekly
    fireEvent.click(screen.getByTestId('changelog-filter-week'));
    expect(screen.queryByTestId('changelog-entry-2026-12-17')).toBeNull();
    expect(screen.getByTestId('changelog-entry-week-of-2026-12-07')).toBeTruthy();

    // Filter to Daily
    fireEvent.click(screen.getByTestId('changelog-filter-day'));
    expect(screen.getByTestId('changelog-entry-2026-12-17')).toBeTruthy();
    expect(screen.queryByTestId('changelog-entry-week-of-2026-12-07')).toBeNull();

    // Filter back to All and verify clicking the active toggle keeps it selected
    fireEvent.click(screen.getByTestId('changelog-filter-all'));
    fireEvent.click(screen.getByTestId('changelog-filter-all'));
    expect(screen.getByTestId('changelog-filter-all').getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByTestId('changelog-entry-2026-12-17')).toBeTruthy();
    expect(screen.getByTestId('changelog-entry-week-of-2026-12-07')).toBeTruthy();
  });

  it('shows filtered empty state when no entries match selected kind', () => {
    render(<ChangelogView raw={'## 2026-12-17\n- Daily item\n'} />);
    fireEvent.click(screen.getByTestId('changelog-filter-week'));
    expect(screen.getByTestId('changelog-empty')).toBeTruthy();
    expect(screen.getByText('No matching entries')).toBeTruthy();

    cleanup();
    render(<ChangelogView raw={'## Week of 2026-12-07\n- Weekly item\n'} />);
    fireEvent.click(screen.getByTestId('changelog-filter-day'));
    expect(screen.getByText(/No daily entries are available yet/i)).toBeTruthy();
  });

  it('supports controlled filter props', () => {
    const onFilterChange = vi.fn();
    render(<ChangelogView raw={SAMPLE_CHANGELOG} filter="week" onFilterChange={onFilterChange} />);
    expect(screen.queryByTestId('changelog-entry-2026-12-17')).toBeNull();
    expect(screen.getByTestId('changelog-entry-week-of-2026-12-07')).toBeTruthy();

    fireEvent.click(screen.getByTestId('changelog-filter-day'));
    expect(onFilterChange).toHaveBeenCalledWith('day');
  });

  it('leaves non-http links as plain text in renderInlineMarkdown', () => {
    const nodes = renderInlineMarkdown('Check [bad](javascript:alert(1)) safely');
    expect(nodes).toEqual(['Check [bad](javascript:alert(1)) safely']);
  });
});
