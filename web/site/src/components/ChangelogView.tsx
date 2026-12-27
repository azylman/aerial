import { type ReactNode, useMemo, useState } from 'react';
import changelogRaw from '@changelog?raw';
import { Badge, Button, cn } from '@aerial/ui';
import { type ChangelogEntry, parseChangelog } from '../data/changelogParser';

export type ChangelogFilter = 'all' | 'day' | 'week';

export interface ChangelogViewProps {
  raw?: string | undefined;
  activeEntryId?: string | undefined;
  filter?: ChangelogFilter | undefined;
  onFilterChange?: ((filter: ChangelogFilter) => void) | undefined;
}

const INLINE_TOKEN_RE = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\(https?:\/\/[^)\s]+\))/g;

export function renderInlineMarkdown(text: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  INLINE_TOKEN_RE.lastIndex = 0;
  while ((match = INLINE_TOKEN_RE.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(text.slice(lastIndex, match.index));
    }

    const token = match[0];
    const key = `${match.index}-${token.length}`;
    if (token.startsWith('**') && token.endsWith('**')) {
      nodes.push(<strong key={key}>{token.slice(2, -2)}</strong>);
    } else if (token.startsWith('`') && token.endsWith('`')) {
      nodes.push(
        <code
          key={key}
          className="rounded border border-border bg-surface-elevated px-[0.35rem] py-[0.05rem] text-[0.85em]"
        >
          {token.slice(1, -1)}
        </code>
      );
    } else {
      const linkMatch = /^\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)$/.exec(token);
      if (linkMatch) {
        nodes.push(
          <a
            key={key}
            href={linkMatch[2]}
            className="whitespace-nowrap font-semibold text-accent"
            target="_blank"
            rel="noopener noreferrer"
          >
            {linkMatch[1]}
          </a>
        );
      }
    }

    lastIndex = match.index + token.length;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }

  return nodes;
}

function isBreakingHeading(heading: string): boolean {
  return /breaking|upgrade/i.test(heading);
}

const FILTER_OPTIONS: readonly { readonly id: ChangelogFilter; readonly label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'day', label: 'Daily' },
  { id: 'week', label: 'Weekly' },
];

export function ChangelogView({
  raw = changelogRaw,
  activeEntryId,
  filter: controlledFilter,
  onFilterChange,
}: ChangelogViewProps) {
  const [internalFilter, setInternalFilter] = useState<ChangelogFilter>('all');
  const activeFilter = controlledFilter ?? internalFilter;

  const entries = useMemo<ChangelogEntry[]>(() => parseChangelog(raw), [raw]);
  const filteredEntries = useMemo(
    () => (activeFilter === 'all' ? entries : entries.filter((e) => e.kind === activeFilter)),
    [entries, activeFilter]
  );

  const handleFilterSelect = (next: ChangelogFilter) => {
    if (onFilterChange) {
      onFilterChange(next);
    } else {
      setInternalFilter(next);
    }
  };

  return (
    <div className="mx-auto flex max-w-[880px] flex-col gap-8" data-testid="changelog-view">
      <header className="flex flex-wrap items-start justify-between gap-5 border-b border-border pb-6 sm:items-end">
        <div className="max-w-[600px]">
          <span className="mb-[0.4rem] inline-block font-mono text-xs font-bold tracking-[0.08em] text-accent">
            RELEASE FEED
          </span>
          <h1 className="mb-2 text-[2rem] font-extrabold leading-[1.2] text-ink">Changelog</h1>
          <p className="text-[0.95rem] text-ink-muted">
            The last 7 days are tracked day-by-day and older changes are rolled up week-by-week to
            help you decide when to upgrade.
          </p>
        </div>

        <div
          className="inline-flex items-center gap-1 rounded-lg border border-border bg-surface p-1"
          role="group"
          aria-label="Filter changelog entries"
        >
          {FILTER_OPTIONS.map((option) => {
            const isSelected = activeFilter === option.id;
            return (
              <Button
                key={option.id}
                type="button"
                variant="ghost"
                size="sm"
                className={cn(
                  'h-auto rounded-md border-0 px-3 py-[0.35rem] text-[0.8125rem] font-semibold',
                  isSelected
                    ? 'active bg-surface-elevated text-accent shadow-[inset_0_0_0_1px_var(--ae-border)] hover:bg-surface-elevated hover:text-accent'
                    : 'bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink'
                )}
                aria-pressed={isSelected}
                data-testid={`changelog-filter-${option.id}`}
                onClick={() => handleFilterSelect(option.id)}
              >
                {option.label}
              </Button>
            );
          })}
        </div>
      </header>

      {filteredEntries.length === 0 ? (
        <div
          className="rounded-xl border border-dashed border-border bg-surface px-6 py-12 text-center"
          data-testid="changelog-empty"
        >
          <h2 className="mb-[0.4rem] text-[1.15rem] font-bold text-ink">
            {entries.length === 0 ? 'No changelog entries yet' : 'No matching entries'}
          </h2>
          <p className="mx-auto max-w-[480px] text-[0.95rem] text-ink-muted">
            {entries.length === 0
              ? 'Nightly summaries will appear here automatically as changes land on main.'
              : `No ${activeFilter === 'day' ? 'daily' : 'weekly'} entries are available yet. Switch back to All to see the full history.`}
          </p>
        </div>
      ) : (
        <div className="flex flex-col gap-6" data-testid="changelog-timeline">
          {filteredEntries.map((entry) => {
            const isHighlighted = activeEntryId === entry.id;
            return (
              <article
                key={entry.id}
                id={entry.id}
                className={cn(
                  'scroll-mt-[7.5rem] rounded-xl border bg-surface p-[1.15rem] transition-[border-color] duration-150 ease-out sm:p-6',
                  isHighlighted ? 'changelog-entry-active border-accent' : 'border-border'
                )}
                data-testid={`changelog-entry-${entry.id}`}
              >
                <div className="mb-4 flex flex-col items-start justify-between gap-3 border-b border-border pb-3 sm:flex-row sm:items-center">
                  <h2 className="text-xl font-bold text-ink">
                    <a
                      href={`#/changelog/${entry.id}`}
                      className="text-inherit no-underline hover:text-accent hover:no-underline"
                    >
                      {entry.title}
                    </a>
                  </h2>
                  <Badge
                    tone={entry.kind === 'day' ? 'accent' : 'neutral'}
                    size="sm"
                    className={cn(
                      'shrink-0 bg-surface-elevated px-[0.55rem] py-[0.15rem] font-mono text-xs font-semibold',
                      entry.kind === 'day'
                        ? 'border-accent text-accent dark:bg-surface-elevated'
                        : 'border-border text-ink-muted'
                    )}
                  >
                    {entry.kind === 'day' ? 'Daily' : 'Weekly'}
                  </Badge>
                </div>

                <div className="flex flex-col gap-[1.15rem]">
                  {entry.sections.map((section, idx) => {
                    const breaking = isBreakingHeading(section.heading);
                    return (
                      <section
                        key={`${entry.id}-${section.heading || idx}`}
                        className={cn(
                          breaking &&
                            'changelog-section-breaking rounded-lg border border-warn border-l-4 bg-surface-elevated px-4 py-[0.9rem]'
                        )}
                      >
                        {section.heading ? (
                          <h3
                            className={cn(
                              'mb-2 text-[0.9rem] font-bold uppercase tracking-[0.04em]',
                              breaking ? 'text-warn' : 'text-ink-muted'
                            )}
                          >
                            {section.heading}
                          </h3>
                        ) : null}
                        <ul className="flex list-disc flex-col gap-[0.45rem] pl-5">
                          {section.items.map((item, itemIdx) => (
                            <li
                              key={`${entry.id}-${idx}-${itemIdx}`}
                              className="text-[0.95rem] leading-[1.55] text-ink"
                            >
                              {renderInlineMarkdown(item)}
                            </li>
                          ))}
                        </ul>
                      </section>
                    );
                  })}
                </div>
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
}
