export const POPUP_POSITIONER_CLASSES = 'z-[var(--ae-z-popover)] outline-none';

export const TOOLTIP_POSITIONER_CLASSES = 'z-[var(--ae-z-tooltip)] outline-none';

export const POPUP_SURFACE_CLASSES =
  'max-h-[var(--available-height)] rounded-lg border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-lg backdrop-blur-md outline-none';

export const POPUP_OPEN_CLOSED_CLASSES =
  'data-[open]:scale-100 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0';

export const POPUP_ANIMATED_CLASSES =
  'origin-[var(--transform-origin)] transition-[opacity,scale] ease-out data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const POPUP_ITEM_BASE_CLASSES =
  'relative flex cursor-pointer items-center rounded-md text-ink select-none outline-none data-[highlighted]:bg-accent-soft data-[highlighted]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const POPUP_LIST_ITEM_CLASSES =
  'justify-between gap-2 transition-colors data-[selected]:font-medium data-[selected]:text-accent data-[selected]:data-[highlighted]:text-ink motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const POPUP_LIST_ITEM_SIZE_CLASSES = {
  sm: 'px-2.5 py-1.5 text-xs',
  md: 'px-3 py-2 text-sm',
} as const;

export const POPUP_SEPARATOR_CLASSES = 'my-1 h-px w-full bg-border';

export const POPUP_GROUP_LABEL_BASE_CLASSES = 'py-1.5 text-xs font-semibold text-ink-muted';

export const POPUP_ITEM_INDICATOR_CLASSES = 'inline-flex shrink-0 items-center text-accent';
