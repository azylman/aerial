import type { ComponentPropsWithRef } from 'react';
import { AlertDialog as BaseAlertDialog } from '@base-ui/react/alert-dialog';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  MODAL_BACKDROP_ANIMATED_CLASSES,
  MODAL_BACKDROP_BASE_CLASSES,
  MODAL_BACKDROP_DIALOG_CLASSES,
  MODAL_BODY_CLASSES,
  MODAL_CENTERED_POPUP_CLASSES,
  MODAL_CLOSE_ICON_BASE_CLASSES,
  MODAL_CLOSE_TEXT_BASE_CLASSES,
  MODAL_DESCRIPTION_CLASSES,
  MODAL_DIALOG_SURFACE_CLASSES,
  MODAL_FOOTER_CLASSES,
  MODAL_HEADER_BASE_CLASSES,
  MODAL_POPUP_BASE_CLASSES,
  MODAL_TITLE_CLASSES,
} from '../../lib/styles/modalStyles';
import { Icon } from '../Icon/Icon';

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

const BACKDROP_CLASSES = cn(
  MODAL_BACKDROP_BASE_CLASSES,
  MODAL_BACKDROP_DIALOG_CLASSES,
  MODAL_BACKDROP_ANIMATED_CLASSES,
  '[[data-motion=reduced]_&]:transition-none',
);

const POPUP_CLASSES = cn(
  MODAL_POPUP_BASE_CLASSES,
  MODAL_CENTERED_POPUP_CLASSES,
  MODAL_DIALOG_SURFACE_CLASSES,
  'w-[min(460px,calc(100vw-2rem))] rounded-lg transition-[opacity,scale] ease-spring data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[closed]:scale-95 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
);

const HEADER_CLASSES = cn(
  MODAL_HEADER_BASE_CLASSES,
  'sticky top-0 z-[var(--ae-z-sticky)] items-start border-[var(--ae-glass-dialog-border)] bg-transparent',
);

const CLOSE_ICON_CLASSES = cn(
  MODAL_CLOSE_ICON_BASE_CLASSES,
  "rounded-full pointer-coarse:relative pointer-coarse:overflow-visible pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-[''] [[data-motion=reduced]_&]:transition-none",
);

const CLOSE_TEXT_CLASSES = cn(
  MODAL_CLOSE_TEXT_BASE_CLASSES,
  'rounded-full pointer-coarse:min-h-11 [[data-motion=reduced]_&]:transition-none',
);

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
    <div className={cn(MODAL_BODY_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function AlertDialogFooter({ className, children, ...props }: AlertDialogFooterProps) {
  return (
    <div className={cn(MODAL_FOOTER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function AlertDialogTitle({ className, ...props }: AlertDialogTitleProps) {
  return (
    <BaseAlertDialog.Title className={mergeClassName(MODAL_TITLE_CLASSES, className)} {...props} />
  );
}

function AlertDialogDescription({ className, ...props }: AlertDialogDescriptionProps) {
  return (
    <BaseAlertDialog.Description
      className={mergeClassName(MODAL_DESCRIPTION_CLASSES, className)}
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
      {isIconOnly ? <Icon name="x" size={16} /> : children}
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
