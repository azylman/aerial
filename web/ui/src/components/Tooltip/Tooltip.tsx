import { Tooltip as BaseTooltip } from '@base-ui/react/tooltip';
import { cn } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';

export type TooltipProviderProps = BaseTooltip.Provider.Props;
export type TooltipRootProps = BaseTooltip.Root.Props;
export type TooltipTriggerProps = BaseTooltip.Trigger.Props;
export type TooltipPortalProps = BaseTooltip.Portal.Props;
export type TooltipPositionerProps = BaseTooltip.Positioner.Props;
export type TooltipPopupProps = BaseTooltip.Popup.Props;

const POPUP_CLASSES =
  'max-w-xs rounded-lg border border-border bg-surface-elevated px-2.5 py-1.5 text-xs font-medium leading-4 text-ink shadow-[var(--ae-glass-shadow-sm)] outline-none transition-[opacity,scale] duration-150 ease-out data-[open]:scale-100 data-[open]:opacity-100 data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0 motion-reduce:transition-none';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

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
      className={mergeClassName('z-50 outline-none', className)}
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
