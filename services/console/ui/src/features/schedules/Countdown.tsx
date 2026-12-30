import { Badge, type BadgeTone, cn } from '@aerial/ui';
import { memo } from 'react';
import { GlyphText } from '../../components/Glyph';
import { formatCountdown } from '../../lib/formatters';
import { useServerNow } from './clock';

const DEFAULT_COUNTDOWN_STYLE = {
  tone: 'accent' as BadgeTone,
  extra: 'border-[rgb(var(--ae-accent-rgb)/0.25)] bg-[rgb(var(--ae-accent-rgb)/0.1)]',
};

const COUNTDOWN_STYLE: Readonly<Record<string, { readonly tone: BadgeTone; readonly extra: string }>> = {
  'countdown-urgent': { tone: 'warn', extra: 'border-[var(--accent-amber)] bg-[rgb(var(--ae-warn-rgb)/0.15)]' },
  'countdown-triggering': { tone: 'accent', extra: 'border-[var(--accent-primary)] bg-[rgb(var(--ae-accent-rgb)/0.18)]' },
  'countdown-overdue': {
    tone: 'neutral',
    extra: 'border-dashed border-[var(--ae-glass-hairline)] bg-surface-elevated text-[var(--text-dim)]',
  },
};

/**
 * Live countdown badge on a schedule card (startSchedulesTicker's per-card writer). It is the only
 * part of a card on the 1s clock, so a tick re-renders this span and never the card.
 */
export const CountdownBadge = memo(function CountdownBadge({ target }: { readonly target: string }) {
  const cd = formatCountdown(target, useServerNow());
  const style = COUNTDOWN_STYLE[cd.cssClass] ?? DEFAULT_COUNTDOWN_STYLE;
  return (
    <Badge
      tone={style.tone}
      size="sm"
      className={cn(
        'schedule-countdown-badge',
        cd.cssClass,
        'rounded-[6px] px-2 py-[3px] font-[family-name:var(--font-mono)] text-[0.72rem] font-bold leading-normal tracking-[0.5px] transition-[background-color,border-color,color] duration-300 ease-out tabular-nums motion-reduce:transition-none',
        style.extra,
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
        className="value font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums"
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
        'value',
        cd.cssClass,
        'font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums',
      )}
      id="schedules-next-trigger"
    >
      <GlyphText icon={cd.icon} text={cd.text} />
    </span>
  );
});
