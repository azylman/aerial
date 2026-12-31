import { Badge, type BadgeTone, cn } from '@aerial/ui';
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
      size="sm"
      className={cn(
        'schedule-countdown-badge',
        cd.cssClass,
        cd.cssClass === 'countdown-triggering' && 'motion-ready:animate-[pulse-trigger_0.8s_infinite_alternate]',
        cd.cssClass === 'countdown-urgent' && 'motion-ready:animate-[pulse-border_1.2s_infinite_alternate]',
        'transition-[background-color,border-color,color] duration-300 ease-out tabular-nums motion-reduce:transition-none',
      )}
    >
      <GlyphText icon={cd.icon} text={cd.text} />
    </Badge>
  );
});

/** NEXT TRIGGER summary value: countdown to `target`, or NO UPCOMING. */
export const NextTriggerValue = memo(function NextTriggerValue({ target }: { readonly target: string | null }) {
  const now = useServerNow();
  if (target === null) {
    return (
      <span
        className="font-sans text-2xl font-extrabold tracking-wide text-ink tabular-nums"
        id="schedules-next-trigger"
      >
        NO UPCOMING
      </span>
    );
  }
  const cd = formatCountdown(target, now);
  return (
    <span
      className={cn(
        cd.cssClass,
        'font-sans text-2xl font-extrabold tracking-wide text-ink tabular-nums',
      )}
      id="schedules-next-trigger"
    >
      <GlyphText icon={cd.icon} text={cd.text} />
    </span>
  );
});
