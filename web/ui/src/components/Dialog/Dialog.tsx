import type { ComponentPropsWithRef } from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import { cn } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';

export type DialogSize = 'sm' | 'md' | 'lg' | 'fullscreen';

export interface DialogRootProps extends BaseDialog.Root.Props {
  animated?: boolean;
}
export type DialogTriggerProps = BaseDialog.Trigger.Props;
export type DialogPortalProps = BaseDialog.Portal.Props;
export interface DialogBackdropProps extends BaseDialog.Backdrop.Props {
  animated?: boolean;
}
export interface DialogPopupProps extends BaseDialog.Popup.Props {
  animated?: boolean;
  size?: DialogSize;
  flush?: boolean;
}
export type DialogHeaderProps = ComponentPropsWithRef<'div'>;
export type DialogBodyProps = ComponentPropsWithRef<'div'>;
export type DialogFooterProps = ComponentPropsWithRef<'div'>;
export type DialogTitleProps = BaseDialog.Title.Props;
export type DialogDescriptionProps = BaseDialog.Description.Props;
export type DialogCloseProps = BaseDialog.Close.Props;

const BACKDROP_CLASSES =
  'fixed inset-0 z-[var(--ae-z-dialog)] bg-[rgb(var(--ae-canvas-rgb)/0.65)] data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:opacity-0';

const BACKDROP_ANIMATED_CLASSES =
  'backdrop-blur-sm transition-opacity duration-200 ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const POPUP_CLASSES =
  'fixed top-1/2 left-1/2 z-[var(--ae-z-dialog)] flex max-h-[85vh] -translate-x-1/2 -translate-y-1/2 flex-col overflow-y-auto rounded-dialog border text-ink shadow-[var(--ae-glass-dialog-shadow)] outline-none overscroll-contain data-[open]:scale-100 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0';

const POPUP_SIZE_CLASSES: Record<DialogSize, string> = {
  sm: 'w-[min(420px,calc(100vw-2rem))]',
  md: 'w-[min(520px,calc(100vw-2rem))]',
  lg: 'w-[min(760px,calc(100vw-2rem))]',
  fullscreen: 'h-[100dvh] max-h-[100dvh] w-screen max-w-none rounded-none border-0',
};

const POPUP_ANIMATED_CLASSES =
  'border-[var(--ae-glass-dialog-border)] bg-[image:var(--ae-glass-dialog-bg)] backdrop-blur-[26px] backdrop-saturate-[185%] backdrop-brightness-105 transition-[opacity,scale] duration-250 ease-[var(--ae-ease-spring)] data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const POPUP_INSTANT_CLASSES = 'border-border bg-surface transition-none';

const HEADER_CLASSES =
  'sticky top-0 z-10 flex shrink-0 items-start justify-between gap-4 border-b border-[var(--ae-glass-dialog-border)] bg-transparent px-5 py-4';

const BODY_CLASSES =
  'min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 text-sm leading-6 text-ink';

const FOOTER_CLASSES =
  'flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-border bg-surface px-5 py-3.5';

const TITLE_CLASSES = 'text-base font-semibold leading-6 text-ink';

const DESCRIPTION_CLASSES = 'text-sm leading-5 text-ink-muted';

const CLOSE_ICON_CLASSES =
  'inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full border border-transparent bg-transparent text-ink-muted transition-[background-color,color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CLOSE_TEXT_CLASSES =
  'inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full border border-border bg-surface-elevated px-4 text-sm font-medium text-ink transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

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

function DialogRoot({ animated = true, ...props }: DialogRootProps) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <BaseDialog.Root {...props} />
    </OverlayAnimatedProvider>
  );
}

function DialogTrigger(props: DialogTriggerProps) {
  return <BaseDialog.Trigger {...props} />;
}

function DialogPortal({ container, ...props }: DialogPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseDialog.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function DialogBackdrop({ animated, className, ...props }: DialogBackdropProps) {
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

function DialogPopup({
  animated,
  size = 'md',
  flush = false,
  className,
  ...props
}: DialogPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(
    POPUP_CLASSES,
    POPUP_SIZE_CLASSES[size],
    flush && 'overflow-hidden p-0',
    isAnimated ? POPUP_ANIMATED_CLASSES : POPUP_INSTANT_CLASSES,
  );
  return (
    <BaseDialog.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      data-size={size}
      data-flush={flush ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function DialogHeader({ className, children, ...props }: DialogHeaderProps) {
  return (
    <div className={cn(HEADER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DialogBody({ className, children, ...props }: DialogBodyProps) {
  return (
    <div className={cn(BODY_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DialogFooter({ className, children, ...props }: DialogFooterProps) {
  return (
    <div className={cn(FOOTER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DialogTitle({ className, ...props }: DialogTitleProps) {
  return <BaseDialog.Title className={mergeClassName(TITLE_CLASSES, className)} {...props} />;
}

function DialogDescription({ className, ...props }: DialogDescriptionProps) {
  return (
    <BaseDialog.Description className={mergeClassName(DESCRIPTION_CLASSES, className)} {...props} />
  );
}

function DialogClose({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: DialogCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? CLOSE_ICON_CLASSES
    : render !== undefined
      ? ''
      : CLOSE_TEXT_CLASSES;
  return (
    <BaseDialog.Close
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close dialog' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? <CloseIcon /> : children}
    </BaseDialog.Close>
  );
}

export const Dialog = {
  Root: DialogRoot,
  Trigger: DialogTrigger,
  Portal: DialogPortal,
  Backdrop: DialogBackdrop,
  Popup: DialogPopup,
  Header: DialogHeader,
  Body: DialogBody,
  Footer: DialogFooter,
  Title: DialogTitle,
  Description: DialogDescription,
  Close: DialogClose,
};
