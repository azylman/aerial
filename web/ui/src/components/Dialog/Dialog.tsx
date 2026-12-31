import type { ComponentPropsWithRef } from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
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
  MODAL_HEADER_BASE_CLASSES,
  MODAL_POPUP_BASE_CLASSES,
  MODAL_TITLE_CLASSES,
} from '../../lib/styles/modalStyles';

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

const BACKDROP_CLASSES = cn(MODAL_BACKDROP_BASE_CLASSES, MODAL_BACKDROP_DIALOG_CLASSES);

const POPUP_CLASSES = cn(
  MODAL_POPUP_BASE_CLASSES,
  MODAL_CENTERED_POPUP_CLASSES,
  'rounded-dialog shadow-[var(--ae-glass-dialog-shadow)] data-[closed]:scale-95',
);

const POPUP_SIZE_CLASSES: Record<DialogSize, string> = {
  sm: 'w-[min(420px,calc(100vw-2rem))]',
  md: 'w-[min(520px,calc(100vw-2rem))]',
  lg: 'w-[min(760px,calc(100vw-2rem))]',
  fullscreen: 'h-[100dvh] max-h-[100dvh] w-screen max-w-none rounded-none border-0',
};

const POPUP_ANIMATED_CLASSES =
  'border-[var(--ae-glass-dialog-border)] bg-[image:var(--ae-glass-dialog-bg)] backdrop-blur-[26px] backdrop-saturate-[185%] backdrop-brightness-105 transition-[opacity,scale] duration-250 ease-[var(--ae-ease-spring)] data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const POPUP_INSTANT_CLASSES = 'border-border bg-surface transition-none';

const HEADER_CLASSES = cn(
  MODAL_HEADER_BASE_CLASSES,
  'sticky top-0 z-10 items-start border-[var(--ae-glass-dialog-border)] bg-transparent',
);

const CLOSE_ICON_CLASSES = cn(MODAL_CLOSE_ICON_BASE_CLASSES, 'rounded-full');

const CLOSE_TEXT_CLASSES = cn(MODAL_CLOSE_TEXT_BASE_CLASSES, 'rounded-full');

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
  const baseClasses = cn(BACKDROP_CLASSES, isAnimated ? MODAL_BACKDROP_ANIMATED_CLASSES : 'transition-none');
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
    <div className={cn(MODAL_BODY_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DialogFooter({ className, children, ...props }: DialogFooterProps) {
  return (
    <div className={cn(MODAL_FOOTER_CLASSES, className)} {...props}>
      {children}
    </div>
  );
}

function DialogTitle({ className, ...props }: DialogTitleProps) {
  return <BaseDialog.Title className={mergeClassName(MODAL_TITLE_CLASSES, className)} {...props} />;
}

function DialogDescription({ className, ...props }: DialogDescriptionProps) {
  return (
    <BaseDialog.Description
      className={mergeClassName(MODAL_DESCRIPTION_CLASSES, className)}
      {...props}
    />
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
