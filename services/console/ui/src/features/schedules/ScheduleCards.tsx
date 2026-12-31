import { Badge, Card, CopyButton, Heading, InlineCode, StatusDot, Text, Tooltip } from '@aerial/ui';
import { memo } from 'react';
import type { CronSchedule, OneShotSchedule } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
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
    <Card variant="recessed" className="schedule-prompt-wrap gap-0">
      <div className="schedule-prompt-header mb-1.5 flex items-center justify-between">
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className="prompt-lbl">
          PROMPT DIRECTIVE
        </Text>
        <CopyButton
          value={text}
          label="COPY"
          copiedLabel="COPIED"
          failedLabel="COPY"
          failedAriaLabel="Copy prompt text"
          resetDelay={1800}
          disabled={!text}
          aria-label="Copy prompt text"
          className="prompt-copy-btn"
        />
      </div>
      <div className="schedule-prompt-body max-h-[110px] overflow-y-auto text-sm leading-normal whitespace-pre-wrap break-words text-ink">
        <QueryHighlight text={text} />
      </div>
    </Card>
  );
}

const CARD_CLASS = 'schedule-card relative min-w-0 justify-between gap-3.5 overflow-hidden';

export const CronCard = memo(function CronCard({ cron }: { readonly cron: CronSchedule }) {
  const statusLabel = cron.enabled ? 'Active & Enabled' : 'Disabled';
  return (
    <Card interactive className={`${CARD_CLASS} cron-card`}>
      <div className="schedule-card-header flex items-center justify-between [&>*]:min-w-0">
        <div className="schedule-badge-group flex min-w-0 items-center gap-1.5">
          <Badge tone="accent" size="sm" className="schedule-type-badge cron">
            <Glyph name="alarm" /> CRON
          </Badge>
          <AgentBadge agent={cron.agent} />
          <Badge tone="neutral" size="sm" className="schedule-tz-badge">
            {cron.timezone || 'UTC'}
          </Badge>
        </div>
        <div className="schedule-status-group flex items-center gap-2">
          <Tooltip.Root>
            <Tooltip.Trigger
              render={
                <StatusDot
                  tone={cron.enabled ? 'ok' : 'danger'}
                  pulse={!cron.enabled}
                />
              }
            />
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup>{statusLabel}</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
          <CountdownBadge target={cron.next_run_at} />
        </div>
      </div>
      <div className="schedule-title-bar my-0.5">
        <Heading level={3} size="md" className="schedule-title">
          <QueryHighlight text={cron.title_prefix || 'RECURRING ROUTINE'} />
        </Heading>
        <Text as="div" size="xs" tone="ok" weight="medium" className="schedule-cron-human mt-1">
          <Glyph name="calendar" /> {cron.cron_description || formatCronExpression(cron.cron_expr)}
        </Text>
      </div>
      <Text as="div" size="xs" tone="muted" className="schedule-meta-bar flex flex-wrap gap-2.5">
        <span className="schedule-meta-item">
          <strong>CRON:</strong>{' '}
          <InlineCode>{cron.cron_expr}</InlineCode>
        </span>
      </Text>
      <PromptBox text={cron.prompt || ''} />
      <div className="schedule-card-footer flex items-center justify-between border-t border-border pt-2.5 [&>*]:min-w-0">
        <Text as="span" size="xs" tone="muted">NEXT: {formatTimestamp(cron.next_run_at)}</Text>
      </div>
    </Card>
  );
});

function ThreadRef({ threadId }: { readonly threadId: string }) {
  const linkable = linkableThread(threadId);
  if (linkable === null) return <InlineCode>{threadId}</InlineCode>;
  return (
    <InlineCode className="schedule-thread-link">
      <strong className="font-bold">#{linkable.slice(0, 8)}</strong>
    </InlineCode>
  );
}

export const OneShotCard = memo(function OneShotCard({ oneShot }: { readonly oneShot: OneShotSchedule }) {
  return (
    <Card interactive className={`${CARD_CLASS} oneshot-card`}>
      <div className="schedule-card-header flex items-center justify-between [&>*]:min-w-0">
        <div className="schedule-badge-group flex min-w-0 items-center gap-1.5">
          <Badge tone="info" size="sm" className="schedule-type-badge oneshot">
            <Glyph name="bolt" /> ONE-SHOT
          </Badge>
          <AgentBadge agent={oneShot.agent} />
        </div>
        <div className="schedule-status-group flex items-center gap-2">
          <Tooltip.Root>
            <Tooltip.Trigger render={<StatusDot tone="ok" />} />
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup>Pending execution</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
          <CountdownBadge target={oneShot.run_at} />
        </div>
      </div>
      <div className="schedule-title-bar my-0.5">
        <Heading level={3} size="md" className="schedule-title">
          ONE-TIME REMINDER
        </Heading>
        <Text as="div" size="xs" tone="ok" weight="medium" className="schedule-cron-human mt-1">
          <Glyph name="target" /> Single Execution Timer
        </Text>
      </div>
      <Text as="div" size="xs" tone="muted" className="schedule-meta-bar flex flex-wrap gap-2.5">
        <span className="schedule-meta-item">
          <strong>THREAD:</strong> <ThreadRef threadId={oneShot.thread_id || 'N/A'} />
        </span>
      </Text>
      <PromptBox text={oneShot.prompt || ''} />
      <div className="schedule-card-footer flex items-center justify-between border-t border-border pt-2.5 [&>*]:min-w-0">
        <Text as="span" size="xs" tone="muted">RUN AT: {formatTimestamp(oneShot.run_at)}</Text>
      </div>
    </Card>
  );
});
