import { Badge, type BadgeTone, cn, Text, type TextTone } from '@aerial/ui';
import { memo } from 'react';
import { GlyphText } from '../../components/Glyph';
import { formatCountdown } from '../../lib/formatters';
import { useServerNow } from './clock';

const COUNTDOWN_TONE: Readonly<Record<string, BadgeTone>> = {
  'countdown-urgent': 'warn',
  'countdown-triggering': 'accent',
  'countdown-overdue': 'neutral',
};

/**
 * Live countdown badge on a schedule card (startSchedulesTicker's per-card writer). It is the only
 * part of a card on the 1s clock, so a tick re-renders this span and never the card.
 */
export const CountdownBadge = memo(function CountdownBadge({ target }: { readonly target: string }) {
  const cd = formatCountdown(target, useServerNow());
  const tone = COUNTDOWN_TONE[cd.cssClass] ?? 'accent';
  return (
    <Badge
      tone={tone}
      className={cn('schedule-countdown-badge', cd.cssClass)}
    >
      <GlyphText icon={cd.icon} text={cd.text} />
    </Badge>
  );
});

const COUNTDOWN_TEXT_TONE: Readonly<Record<string, TextTone>> = {
  'countdown-urgent': 'warn',
  'countdown-triggering': 'accent',
  'countdown-overdue': 'muted',
};

/** NEXT TRIGGER summary value: countdown to `target`, or NO UPCOMING. */
export const NextTriggerValue = memo(function NextTriggerValue({ target }: { readonly target: string | null }) {
  const now = useServerNow();
  if (target === null) {
    return (
      <Text as="span" size="lg" weight="bold" tabular id="schedules-next-trigger">
        NO UPCOMING
      </Text>
    );
  }
  const cd = formatCountdown(target, now);
  const tone = COUNTDOWN_TEXT_TONE[cd.cssClass] ?? 'default';
  return (
    <Text
      as="span"
      size="lg"
      tone={tone}
      weight="bold"
      tabular
      className={cn(cd.cssClass, 'inline-flex min-w-0 max-w-full items-center gap-1.5')}
      id="schedules-next-trigger"
    >
      <GlyphText icon={cd.icon} text={cd.text} />
    </Text>
  );
});
