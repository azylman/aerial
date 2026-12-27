import type { ComponentPropsWithRef } from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import { cn } from '../../lib/cn';

export type DialogRootProps = BaseDialog.Root.Props;
export type DialogTriggerProps = BaseDialog.Trigger.Props;
export type DialogPortalProps = BaseDialog.Portal.Props;
export type DialogBackdropProps = BaseDialog.Backdrop.Props;
export type DialogPopupProps = BaseDialog.Popup.Props;
export type DialogHeaderProps = ComponentPropsWithRef<'div'>;
export type DialogTitleProps = BaseDialog.Title.Props;
export type DialogDescriptionProps = BaseDialog.Description.Props;
export type DialogCloseProps = BaseDialog.Close.Props;

const BACKDROP_CLASSES =
  'fixed inset-0 z-40 bg-[rgb(var(--ae-canvas-rgb)/0.65)] backdrop-blur-sm transition-opacity duration-200 ease-out data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:opacity-0 motion-reduce:transition-none';

const POPUP_CLASSES =
  'fixed top-1/2 left-1/2 z-50 flex max-h-[85vh] w-[min(520px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-xl border border-[var(--ae-glass-hairline)] bg-surface text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] outline-none overscroll-contain transition-[opacity,transform] duration-200 ease-out data-[open]:scale-100 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0 motion-reduce:transition-none';

const HEADER_CLASSES =
  'flex shrink-0 items-start justify-between gap-4 border-b border-border px-5 py-4';

const TITLE_CLASSES = 'text-base font-semibold leading-6 text-ink';

const DESCRIPTION_CLASSES = 'text-sm leading-5 text-ink-muted';

const CLOSE_ICON_CLASSES =
  'inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CLOSE_TEXT_CLASSES =
  'inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-lg border border-border bg-surface-elevated px-4 text-sm font-medium text-ink transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent/50 hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CLOSE_ICON = (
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

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function DialogRoot(props: DialogRootProps) {
  return <BaseDialog.Root {...props} />;
}

function DialogTrigger(props: DialogTriggerProps) {
  return <BaseDialog.Trigger {...props} />;
}

function DialogPortal(props: DialogPortalProps) {
  return <BaseDialog.Portal {...props} />;
}

function DialogBackdrop({ className, ...props }: DialogBackdropProps) {
  return <BaseDialog.Backdrop className={mergeClassName(BACKDROP_CLASSES, className)} {...props} />;
}

function DialogPopup({ className, ...props }: DialogPopupProps) {
  return <BaseDialog.Popup className={mergeClassName(POPUP_CLASSES, className)} {...props} />;
}

function DialogHeader({ className, children, ...props }: DialogHeaderProps) {
  return (
    <div className={cn(HEADER_CLASSES, className)} {...props}>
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

function DialogClose({ className, children, 'aria-label': ariaLabel, ...props }: DialogCloseProps) {
  const isIconOnly = children === undefined;
  const baseClasses = isIconOnly ? CLOSE_ICON_CLASSES : CLOSE_TEXT_CLASSES;
  return (
    <BaseDialog.Close
      aria-label={ariaLabel ?? (isIconOnly ? 'Close dialog' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? CLOSE_ICON : children}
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
  Title: DialogTitle,
  Description: DialogDescription,
  Close: DialogClose,
};
