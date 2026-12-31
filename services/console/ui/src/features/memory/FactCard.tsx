import { Badge, Card, cn, CopyButton } from '@aerial/ui';
import { memo } from 'react';
import type { FactItem } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
import { Glyph } from '../../components/Glyph';
import { formatTimeAgo } from '../../lib/formatters';
import { Highlight } from '../../lib/search';
import { factAgeTimestamp } from './model';

export interface FactCardProps {
  readonly fact: FactItem;
  /** Clamped reinforcement count (IndexedFact.count). */
  readonly count: number;
  /** Trimmed search text to highlight (original case; matching is case-insensitive). */
  readonly query: string;
  /** Instant the card ages from: when the archive payload was synced. */
  readonly now: number;
}

/**
 * One memory fact card. Memoized: poll results are reconciled, so an unchanged fact
 * keeps its reference and its card never re-renders; copy reads the text from props instead of
 * an index into the filtered list.
 */
export const FactCard = memo(function FactCard({ fact, count, query, now }: FactCardProps) {
  return (
    <Card
      size="md"
      interactive
      tone={count >= 2 ? 'accent' : 'default'}
      className={cn(
        'fact-card relative min-w-0 justify-between gap-4 overflow-hidden transition-[border-color,box-shadow,transform] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] hover:-translate-y-0.5 motion-reduce:transition-none motion-reduce:hover:translate-y-0',
        count >= 2 && 'high-importance',
      )}
    >
      <div className="fact-card-header flex items-center justify-between">
        <div className="fact-header-left flex items-center gap-2">
          <Badge tone="info" size="sm" className="fact-category-tag cat-system_config">
            NODE #{String(fact.id || 0)}
          </Badge>
          <AgentBadge agent={fact.agent} />
        </div>
        <div className="fact-importance-gauge flex items-center gap-[0.4rem] text-xs font-bold text-ink-muted tabular-nums">
          <span>
            <Glyph name="bolt" /> {count}x
          </span>
        </div>
      </div>
      <div className="fact-body max-h-[180px] overflow-y-auto break-words whitespace-pre-wrap text-sm leading-normal text-ink [overflow-wrap:break-word]">
        <Highlight text={fact.fact_text} query={query} />
      </div>
      <div className="fact-footer flex items-center justify-between border-t border-border pt-3 text-xs text-ink-muted tabular-nums">
        <span>
          <Glyph name="timer" /> {formatTimeAgo(factAgeTimestamp(fact), now)}
        </span>
        <CopyButton
          value={fact.fact_text}
          variant="ghost"
          size="sm"
          label="COPY"
          copiedLabel="COPIED"
          failedLabel="COPY"
          failedAriaLabel="Copy fact text"
          resetDelay={1800}
          disabled={!fact.fact_text}
          aria-label="Copy fact text"
          className="fact-copy-btn"
        />
      </div>
    </Card>
  );
});
