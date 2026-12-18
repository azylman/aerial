import { describe, expect, it } from 'vitest';
import { parseChangelog } from './changelogParser';

describe('parseChangelog', () => {
  it('returns an empty array for empty or header-only changelog', () => {
    expect(parseChangelog('')).toEqual([]);
    expect(
      parseChangelog(
        '# Changelog\n\nUser-facing summary of changes to Aerial.\n'
      )
    ).toEqual([]);
  });

  it('parses daily and weekly entries with subsections and bullets', () => {
    const raw = [
      '# Changelog',
      '',
      'Subtitle line.',
      '',
      '## 2026-12-17',
      '### Breaking / Upgrade Notes',
      '- **Config Migration**: Rename `old_key` to `new_key` ([#4100](https://github.com/azylman/aerial/pull/4100))',
      '### Highlights',
      '- **Changelog Tab**: Added top-level Changelog tab ([#4101](https://github.com/azylman/aerial/pull/4101))',
      '### Fixes',
      '* **Theme Sync**: Fixed light-mode border contrast ([#4102](https://github.com/azylman/aerial/pull/4102))',
      '',
      '## Week of 2026-12-07',
      '### Highlights',
      '- **Durable Workflows**: Rolled out Restate recovery improvements ([#4050](https://github.com/azylman/aerial/pull/4050))',
      '### Empty Section',
      '',
    ].join('\n');

    expect(parseChangelog(raw)).toEqual([
      {
        id: '2026-12-17',
        title: '2026-12-17',
        kind: 'day',
        sections: [
          {
            heading: 'Breaking / Upgrade Notes',
            items: [
              '**Config Migration**: Rename `old_key` to `new_key` ([#4100](https://github.com/azylman/aerial/pull/4100))',
            ],
          },
          {
            heading: 'Highlights',
            items: [
              '**Changelog Tab**: Added top-level Changelog tab ([#4101](https://github.com/azylman/aerial/pull/4101))',
            ],
          },
          {
            heading: 'Fixes',
            items: [
              '**Theme Sync**: Fixed light-mode border contrast ([#4102](https://github.com/azylman/aerial/pull/4102))',
            ],
          },
        ],
      },
      {
        id: 'week-of-2026-12-07',
        title: 'Week of 2026-12-07',
        kind: 'week',
        sections: [
          {
            heading: 'Highlights',
            items: [
              '**Durable Workflows**: Rolled out Restate recovery improvements ([#4050](https://github.com/azylman/aerial/pull/4050))',
            ],
          },
        ],
      },
    ]);
  });

  it('handles bullets directly under an H2 heading without an H3 subsection', () => {
    const raw = '## 2026-12-16\n- Direct bullet item\n';
    expect(parseChangelog(raw)).toEqual([
      {
        id: '2026-12-16',
        title: '2026-12-16',
        kind: 'day',
        sections: [
          {
            heading: '',
            items: ['Direct bullet item'],
          },
        ],
      },
    ]);
  });
});
