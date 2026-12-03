import { describe, expect, it } from 'vitest';
import { filterCategories, HANDBOOK_CATEGORIES, type HandbookCategory } from './chapters';
import {
  buildHandbookSearchIndex,
  searchHandbook,
  stripInlineMarkdown,
  tokenizeSearchQuery,
} from './handbookSearch';

const TEST_CATEGORIES: readonly HandbookCategory[] = [
  {
    id: 'platform',
    number: 1,
    title: 'Platform Foundations',
    summary: 'Core orchestration and cluster routing.',
    pages: [
      {
        id: 'durable-workflows',
        title: 'Durable Workflows',
        summary: 'Reliable execution with replay and journaling.',
        sections: [
          {
            id: 'workflow-basics',
            title: 'Workflow Basics',
            lead: 'Use **durable** execution for `long-running` tasks.',
            paragraphs: [
              'Every workflow step is journaled to storage so restarts resume cleanly without duplicating side effects across distributed nodes in the cluster.',
            ],
            steps: ['Register the service endpoint', 'Invoke with an idempotency key'],
            bullets: ['Automatic retry with exponential backoff'],
            checkpoint: 'Verify journal replay completes cleanly.',
            diagram: { id: 'restate-nats-flow', caption: 'Durable journal replay diagram' },
            tables: [
              {
                caption: 'Retry policy parameters',
                headers: ['Parameter', 'Default'],
                rows: [['maxAttempts', '5']],
              },
            ],
            codeSnippets: [
              {
                caption: 'Register handler',
                code: 'restate.Register(handler)',
              },
            ],
            callout: {
              type: 'tip',
              title: 'Idempotency keys',
              text: 'Always supply a deterministic key for external webhooks.',
            },
          },
        ],
      },
      {
        id: 'body-match-only',
        title: 'General Notes',
        summary: 'Miscellaneous platform notes.',
        sections: [
          {
            id: 'notes-section',
            title: 'Miscellaneous',
            paragraphs: [
              'This section mentions durable workflows only inside a long body paragraph so it scores lower than a page title match. '.repeat(
                3,
              ) + 'Additional trailing context for excerpt truncation testing.',
            ],
          },
        ],
      },
    ],
  },
  {
    id: 'security',
    number: 2,
    title: 'Security Model',
    summary: 'Authentication and secret boundaries.',
    pages: [
      {
        id: 'secret-management',
        title: 'Secret Management',
        summary: 'Zero plaintext tokens on disk.',
        sections: [
          {
            id: 'ephemeral-auth',
            title: 'Ephemeral Auth Headers',
            paragraphs: ['Credentials are injected in memory per request.'],
          },
        ],
      },
    ],
  },
];

describe('tokenizeSearchQuery', () => {
  it('lowercases, trims, splits on whitespace, and deduplicates tokens', () => {
    expect(tokenizeSearchQuery('')).toEqual([]);
    expect(tokenizeSearchQuery('   \t\n  ')).toEqual([]);
    expect(tokenizeSearchQuery('  Restate   NATS  restate  ')).toEqual(['restate', 'nats']);
  });
});

describe('stripInlineMarkdown', () => {
  it('strips backticks and bold markers and collapses whitespace', () => {
    expect(stripInlineMarkdown('Use **durable** `restate`   workflows')).toBe(
      'Use durable restate workflows',
    );
  });
});

describe('buildHandbookSearchIndex and searchHandbook', () => {
  const index = buildHandbookSearchIndex(TEST_CATEGORIES);

  it('indexes every subsection across all real handbook categories', () => {
    const fullIndex = buildHandbookSearchIndex(HANDBOOK_CATEGORIES);
    const totalSections = HANDBOOK_CATEGORIES.reduce(
      (sum, cat) => sum + cat.pages.reduce((pSum, page) => pSum + page.sections.length, 0),
      0,
    );
    expect(fullIndex).toHaveLength(totalSections);
    expect(fullIndex.length).toBeGreaterThan(30);
  });

  it('returns empty results for blank queries', () => {
    expect(searchHandbook('', index)).toEqual([]);
    expect(searchHandbook('   ', index)).toEqual([]);
  });

  it('enforces multi-word AND matching across all indexed fields', () => {
    const hits = searchHandbook('maxAttempts webhooks', index);
    expect(hits).toHaveLength(1);
    expect(hits[0]!.sectionId).toBe('workflow-basics');
    expect(hits[0]!.href).toBe('#/docs/platform/durable-workflows#section-workflow-basics');

    expect(searchHandbook('maxAttempts nonexistenttoken', index)).toEqual([]);
  });

  it('ranks title and exact phrase matches above body-only matches', () => {
    const hits = searchHandbook('durable workflows', index);
    expect(hits).toHaveLength(2);
    expect(hits[0]!.pageId).toBe('durable-workflows');
    expect(hits[1]!.pageId).toBe('body-match-only');
    expect(hits[0]!.score).toBeGreaterThan(hits[1]!.score);
    // Snippet prefers non-title content over repeating the page title
    const topSnippet = hits[0]!.snippetSegments.map((s) => s.text).join('');
    expect(topSnippet).not.toBe('Durable Workflows');

    // Falls back to title field when only a title matches
    const titleOnly = searchHandbook('Security Model', index);
    expect(titleOnly).toHaveLength(1);
    expect(titleOnly[0]!.snippetSegments.map((s) => s.text).join('')).toBe('Security Model');
  });

  it('respects the result limit parameter', () => {
    const hits = searchHandbook('durable', index, 1);
    expect(hits).toHaveLength(1);
  });

  it('strips markdown and builds highlighted snippet segments with truncation for long text', () => {
    const leadHits = searchHandbook('long-running', index);
    expect(leadHits).toHaveLength(1);
    const leadText = leadHits[0]!.snippetSegments.map((s) => s.text).join('');
    expect(leadText).not.toContain('`');
    expect(leadText).not.toContain('**');
    expect(leadHits[0]!.snippetSegments.some((s) => s.match && s.text.toLowerCase() === 'long-running')).toBe(
      true,
    );

    const longHits = searchHandbook('truncation', index);
    expect(longHits).toHaveLength(1);
    const longText = longHits[0]!.snippetSegments.map((s) => s.text).join('');
    expect(longText.length).toBeLessThanOrEqual(150);
    expect(longText.startsWith('…')).toBe(true);
    expect(longHits[0]!.snippetSegments.some((s) => s.match && s.text.toLowerCase() === 'truncation')).toBe(
      true,
    );

    const startHits = searchHandbook('mentions', index);
    expect(startHits).toHaveLength(1);
    const startText = startHits[0]!.snippetSegments.map((s) => s.text).join('');
    expect(startText.endsWith('…')).toBe(true);
    expect(startText.startsWith('…')).toBe(false);
  });

  it('searches the default handbook index when no explicit index is passed', () => {
    const hits = searchHandbook('GitOps');
    expect(hits.length).toBeGreaterThan(0);
    expect(hits[0]!.href).toMatch(/^#\/docs\/[^/]+\/[^#]+#section-/);
  });
});

describe('filterCategories multi-word upgrade', () => {
  it('supports multi-word AND matching across category, page, and subsection fields', () => {
    const crossField = filterCategories(TEST_CATEGORIES, 'platform maxAttempts');
    expect(crossField).toHaveLength(1);
    expect(crossField[0]!.pages).toHaveLength(1);
    expect(crossField[0]!.pages[0]!.sections).toHaveLength(1);
    expect(crossField[0]!.pages[0]!.sections[0]!.id).toBe('workflow-basics');

    const pageMatch = filterCategories(TEST_CATEGORIES, 'security plaintext');
    expect(pageMatch).toHaveLength(1);
    expect(pageMatch[0]!.pages[0]!.id).toBe('secret-management');

    expect(filterCategories(TEST_CATEGORIES, 'security maxAttempts')).toEqual([]);
  });
});
