import { Badge, Card } from '@aerial/ui';
import { memo } from 'react';
import type { CronSchedule, OneShotSchedule } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
import { CopyButton } from '../../components/CopyButton';
import { Glyph } from '../../components/Glyph';
import { formatCronExpression } from '../../lib/cron';
import { formatTimestamp } from '../../lib/formatters';
import { QueryHighlight } from '../../lib/search';
import { CountdownBadge } from './Countdown';
import { linkableThread } from './model';

// Cron and one-shot cards. Each card is memoized on its reconciled schedule
// object alone, so polls that leave a schedule unchanged skip it and a keystroke only reaches its
// QueryHighlight leaves (through the HighlightQuery context); the countdown is a leaf on the
// shared 1s clock.

function PromptBox({ text }: { readonly text: string }) {
  return (
    <div className="schedule-prompt-wrap rounded-lg border border-[var(--card-border)] bg-surface-elevated p-3">
      <div className="schedule-prompt-header mb-[0.4rem] flex items-center justify-between">
        <span className="prompt-lbl text-[0.65rem] font-bold tracking-[0.5px] text-[var(--text-dim)]">
          PROMPT DIRECTIVE
        </span>
        <CopyButton
          text={text}
          ariaLabel="Copy prompt text"
          className="prompt-copy-btn rounded-[4px] border border-[var(--card-border)] bg-surface px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.62rem] font-bold text-ink-muted hover:border-[var(--card-border-hover)] hover:bg-surface-elevated hover:text-ink data-[copied=true]:border-[rgb(var(--ae-ok-rgb)/0.45)] data-[copied=true]:bg-[rgb(var(--ae-ok-rgb)/0.14)] data-[copied=true]:text-ok data-[copied=true]:hover:text-ok data-[failed=true]:border-[rgb(var(--ae-danger-rgb)/0.45)] data-[failed=true]:text-danger data-[failed=true]:hover:text-danger"
        />
      </div>
      <div className="schedule-prompt-body max-h-[110px] overflow-y-auto text-[0.8rem] leading-[1.45] whitespace-pre-wrap break-words text-ink">
        <QueryHighlight text={text} />
      </div>
    </div>
  );
}

const CARD_CLASS =
  'schedule-card relative min-w-0 justify-between gap-[0.9rem] overflow-hidden border-[var(--card-border)] p-5 shadow-[var(--accent-glow)] transition-[border-color,box-shadow,transform] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] hover:shadow-[0_6px_16px_rgba(20,20,19,0.08)] motion-reduce:transition-none motion-reduce:hover:translate-y-0';

export const CronCard = memo(function CronCard({ cron }: { readonly cron: CronSchedule }) {
  return (
    <Card variant="glass" size="md" className={`${CARD_CLASS} cron-card`}>
      <div className="schedule-card-header flex items-center justify-between [&>*]:min-w-0">
        <div className="schedule-badge-group flex min-w-0 items-center gap-1.5">
          <Badge
            tone="accent"
            size="sm"
            className="schedule-type-badge cron rounded-[4px] px-2 py-0.5 text-[0.68rem] font-extrabold uppercase leading-normal tracking-[0.6px]"
          >
            <Glyph name="alarm" /> CRON
          </Badge>
          <AgentBadge agent={cron.agent} />
          <Badge
            tone="neutral"
            size="sm"
            className="schedule-tz-badge rounded-[4px] px-1.5 py-0.5 text-[0.65rem] leading-normal text-[var(--text-dim)]"
          >
            {cron.timezone || 'UTC'}
          </Badge>
        </div>
        <div className="schedule-status-group flex items-center gap-2">
          <span
            className={cron.enabled ? 'pulse-dot healthy' : 'pulse-dot unhealthy'}
            title={cron.enabled ? 'Active & Enabled' : 'Disabled'}
          />
          <CountdownBadge target={cron.next_run_at} />
        </div>
      </div>
      <div className="schedule-title-bar my-[0.1rem]">
        <h3 className="schedule-title font-[family-name:var(--font-heading)] text-[1.05rem] font-bold leading-[1.3] text-ink">
          <QueryHighlight text={cron.title_prefix || 'RECURRING ROUTINE'} />
        </h3>
        <div className="schedule-cron-human mt-1 text-[0.78rem] font-medium text-ok">
          <Glyph name="calendar" /> {cron.cron_description || formatCronExpression(cron.cron_expr)}
        </div>
      </div>
      <div className="schedule-meta-bar flex flex-wrap gap-2.5 text-[0.72rem] text-ink-muted">
        <span className="schedule-meta-item">
          <strong>CRON:</strong>{' '}
          <code className="rounded-[3px] border border-[var(--card-border)] bg-surface-elevated px-[5px] py-px text-ink">
            {cron.cron_expr}
          </code>
        </span>
      </div>
      <PromptBox text={cron.prompt || ''} />
      <div className="schedule-card-footer flex items-center justify-between border-t border-[var(--card-border)] pt-[0.6rem] text-[0.68rem] text-[var(--text-dim)] [&>*]:min-w-0">
        <span>NEXT: {formatTimestamp(cron.next_run_at)}</span>
      </div>
    </Card>
  );
});

function ThreadRef({ threadId }: { readonly threadId: string }) {
  const linkable = linkableThread(threadId);
  const codeClass = 'rounded-[3px] border border-[var(--card-border)] bg-surface-elevated px-[5px] py-px';
  if (linkable === null) return <code className={`${codeClass} text-ink`}>{threadId}</code>;
  return <code className={`schedule-thread-link ${codeClass} font-bold text-accent`}>#{linkable.slice(0, 8)}</code>;
}

export const OneShotCard = memo(function OneShotCard({ oneShot }: { readonly oneShot: OneShotSchedule }) {
  return (
    <Card variant="glass" size="md" className={`${CARD_CLASS} oneshot-card`}>
      <div className="schedule-card-header flex items-center justify-between [&>*]:min-w-0">
        <div className="schedule-badge-group flex min-w-0 items-center gap-1.5">
          <Badge
            tone="info"
            size="sm"
            className="schedule-type-badge oneshot rounded-[4px] px-2 py-0.5 text-[0.68rem] font-extrabold uppercase leading-normal tracking-[0.6px]"
          >
            <Glyph name="bolt" /> ONE-SHOT
          </Badge>
          <AgentBadge agent={oneShot.agent} />
        </div>
        <div className="schedule-status-group flex items-center gap-2">
          <span className="pulse-dot healthy" title="Pending execution" />
          <CountdownBadge target={oneShot.run_at} />
        </div>
      </div>
      <div className="schedule-title-bar my-[0.1rem]">
        <h3 className="schedule-title font-[family-name:var(--font-heading)] text-[1.05rem] font-bold leading-[1.3] text-ink">
          ONE-TIME REMINDER
        </h3>
        <div className="schedule-cron-human mt-1 text-[0.78rem] font-medium text-ok">
          <Glyph name="target" /> Single Execution Timer
        </div>
      </div>
      <div className="schedule-meta-bar flex flex-wrap gap-2.5 text-[0.72rem] text-ink-muted">
        <span className="schedule-meta-item">
          <strong>THREAD:</strong> <ThreadRef threadId={oneShot.thread_id || 'N/A'} />
        </span>
      </div>
      <PromptBox text={oneShot.prompt || ''} />
      <div className="schedule-card-footer flex items-center justify-between border-t border-[var(--card-border)] pt-[0.6rem] text-[0.68rem] text-[var(--text-dim)] [&>*]:min-w-0">
        <span>RUN AT: {formatTimestamp(oneShot.run_at)}</span>
      </div>
    </Card>
  );
});
