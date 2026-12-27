import { Badge, Card, cn } from '@aerial/ui';
import { memo } from 'react';
import type { FactItem } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
import { CopyButton } from '../../components/CopyButton';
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
      variant="glass"
      size="md"
      className={cn(
        'fact-card relative min-w-0 justify-between gap-4 overflow-hidden border-[var(--card-border)] bg-[var(--card-bg)] p-5 shadow-[var(--accent-glow)] transition-[border-color,box-shadow,transform] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] hover:shadow-[0_6px_16px_rgba(20,20,19,0.08)] motion-reduce:transition-none motion-reduce:hover:translate-y-0',
        count >= 2 &&
          'high-importance border-[rgb(var(--ae-accent-rgb)/0.4)] hover:border-[var(--accent-primary)] hover:shadow-[0_6px_16px_rgb(var(--ae-accent-rgb)/0.12)]',
      )}
    >
      <div className="fact-card-header flex items-center justify-between">
        <div className="fact-header-left flex items-center gap-2">
          <Badge
            tone="info"
            size="sm"
            className="fact-category-tag cat-system_config rounded-[4px] border-[rgb(var(--ae-info-rgb)/0.25)] bg-[rgb(var(--ae-info-rgb)/0.1)] px-2 py-0.5 text-[0.68rem] font-extrabold uppercase leading-normal tracking-[0.5px] text-[var(--accent-indigo)]"
          >
            NODE #{String(fact.id || 0)}
          </Badge>
          <AgentBadge agent={fact.agent} />
        </div>
        <div className="fact-importance-gauge flex items-center gap-[0.4rem] text-[0.68rem] font-bold text-ink-muted tabular-nums">
          <span>
            <Glyph name="bolt" /> {count}x
          </span>
        </div>
      </div>
      <div className="fact-body max-h-[180px] overflow-y-auto break-words whitespace-pre-wrap text-[0.88rem] leading-[1.55] text-ink [overflow-wrap:break-word]">
        <Highlight text={fact.fact_text} query={query} />
      </div>
      <div className="fact-footer flex items-center justify-between border-t border-[var(--card-border)] pt-3 text-[0.7rem] text-[var(--text-dim)] tabular-nums">
        <span>
          <Glyph name="timer" /> {formatTimeAgo(factAgeTimestamp(fact), now)}
        </span>
        <CopyButton
          text={fact.fact_text}
          ariaLabel="Copy fact text"
          className="fact-copy-btn rounded-[6px] border border-[var(--card-border)] bg-surface px-[0.65rem] py-[0.3rem] font-[family-name:var(--font-mono)] text-[0.65rem] font-bold text-ink-muted transition-[background-color,border-color,color] duration-200 ease-out hover:border-[var(--card-border-hover)] hover:bg-surface-elevated hover:text-ink [&.copied]:border-[var(--accent-emerald)] [&.copied]:bg-[rgb(var(--ae-ok-rgb)/0.15)] [&.copied]:text-[var(--accent-emerald)] motion-reduce:transition-none"
        />
      </div>
    </Card>
  );
});
