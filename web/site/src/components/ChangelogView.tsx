import { type ReactNode, useMemo, useState } from 'react';
import changelogRaw from '@changelog?raw';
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
        <code key={key} className="changelog-inline-code">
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
            className="changelog-pr-link"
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
    <div className="changelog-view" data-testid="changelog-view">
      <header className="changelog-header">
        <div className="changelog-header-text">
          <span className="changelog-eyebrow">RELEASE FEED</span>
          <h1 className="changelog-title">Changelog</h1>
          <p className="changelog-subtitle">
            The last 7 days are tracked day-by-day and older changes are rolled up week-by-week to
            help you decide when to upgrade.
          </p>
        </div>

        <div className="changelog-filters" role="group" aria-label="Filter changelog entries">
          {FILTER_OPTIONS.map((option) => {
            const isSelected = activeFilter === option.id;
            return (
              <button
                key={option.id}
                type="button"
                className={`changelog-filter-btn ${isSelected ? 'active' : ''}`}
                aria-pressed={isSelected}
                data-testid={`changelog-filter-${option.id}`}
                onClick={() => handleFilterSelect(option.id)}
              >
                {option.label}
              </button>
            );
          })}
        </div>
      </header>

      {filteredEntries.length === 0 ? (
        <div className="changelog-empty" data-testid="changelog-empty">
          <h2 className="changelog-empty-title">
            {entries.length === 0 ? 'No changelog entries yet' : 'No matching entries'}
          </h2>
          <p className="changelog-empty-copy">
            {entries.length === 0
              ? 'Nightly summaries will appear here automatically as changes land on main.'
              : `No ${activeFilter === 'day' ? 'daily' : 'weekly'} entries are available yet. Switch back to All to see the full history.`}
          </p>
        </div>
      ) : (
        <div className="changelog-timeline" data-testid="changelog-timeline">
          {filteredEntries.map((entry) => {
            const isHighlighted = activeEntryId === entry.id;
            return (
              <article
                key={entry.id}
                id={entry.id}
                className={`changelog-entry ${isHighlighted ? 'changelog-entry-active' : ''}`}
                data-testid={`changelog-entry-${entry.id}`}
              >
                <div className="changelog-entry-header">
                  <h2 className="changelog-entry-title">
                    <a href={`#/changelog/${entry.id}`} className="changelog-entry-anchor">
                      {entry.title}
                    </a>
                  </h2>
                  <span className={`changelog-kind-badge changelog-kind-${entry.kind}`}>
                    {entry.kind === 'day' ? 'Daily' : 'Weekly'}
                  </span>
                </div>

                <div className="changelog-entry-body">
                  {entry.sections.map((section, idx) => {
                    const breaking = isBreakingHeading(section.heading);
                    return (
                      <section
                        key={`${entry.id}-${section.heading || idx}`}
                        className={`changelog-section ${breaking ? 'changelog-section-breaking' : ''}`}
                      >
                        {section.heading ? (
                          <h3 className="changelog-section-heading">{section.heading}</h3>
                        ) : null}
                        <ul className="changelog-list">
                          {section.items.map((item, itemIdx) => (
                            <li key={`${entry.id}-${idx}-${itemIdx}`} className="changelog-list-item">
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
