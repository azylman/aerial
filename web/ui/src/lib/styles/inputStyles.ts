export const INPUT_SURFACE_CLASSES =
  'min-w-0 border border-border bg-surface text-ink hover:border-accent-border motion-reduce:transition-none';

export const INPUT_TRANSITION_CLASSES =
  'transition-[border-color,background-color,opacity] duration-150 ease-out';

export const INPUT_FOCUS_VISIBLE_CLASSES =
  'focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring';

export const INPUT_FOCUS_WITHIN_CLASSES =
  'focus-within:border-accent focus-within:ring-2 focus-within:ring-accent-ring';

export const INPUT_INVALID_CLASSES =
  'data-[invalid]:border-danger data-[invalid]:focus-visible:ring-danger-ring';

export const INPUT_GROUP_INVALID_CLASSES =
  'data-[invalid]:border-danger data-[invalid]:focus-within:ring-danger-ring';

export const INPUT_DISABLED_CLASSES = 'data-[disabled]:pointer-events-none data-[disabled]:opacity-50';

export const INPUT_NATIVE_DISABLED_CLASSES = 'disabled:pointer-events-none disabled:opacity-50';

export const INPUT_HEIGHT_SIZE_CLASSES = {
  sm: 'h-8 text-xs',
  md: 'h-9 text-sm',
} as const;

export const INPUT_SIZE_CLASSES = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
} as const;

export const INPUT_TOUCH_SIZE_CLASSES =
  'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]';

export const INPUT_INNER_CLASSES =
  'h-full min-w-0 bg-transparent text-ink placeholder:text-ink-muted outline-none disabled:pointer-events-none disabled:opacity-50';

export const INPUT_ICON_BUTTON_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center bg-transparent text-ink-muted transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated hover:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';
