import { type ReactNode, useMemo, useState } from 'react';
import changelogRaw from '@changelog?raw';
import { Badge, Card, cn, InlineCode, Link, Toggle, ToggleGroup } from '@aerial/ui';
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
        <InlineCode key={key}>
          {token.slice(1, -1)}
        </InlineCode>
      );
    } else {
      const linkMatch = /^\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)$/.exec(token);
      if (linkMatch) {
        nodes.push(
          <Link
            key={key}
            href={linkMatch[2]}
            external
            className="whitespace-nowrap"
          >
            <span className="font-semibold">{linkMatch[1]}</span>
          </Link>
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
      <div className="flex flex-wrap items-start justify-between gap-5 border-b border-border pb-6 sm:items-end">
        <div className="max-w-[600px]">
          <span className="mb-[0.4rem] inline-block font-mono text-xs font-bold tracking-wider text-accent">
            RELEASE FEED
          </span>
          <h1 className="mb-2 text-3xl font-extrabold leading-tight text-ink">Changelog</h1>
          <p className="text-base text-ink-muted">
            The last 7 days are tracked day-by-day and older changes are rolled up week-by-week to
            help you decide when to upgrade.
          </p>
        </div>

        <ToggleGroup
          variant="segmented"
          size="sm"
          value={[activeFilter]}
          onValueChange={(values) => {
            const next = values[0] as ChangelogFilter | undefined;
            if (next) {
              handleFilterSelect(next);
            }
          }}
          aria-label="Filter changelog entries"
        >
          {FILTER_OPTIONS.map((option) => (
            <Toggle
              key={option.id}
              value={option.id}
              data-testid={`changelog-filter-${option.id}`}
            >
              {option.label}
            </Toggle>
          ))}
        </ToggleGroup>
      </div>

      {filteredEntries.length === 0 ? (
        <div
          data-testid="changelog-empty"
          className="flex min-w-0 flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border px-6 py-10 text-center text-sm text-ink"
        >
          <div className="max-w-md min-w-0 space-y-1">
            <div className="text-sm font-semibold text-ink">
              {entries.length === 0 ? 'No changelog entries yet' : 'No matching entries'}
            </div>
            <p className="text-sm leading-5 text-ink-muted">
              {entries.length === 0
                ? 'Nightly summaries will appear here automatically as changes land on main.'
                : `No ${activeFilter === 'day' ? 'daily' : 'weekly'} entries are available yet. Switch back to All to see the full history.`}
            </p>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-6" data-testid="changelog-timeline">
          {filteredEntries.map((entry) => {
            const isHighlighted = activeEntryId === entry.id;
            return (
              <Card
                key={entry.id}
                id={entry.id}
                render={<article />}
                tone={isHighlighted ? 'accent' : 'default'}
                selected={isHighlighted}
                padding="md"
                className={cn(
                  'scroll-mt-[7.5rem] gap-0',
                  isHighlighted && 'changelog-entry-active'
                )}
                data-testid={`changelog-entry-${entry.id}`}
              >
                <div className="mb-4 flex flex-col items-start justify-between gap-3 border-b border-border pb-3 sm:flex-row sm:items-center">
                  <h2 className="text-xl font-bold text-ink">
                    <Link variant="subtle" href={`#/changelog/${entry.id}`}>
                      <span className="text-ink transition-colors hover:text-accent">
                        {entry.title}
                      </span>
                    </Link>
                  </h2>
                  <Badge
                    tone={entry.kind === 'day' ? 'accent' : 'neutral'}
                    size="sm"
                    className="shrink-0"
                  >
                    {entry.kind === 'day' ? 'Daily' : 'Weekly'}
                  </Badge>
                </div>

                <div className="flex flex-col gap-[1.15rem]">
                  {entry.sections.map((section, idx) => {
                    const breaking = isBreakingHeading(section.heading);
                    const content = (
                      <>
                        {section.heading ? (
                          <h3
                            className={cn(
                              'mb-2 text-sm font-bold uppercase tracking-wide',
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
                              className="text-base leading-normal text-ink"
                            >
                              {renderInlineMarkdown(item)}
                            </li>
                          ))}
                        </ul>
                      </>
                    );
                    return breaking ? (
                      <Card
                        key={`${entry.id}-${section.heading || idx}`}
                        render={<section />}
                        variant="recessed"
                        tone="warn"
                        surface="soft"
                        padding="sm"
                        className="changelog-section-breaking gap-0"
                      >
                        {content}
                      </Card>
                    ) : (
                      <section key={`${entry.id}-${section.heading || idx}`}>
                        {content}
                      </section>
                    );
                  })}
                </div>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}
