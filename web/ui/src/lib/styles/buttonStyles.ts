export const CONTROL_INTERACTIVE_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const CONTROL_SPRING_TRANSITION_CLASSES =
  'transition-[background-color,border-color,box-shadow,color,opacity,scale] ease-spring motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const CONTROL_FOCUS_RING_CLASSES =
  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas';

export const CONTROL_TOOLBAR_FOCUS_RING_CLASSES =
  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface';

export const CONTROL_SPECULAR_CLASS = 'ae-glass-specular';

export const CONTROL_SECONDARY_SURFACE_CLASSES =
  'border-[var(--ae-control-secondary-border)] bg-[var(--ae-control-secondary-bg)] text-ink shadow-sm backdrop-blur-sm hover:border-[var(--ae-control-secondary-border-hover)] hover:bg-[var(--ae-control-secondary-bg-hover)] active:opacity-90 data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100 [[data-motion=reduced]_&]:hover:scale-100 [[data-motion=reduced]_&]:active:scale-100';

export const CONTROL_GHOST_CLASSES =
  'border-transparent bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink active:opacity-90';

export const CONTROL_SEGMENT_PRESSED_CLASSES =
  'data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-sm';

export const CONTROL_TRACK_SURFACE_CLASSES =
  'gap-0.5 border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-1 backdrop-blur-sm';

export const CONTROL_TOUCH_MANIPULATION_CLASSES =
  'touch-manipulation [-webkit-tap-highlight-color:transparent]';

export const CONTROL_TOUCH_TARGET_BASE_CLASSES =
  "relative touch-manipulation [-webkit-tap-highlight-color:transparent] after:absolute after:content-['']";

export const CONTROL_TOUCH_TARGET_CENTERED_CLASSES =
  "relative overflow-visible touch-manipulation [-webkit-tap-highlight-color:transparent] after:absolute after:top-1/2 after:left-1/2 after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2 after:content-['']";
