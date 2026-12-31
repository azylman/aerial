import { Popover as BasePopover } from '@base-ui/react/popover';
import { cn, mergeClassName } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  MODAL_CLOSE_ICON_BASE_CLASSES,
  MODAL_CLOSE_TEXT_BASE_CLASSES,
  MODAL_DESCRIPTION_CLASSES,
  MODAL_TITLE_CLASSES,
} from '../../lib/styles/modalStyles';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_POSITIONER_CLASSES,
  POPUP_SURFACE_CLASSES,
} from '../../lib/styles/popupStyles';

export interface PopoverRootProps extends BasePopover.Root.Props {
  animated?: boolean;
}
export type PopoverTriggerProps = BasePopover.Trigger.Props;
export type PopoverPortalProps = BasePopover.Portal.Props;
export type PopoverPositionerProps = BasePopover.Positioner.Props;
export interface PopoverPopupProps extends BasePopover.Popup.Props {
  animated?: boolean;
}
export type PopoverTitleProps = BasePopover.Title.Props;
export type PopoverDescriptionProps = BasePopover.Description.Props;
export type PopoverCloseProps = BasePopover.Close.Props;
export type PopoverArrowProps = BasePopover.Arrow.Props;

// The popup itself scrolls (height limit includes padding/border, caller layout classes apply
// to the content parent). Scrolling clips the arrow, so pass `max-h-none overflow-visible`
// via className when using Popover.Arrow with short content.
const POPUP_CLASSES = cn(POPUP_SURFACE_CLASSES, 'overflow-y-auto overscroll-contain');

const ARROW_CLASSES =
  'flex size-4 items-center justify-center text-surface data-[side=top]:-bottom-[11px] data-[side=bottom]:-top-[11px] data-[side=bottom]:rotate-180 data-[side=left]:-right-[11px] data-[side=left]:-rotate-90 data-[side=right]:-left-[11px] data-[side=right]:rotate-90';

function ArrowIcon() {
  return (
    <svg aria-hidden="true" width="16" height="8" viewBox="0 0 16 8" fill="none">
      <path d="M0 0 L8 8 L16 0 Z" fill="currentColor" />
      <path d="M0 0 L8 8 L16 0" stroke="var(--ae-glass-hairline)" strokeWidth="1" />
    </svg>
  );
}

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

function PopoverRoot({ animated = true, ...props }: PopoverRootProps) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <BasePopover.Root {...props} />
    </OverlayAnimatedProvider>
  );
}

function PopoverTrigger(props: PopoverTriggerProps) {
  return <BasePopover.Trigger {...props} />;
}

function PopoverPortal({ container, ...props }: PopoverPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BasePopover.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function PopoverPositioner({ className, sideOffset = 8, ...props }: PopoverPositionerProps) {
  return (
    <BasePopover.Positioner
      sideOffset={sideOffset}
      className={mergeClassName(POPUP_POSITIONER_CLASSES, className)}
      {...props}
    />
  );
}

function PopoverPopup({ animated, className, ...props }: PopoverPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(POPUP_CLASSES, isAnimated ? POPUP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BasePopover.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function PopoverTitle({ className, ...props }: PopoverTitleProps) {
  return <BasePopover.Title className={mergeClassName(MODAL_TITLE_CLASSES, className)} {...props} />;
}

function PopoverDescription({ className, ...props }: PopoverDescriptionProps) {
  return (
    <BasePopover.Description
      className={mergeClassName(MODAL_DESCRIPTION_CLASSES, className)}
      {...props}
    />
  );
}

function PopoverClose({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: PopoverCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? CLOSE_ICON_CLASSES
    : render !== undefined
      ? ''
      : CLOSE_TEXT_CLASSES;
  return (
    <BasePopover.Close
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close popover' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? <CloseIcon /> : children}
    </BasePopover.Close>
  );
}

function PopoverArrow({ className, children, ...props }: PopoverArrowProps) {
  return (
    <BasePopover.Arrow className={mergeClassName(ARROW_CLASSES, className)} {...props}>
      {children ?? <ArrowIcon />}
    </BasePopover.Arrow>
  );
}

export const Popover = {
  Root: PopoverRoot,
  Trigger: PopoverTrigger,
  Portal: PopoverPortal,
  Positioner: PopoverPositioner,
  Popup: PopoverPopup,
  Title: PopoverTitle,
  Description: PopoverDescription,
  Close: PopoverClose,
  Arrow: PopoverArrow,
};
