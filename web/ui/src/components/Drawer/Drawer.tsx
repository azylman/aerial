import type { ComponentPropsWithRef } from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import { cn } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';

export type DrawerSide = 'right' | 'left' | 'bottom';
export type DrawerSize = 'sm' | 'md';

export interface DrawerRootProps extends BaseDialog.Root.Props {
  animated?: boolean;
}
export type DrawerTriggerProps = BaseDialog.Trigger.Props;
export type DrawerPortalProps = BaseDialog.Portal.Props;
export interface DrawerBackdropProps extends BaseDialog.Backdrop.Props {
  animated?: boolean;
}
export interface DrawerPopupProps extends BaseDialog.Popup.Props {
  side?: DrawerSide;
  size?: DrawerSize;
  animated?: boolean;
  showHandle?: boolean;
}
export type DrawerHeaderProps = ComponentPropsWithRef<'div'>;
export type DrawerTitleProps = BaseDialog.Title.Props;
export type DrawerBodyProps = ComponentPropsWithRef<'div'>;
export type DrawerCloseProps = BaseDialog.Close.Props;

const BACKDROP_CLASSES =
  'fixed inset-0 z-[var(--ae-z-drawer)] bg-[rgb(var(--ae-canvas-rgb)/0.6)] data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:opacity-0';

const BACKDROP_ANIMATED_CLASSES =
  'backdrop-blur-sm transition-opacity duration-200 ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const POPUP_BASE_CLASSES =
  'fixed z-[var(--ae-z-drawer)] flex flex-col border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] outline-none overscroll-contain data-[open]:opacity-100 data-[open]:visible data-[open]:translate-x-0 data-[open]:translate-y-0 data-[closed]:pointer-events-none data-[closed]:opacity-0 data-[closed]:invisible';

const POPUP_BASE_ANIMATED_CLASSES =
  'backdrop-blur-md transition-[translate,opacity,visibility] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const POPUP_SIDE_CLASSES: Record<DrawerSide, string> = {
  right: 'inset-y-0 right-0 left-auto h-full rounded-l-xl border-r-0 data-[closed]:translate-x-full',
  left: 'inset-y-0 left-0 right-auto h-full rounded-r-xl border-l-0 data-[closed]:-translate-x-full',
  bottom: 'inset-x-0 bottom-0 top-auto w-full rounded-t-2xl border-b-0 data-[closed]:translate-y-full',
};

const POPUP_SIDE_ANIMATED_CLASSES: Record<DrawerSide, string> = {
  right: 'data-[starting-style]:translate-x-full data-[ending-style]:translate-x-full',
  left: 'data-[starting-style]:-translate-x-full data-[ending-style]:-translate-x-full',
  bottom: 'data-[starting-style]:translate-y-full data-[ending-style]:translate-y-full',
};

const POPUP_SIZE_CLASSES: Record<DrawerSide, Record<DrawerSize, string>> = {
  right: {
    sm: 'w-[min(420px,92vw)]',
    md: 'w-[min(640px,92vw)]',
  },
  left: {
    sm: 'w-[min(420px,92vw)]',
    md: 'w-[min(640px,92vw)]',
  },
  bottom: {
    sm: 'max-h-[50vh]',
    md: 'max-h-[82vh]',
  },
};

const HANDLE_CLASSES = 'mx-auto mt-2.5 mb-1 h-1 w-9 shrink-0 rounded-full bg-border';

const HEADER_CLASSES =
  'flex shrink-0 items-center justify-between gap-4 border-b border-[var(--ae-glass-hairline)] px-5 py-4';

const TITLE_CLASSES = 'min-w-0 truncate text-base font-semibold leading-6 text-ink';

const BODY_CLASSES =
  'min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 text-sm leading-6 text-ink';

const CLOSE_ICON_CLASSES =
  'inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CLOSE_TEXT_CLASSES =
  'inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-lg border border-border bg-surface-elevated px-4 text-sm font-medium text-ink transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

function CloseIcon() {
  return (
    <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
      <path
        d="m18 6-12 12M6 6l12 12"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function DrawerRoot({ animated = true, ...props }: DrawerRootProps) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <BaseDialog.Root {...props} />
    </OverlayAnimatedProvider>
  );
}

function DrawerTrigger(props: DrawerTriggerProps) {
  return <BaseDialog.Trigger {...props} />;
}

function DrawerPortal({ container, ...props }: DrawerPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseDialog.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function DrawerBackdrop({ animated, className, ...props }: DrawerBackdropProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(BACKDROP_CLASSES, isAnimated ? BACKDROP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseDialog.Backdrop
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function DrawerPopup({
  side = 'right',
  size = 'md',
  animated,
  showHandle = false,
  className,
  children,
  ...props
}: DrawerPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const renderHandle = showHandle && side === 'bottom';
  const baseClasses = cn(
    POPUP_BASE_CLASSES,
    isAnimated ? POPUP_BASE_ANIMATED_CLASSES : 'transition-none',
    POPUP_SIDE_CLASSES[side],
    isAnimated && POPUP_SIDE_ANIMATED_CLASSES[side],
    POPUP_SIZE_CLASSES[side][size],
  );
  return (
    <BaseDialog.Popup
      data-side={side}
      data-size={size}
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      data-show-handle={renderHandle ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {renderHandle ? (
        <div aria-hidden="true" data-slot="drawer-handle" className={HANDLE_CLASSES} />
      ) : null}
      {children}
    </BaseDialog.Popup>
  );
}

function DrawerHeader({ className, children, ...props }: DrawerHeaderProps) {
  return (
    <div className={cn(HEADER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DrawerTitle({ className, ...props }: DrawerTitleProps) {
  return <BaseDialog.Title className={mergeClassName(TITLE_CLASSES, className)} {...props} />;
}

function DrawerBody({ className, children, ...props }: DrawerBodyProps) {
  return (
    <div className={cn(BODY_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DrawerClose({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: DrawerCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? CLOSE_ICON_CLASSES
    : render !== undefined
      ? ''
      : CLOSE_TEXT_CLASSES;
  return (
    <BaseDialog.Close
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close drawer' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? <CloseIcon /> : children}
    </BaseDialog.Close>
  );
}

export const Drawer = {
  Root: DrawerRoot,
  Trigger: DrawerTrigger,
  Portal: DrawerPortal,
  Backdrop: DrawerBackdrop,
  Popup: DrawerPopup,
  Header: DrawerHeader,
  Title: DrawerTitle,
  Body: DrawerBody,
  Close: DrawerClose,
};
