import type { ComponentPropsWithRef } from 'react';
import { AlertDialog as BaseAlertDialog } from '@base-ui/react/alert-dialog';
import { cn, mergeClassName } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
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
  MODAL_FOOTER_CLASSES,
  MODAL_GLASS_CARD_SURFACE_CLASSES,
  MODAL_HEADER_BASE_CLASSES,
  MODAL_POPUP_BASE_CLASSES,
  MODAL_TITLE_CLASSES,
} from '../../lib/styles/modalStyles';

export interface AlertDialogRootProps extends BaseAlertDialog.Root.Props {
  animated?: boolean;
}
export type AlertDialogTriggerProps = BaseAlertDialog.Trigger.Props;
export type AlertDialogPortalProps = BaseAlertDialog.Portal.Props;
export interface AlertDialogBackdropProps extends BaseAlertDialog.Backdrop.Props {
  animated?: boolean;
}
export interface AlertDialogPopupProps extends BaseAlertDialog.Popup.Props {
  animated?: boolean;
}
export type AlertDialogHeaderProps = ComponentPropsWithRef<'div'>;
export type AlertDialogBodyProps = ComponentPropsWithRef<'div'>;
export type AlertDialogFooterProps = ComponentPropsWithRef<'div'>;
export type AlertDialogTitleProps = BaseAlertDialog.Title.Props;
export type AlertDialogDescriptionProps = BaseAlertDialog.Description.Props;
export type AlertDialogCloseProps = BaseAlertDialog.Close.Props;

const BACKDROP_CLASSES = cn(MODAL_BACKDROP_BASE_CLASSES, MODAL_BACKDROP_DIALOG_CLASSES);

const POPUP_CLASSES = cn(
  MODAL_POPUP_BASE_CLASSES,
  MODAL_CENTERED_POPUP_CLASSES,
  MODAL_GLASS_CARD_SURFACE_CLASSES,
  'w-[min(460px,calc(100vw-2rem))] rounded-xl',
);

const POPUP_ANIMATED_CLASSES =
  'backdrop-blur-md transition-[opacity,scale] duration-200 ease-out data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const HEADER_CLASSES = cn(
  MODAL_HEADER_BASE_CLASSES,
  'sticky top-0 z-10 items-start border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] backdrop-blur-md',
);

const CLOSE_ICON_CLASSES = cn(MODAL_CLOSE_ICON_BASE_CLASSES, 'rounded-lg');

const CLOSE_TEXT_CLASSES = cn(MODAL_CLOSE_TEXT_BASE_CLASSES, 'rounded-lg');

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

function AlertDialogRoot({ animated = true, ...props }: AlertDialogRootProps) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <BaseAlertDialog.Root {...props} />
    </OverlayAnimatedProvider>
  );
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

function AlertDialogBackdrop({ animated, className, ...props }: AlertDialogBackdropProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(BACKDROP_CLASSES, isAnimated ? MODAL_BACKDROP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseAlertDialog.Backdrop
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function AlertDialogPopup({ animated, className, ...props }: AlertDialogPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(POPUP_CLASSES, isAnimated ? POPUP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseAlertDialog.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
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
      {isIconOnly ? <CloseIcon /> : children}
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
