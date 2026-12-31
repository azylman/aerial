import { Tooltip as BaseTooltip } from '@base-ui/react/tooltip';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  TOOLTIP_POSITIONER_CLASSES,
} from '../../lib/styles/popupStyles';

export type TooltipProviderProps = BaseTooltip.Provider.Props;
export type TooltipRootProps = BaseTooltip.Root.Props;
export type TooltipTriggerProps = BaseTooltip.Trigger.Props;
export type TooltipPortalProps = BaseTooltip.Portal.Props;
export type TooltipPositionerProps = BaseTooltip.Positioner.Props;
export type TooltipPopupProps = BaseTooltip.Popup.Props;

const POPUP_CLASSES = cn(
  POPUP_OPEN_CLOSED_CLASSES,
  POPUP_ANIMATED_CLASSES,
  'max-w-xs rounded-lg border border-border bg-surface-elevated px-2.5 py-1.5 text-xs font-medium leading-4 text-ink shadow-[var(--ae-glass-shadow-sm)] outline-none',
);

function TooltipProvider(props: TooltipProviderProps) {
  return <BaseTooltip.Provider {...props} />;
}

function TooltipRoot(props: TooltipRootProps) {
  return <BaseTooltip.Root {...props} />;
}

function TooltipTrigger(props: TooltipTriggerProps) {
  return <BaseTooltip.Trigger {...props} />;
}

function TooltipPortal({ container, ...props }: TooltipPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseTooltip.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function TooltipPositioner({ sideOffset = 6, className, ...props }: TooltipPositionerProps) {
  return (
    <BaseTooltip.Positioner
      sideOffset={sideOffset}
      className={mergeClassName(TOOLTIP_POSITIONER_CLASSES, className)}
      {...props}
    />
  );
}

function TooltipPopup({ className, ...props }: TooltipPopupProps) {
  return <BaseTooltip.Popup className={mergeClassName(POPUP_CLASSES, className)} {...props} />;
}

export const Tooltip = {
  Provider: TooltipProvider,
  Root: TooltipRoot,
  Trigger: TooltipTrigger,
  Portal: TooltipPortal,
  Positioner: TooltipPositioner,
  Popup: TooltipPopup,
};
