export type BarTone = 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type BarSize = 'xs' | 'sm' | 'md';

export const BAR_ROOT_BASE_CLASSES = 'flex w-full min-w-0 flex-col';

export const BAR_ROOT_STACK_CLASSES = 'flex w-full min-w-0 flex-col gap-1.5';

export const BAR_LABEL_BASE_CLASSES = 'font-medium text-ink';

export const BAR_VALUE_BASE_CLASSES = 'tabular-nums text-ink-muted';

export const BAR_TEXT_SIZE_CLASSES: Record<BarSize, string> = {
  xs: 'text-[11px]',
  sm: 'text-xs',
  md: 'text-sm',
};

export const BAR_TRACK_BASE_CLASSES = 'relative w-full rounded-full';

export const BAR_TRACK_WELL_CLASSES =
  'border border-[var(--ae-control-well-border)] bg-[var(--ae-control-well-bg)] shadow-[var(--ae-control-well-shadow)]';

export const BAR_TRACK_SIZE_CLASSES: Record<BarSize, string> = {
  xs: 'h-1',
  sm: 'h-1.5',
  md: 'h-2.5',
};

export const BAR_INDICATOR_SHEEN_CLASSES = 'rounded-full bg-[image:var(--ae-control-fill-sheen)]';

export const BAR_INDICATOR_TRANSITION_CLASSES =
  'transition-[width,background-color] duration-200 ease-out motion-reduce:transition-none';

export const BAR_TONE_BG_CLASSES: Record<BarTone, string> = {
  accent: 'bg-accent',
  ok: 'bg-ok',
  info: 'bg-info',
  warn: 'bg-warn',
  danger: 'bg-danger',
};

export const BAR_TONE_GLOW_CLASSES: Record<BarSize, Record<BarTone, string>> = {
  md: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-alpha))]',
  },
  sm: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
  },
  xs: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
  },
};

export const BAR_HALO_TONE_CLASSES: Record<BarSize, Record<BarTone, string>> = {
  md: {
    accent: 'shadow-[0_0_18px_2px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    ok: 'shadow-[0_0_18px_2px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    info: 'shadow-[0_0_18px_2px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    warn: 'shadow-[0_0_18px_2px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    danger: 'shadow-[0_0_18px_2px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-alpha))]',
  },
  sm: {
    accent: 'shadow-[0_0_12px_1px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    ok: 'shadow-[0_0_12px_1px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    info: 'shadow-[0_0_12px_1px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    warn: 'shadow-[0_0_12px_1px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    danger: 'shadow-[0_0_12px_1px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
  },
  xs: {
    accent: 'shadow-[0_0_8px_1px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    ok: 'shadow-[0_0_8px_1px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    info: 'shadow-[0_0_8px_1px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    warn: 'shadow-[0_0_8px_1px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    danger: 'shadow-[0_0_8px_1px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
  },
};
