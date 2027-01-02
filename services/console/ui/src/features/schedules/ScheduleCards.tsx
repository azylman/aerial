import { Badge, Button, Card, CopyButton, Heading, InlineCode, Separator, StatusDot, Text, Tooltip } from '@aerial/ui';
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
    <Card variant="recessed" className="gap-0">
      <div className="mb-1.5 flex min-w-0 flex-wrap items-center justify-between gap-2">
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase>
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
        />
      </div>
      <div className="schedule-prompt-body max-h-28 min-w-0 overflow-y-auto overscroll-contain">
        <Text as="div" size="sm" className="whitespace-pre-wrap wrap-break-word">
          <QueryHighlight text={text} />
        </Text>
      </div>
    </Card>
  );
}

const CARD_CLASS = 'schedule-card justify-between gap-3.5';

export const CronCard = memo(function CronCard({ cron }: { readonly cron: CronSchedule }) {
  const statusLabel = cron.enabled ? 'Active & Enabled' : 'Disabled';
  return (
    <Card className={`${CARD_CLASS} cron-card`}>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="schedule-badge-group flex min-w-0 flex-wrap items-center gap-1.5">
          <Badge tone="accent">
            <Glyph name="alarm" /> CRON
          </Badge>
          <AgentBadge agent={cron.agent} />
          <Badge tone="neutral">
            {cron.timezone || 'UTC'}
          </Badge>
        </div>
        <div className="schedule-status-group flex min-w-0 shrink-0 items-center gap-2">
          <Tooltip.Root>
            <Tooltip.Trigger
              render={
                <Button iconOnly variant="ghost" size="sm" touchTarget aria-label={statusLabel} />
              }
            >
              <StatusDot
                tone={cron.enabled ? 'ok' : 'danger'}
                pulse={!cron.enabled}
              />
            </Tooltip.Trigger>
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup>{statusLabel}</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
          <CountdownBadge target={cron.next_run_at} />
        </div>
      </div>
      <div className="my-0.5 min-w-0">
        <Heading level={3} size="md" className="schedule-title wrap-break-word">
          <QueryHighlight text={cron.title_prefix || 'RECURRING ROUTINE'} />
        </Heading>
        <Text as="div" size="xs" tone="ok" weight="medium" className="schedule-cron-human mt-1 wrap-break-word">
          <Glyph name="calendar" /> {cron.cron_description || formatCronExpression(cron.cron_expr)}
        </Text>
      </div>
      <Text as="div" size="xs" tone="muted" className="flex min-w-0 flex-wrap gap-2.5">
        <span className="schedule-meta-item min-w-0 wrap-break-word">
          <Text as="strong" size="xs" weight="bold" tone="muted">CRON:</Text>{' '}
          <InlineCode>{cron.cron_expr}</InlineCode>
        </span>
      </Text>
      <PromptBox text={cron.prompt || ''} />
      <Separator />
      <div className="schedule-card-footer flex min-w-0 items-center justify-between gap-2">
        <Text as="span" size="xs" tone="muted" className="min-w-0 wrap-break-word">NEXT: {formatTimestamp(cron.next_run_at)}</Text>
      </div>
    </Card>
  );
});

function ThreadRef({ threadId }: { readonly threadId: string }) {
  const linkable = linkableThread(threadId);
  if (linkable === null) return <InlineCode>{threadId}</InlineCode>;
  return (
    <InlineCode className="schedule-thread-link">
      <Text as="strong" size="xs" weight="bold">#{linkable.slice(0, 8)}</Text>
    </InlineCode>
  );
}

export const OneShotCard = memo(function OneShotCard({ oneShot }: { readonly oneShot: OneShotSchedule }) {
  return (
    <Card className={`${CARD_CLASS} oneshot-card`}>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="schedule-badge-group flex min-w-0 flex-wrap items-center gap-1.5">
          <Badge tone="info">
            <Glyph name="bolt" /> ONE-SHOT
          </Badge>
          <AgentBadge agent={oneShot.agent} />
        </div>
        <div className="schedule-status-group flex min-w-0 shrink-0 items-center gap-2">
          <Tooltip.Root>
            <Tooltip.Trigger
              render={
                <Button iconOnly variant="ghost" size="sm" touchTarget aria-label="Pending execution" />
              }
            >
              <StatusDot tone="ok" />
            </Tooltip.Trigger>
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup>Pending execution</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
          <CountdownBadge target={oneShot.run_at} />
        </div>
      </div>
      <div className="my-0.5 min-w-0">
        <Heading level={3} size="md" className="schedule-title wrap-break-word">
          ONE-TIME REMINDER
        </Heading>
        <Text as="div" size="xs" tone="ok" weight="medium" className="schedule-cron-human mt-1 wrap-break-word">
          <Glyph name="target" /> Single Execution Timer
        </Text>
      </div>
      <Text as="div" size="xs" tone="muted" className="flex min-w-0 flex-wrap gap-2.5">
        <span className="schedule-meta-item min-w-0 wrap-break-word">
          <Text as="strong" size="xs" weight="bold" tone="muted">THREAD:</Text>{' '}
          <ThreadRef threadId={oneShot.thread_id || 'N/A'} />
        </span>
      </Text>
      <PromptBox text={oneShot.prompt || ''} />
      <Separator />
      <div className="schedule-card-footer flex min-w-0 items-center justify-between gap-2">
        <Text as="span" size="xs" tone="muted" className="min-w-0 wrap-break-word">RUN AT: {formatTimestamp(oneShot.run_at)}</Text>
      </div>
    </Card>
  );
});
