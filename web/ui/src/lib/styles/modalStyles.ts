export const MODAL_BACKDROP_BASE_CLASSES =
  'fixed inset-0 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:opacity-0';

export const MODAL_BACKDROP_DIALOG_CLASSES =
  'z-[var(--ae-z-dialog)] bg-[var(--ae-backdrop)]';

export const MODAL_BACKDROP_DRAWER_CLASSES =
  'z-[var(--ae-z-drawer)] bg-[var(--ae-backdrop)]';

export const MODAL_BACKDROP_ANIMATED_CLASSES =
  'backdrop-blur-sm transition-opacity ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const MODAL_POPUP_BASE_CLASSES =
  'fixed flex flex-col border text-ink outline-none overscroll-contain data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:opacity-0';

export const MODAL_CENTERED_POPUP_CLASSES =
  'top-1/2 left-1/2 z-[var(--ae-z-dialog)] max-h-[85dvh] -translate-x-1/2 -translate-y-1/2 overflow-y-auto data-[open]:scale-100 data-[closed]:scale-95';

export const MODAL_GLASS_CARD_SURFACE_CLASSES =
  'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] shadow-lg';

export const MODAL_DIALOG_SURFACE_CLASSES =
  'border-[var(--ae-glass-dialog-border)] bg-[image:var(--ae-glass-dialog-bg)] shadow-lg backdrop-blur-md';

export const MODAL_HEADER_BASE_CLASSES =
  'flex shrink-0 justify-between gap-4 border-b px-5 py-4';

export const MODAL_STICKY_HEADER_CLASSES =
  'sticky top-0 z-[var(--ae-z-sticky)] items-start border-[var(--ae-glass-dialog-border)] bg-[var(--ae-glass-card)] backdrop-blur-md';

export const MODAL_BODY_CLASSES =
  'min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 text-sm leading-6 text-ink';

export const MODAL_FOOTER_CLASSES =
  'flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-[var(--ae-glass-dialog-border)] bg-transparent px-5 py-3.5';

export const MODAL_TITLE_CLASSES = 'text-base font-semibold leading-6 text-ink';

export const MODAL_DESCRIPTION_CLASSES = 'text-sm leading-5 text-ink-muted';

export const MODAL_CLOSE_ICON_BASE_CLASSES =
  'inline-flex size-8 shrink-0 cursor-pointer items-center justify-center border border-transparent bg-transparent text-ink-muted transition-[background-color,color] ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export const MODAL_CLOSE_TEXT_BASE_CLASSES =
  'inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 border border-border bg-surface-elevated px-4 text-sm font-medium text-ink transition-[background-color,border-color,opacity] ease-out hover:border-accent-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';
