import type { ComponentPropsWithRef } from 'react';
import { AlertDialog as BaseAlertDialog } from '@base-ui/react/alert-dialog';
import { cn } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';

export type AlertDialogRootProps = BaseAlertDialog.Root.Props;
export type AlertDialogTriggerProps = BaseAlertDialog.Trigger.Props;
export type AlertDialogPortalProps = BaseAlertDialog.Portal.Props;
export type AlertDialogBackdropProps = BaseAlertDialog.Backdrop.Props;
export type AlertDialogPopupProps = BaseAlertDialog.Popup.Props;
export type AlertDialogHeaderProps = ComponentPropsWithRef<'div'>;
export type AlertDialogBodyProps = ComponentPropsWithRef<'div'>;
export type AlertDialogFooterProps = ComponentPropsWithRef<'div'>;
export type AlertDialogTitleProps = BaseAlertDialog.Title.Props;
export type AlertDialogDescriptionProps = BaseAlertDialog.Description.Props;
export type AlertDialogCloseProps = BaseAlertDialog.Close.Props;

const BACKDROP_CLASSES =
  'fixed inset-0 z-40 bg-[rgb(var(--ae-canvas-rgb)/0.65)] backdrop-blur-sm transition-opacity duration-200 ease-out data-[open]:opacity-100 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 data-[closed]:pointer-events-none data-[closed]:opacity-0 motion-reduce:transition-none';

const POPUP_CLASSES =
  'fixed top-1/2 left-1/2 z-50 flex max-h-[85vh] w-[min(460px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-y-auto rounded-xl border border-[var(--ae-glass-hairline)] bg-surface bg-[image:var(--ae-surface-sheen)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] outline-none overscroll-contain transition-[opacity,scale] duration-200 ease-out data-[open]:scale-100 data-[open]:opacity-100 data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0 motion-reduce:transition-none';

const HEADER_CLASSES =
  'sticky top-0 z-10 flex shrink-0 items-start justify-between gap-4 border-b border-border bg-surface px-5 py-4';

const BODY_CLASSES =
  'min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 text-sm leading-6 text-ink';

const FOOTER_CLASSES =
  'flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-border bg-surface px-5 py-3.5';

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

function AlertDialogRoot(props: AlertDialogRootProps) {
  return <BaseAlertDialog.Root {...props} />;
}

function AlertDialogTrigger(props: AlertDialogTriggerProps) {
  return <BaseAlertDialog.Trigger {...props} />;
}

function AlertDialogPortal({ container, ...props }: AlertDialogPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseAlertDialog.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function AlertDialogBackdrop({ className, ...props }: AlertDialogBackdropProps) {
  return (
    <BaseAlertDialog.Backdrop className={mergeClassName(BACKDROP_CLASSES, className)} {...props} />
  );
}

function AlertDialogPopup({ className, ...props }: AlertDialogPopupProps) {
  return (
    <BaseAlertDialog.Popup
      data-prevent-screen-swipe="true"
      className={mergeClassName(POPUP_CLASSES, className)}
      {...props}
    />
  );
}

function AlertDialogHeader({ className, children, ...props }: AlertDialogHeaderProps) {
  return (
    <div className={cn(HEADER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function AlertDialogBody({ className, children, ...props }: AlertDialogBodyProps) {
  return (
    <div className={cn(BODY_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function AlertDialogFooter({ className, children, ...props }: AlertDialogFooterProps) {
  return (
    <div className={cn(FOOTER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function AlertDialogTitle({ className, ...props }: AlertDialogTitleProps) {
  return <BaseAlertDialog.Title className={mergeClassName(TITLE_CLASSES, className)} {...props} />;
}

function AlertDialogDescription({ className, ...props }: AlertDialogDescriptionProps) {
  return (
    <BaseAlertDialog.Description
      className={mergeClassName(DESCRIPTION_CLASSES, className)}
      {...props}
    />
  );
}

function AlertDialogClose({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: AlertDialogCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? CLOSE_ICON_CLASSES
    : render !== undefined
      ? ''
      : CLOSE_TEXT_CLASSES;
  return (
    <BaseAlertDialog.Close
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close alert dialog' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? CLOSE_ICON : children}
    </BaseAlertDialog.Close>
  );
}

export const AlertDialog = {
  Root: AlertDialogRoot,
  Trigger: AlertDialogTrigger,
  Portal: AlertDialogPortal,
  Backdrop: AlertDialogBackdrop,
  Popup: AlertDialogPopup,
  Header: AlertDialogHeader,
  Body: AlertDialogBody,
  Footer: AlertDialogFooter,
  Title: AlertDialogTitle,
  Description: AlertDialogDescription,
  Close: AlertDialogClose,
};
