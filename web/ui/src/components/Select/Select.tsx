import { createContext, useContext } from 'react';
import { Select as BaseSelect } from '@base-ui/react/select';
import { cn } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';

export type SelectSize = 'sm' | 'md' | 'touch';

const SelectSizeContext = createContext<SelectSize>('md');

export interface SelectRootProps<
  Value = unknown,
  Multiple extends boolean | undefined = false,
> extends BaseSelect.Root.Props<Value, Multiple> {
  size?: SelectSize;
  animated?: boolean;
}
export interface SelectTriggerProps extends BaseSelect.Trigger.Props {
  size?: SelectSize;
}
export type SelectValueProps = BaseSelect.Value.Props;
export type SelectPortalProps = BaseSelect.Portal.Props;
export type SelectPositionerProps = BaseSelect.Positioner.Props;
export interface SelectPopupProps extends BaseSelect.Popup.Props {
  animated?: boolean;
}
export interface SelectItemProps extends BaseSelect.Item.Props {
  size?: SelectSize;
}

const TRIGGER_BASE_CLASSES =
  'inline-flex w-full min-w-[8rem] cursor-pointer items-center justify-between gap-2 rounded-lg border border-border bg-surface text-ink select-none transition-[background-color,border-color,color,opacity] duration-150 ease-out hover:border-accent-border hover:bg-surface-elevated focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[open]:border-accent data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TRIGGER_SIZE_CLASSES: Record<SelectSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
  touch: 'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const POPUP_CLASSES =
  'max-h-[var(--available-height)] min-w-[var(--anchor-width)] overflow-y-auto rounded-xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-1 text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] backdrop-blur-md outline-none overscroll-contain data-[open]:scale-100 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0';

const POPUP_ANIMATED_CLASSES =
  'transition-[opacity,scale] duration-150 ease-out data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const ITEM_BASE_CLASSES =
  'relative flex cursor-pointer items-center justify-between gap-2 rounded-lg text-ink select-none outline-none transition-colors duration-100 data-[highlighted]:bg-accent-soft data-[highlighted]:text-ink data-[selected]:font-medium data-[selected]:text-accent data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const ITEM_SIZE_CLASSES: Record<SelectSize, string> = {
  sm: 'px-2.5 py-1.5 text-xs',
  md: 'px-3 py-2 text-sm',
  touch: 'min-h-12 px-4 py-3 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

function ChevronIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0 text-ink-muted" viewBox="0 0 24 24" fill="none">
      <path
        d="m6 9 6 6 6-6"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function CheckIcon() {
  return (
    <svg aria-hidden="true" className="size-3.5 shrink-0 text-accent" viewBox="0 0 24 24" fill="none">
      <path
        d="m5 12 4.5 4.5L19 7"
        stroke="currentColor"
        strokeWidth="2"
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

function SelectRoot<Value = unknown, Multiple extends boolean | undefined = false>({
  size = 'md',
  animated = true,
  ...props
}: SelectRootProps<Value, Multiple>) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <SelectSizeContext.Provider value={size}>
        <BaseSelect.Root {...props} />
      </SelectSizeContext.Provider>
    </OverlayAnimatedProvider>
  );
}

function SelectTrigger({ size, className, children, ...props }: SelectTriggerProps) {
  const inheritedSize = useContext(SelectSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRIGGER_BASE_CLASSES, TRIGGER_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseSelect.Trigger
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      <span className="min-w-0 truncate">{children}</span>
      <BaseSelect.Icon><ChevronIcon /></BaseSelect.Icon>
    </BaseSelect.Trigger>
  );
}

function SelectValue({ className, ...props }: SelectValueProps) {
  return (
    <BaseSelect.Value
      className={mergeClassName('data-[placeholder]:text-ink-muted', className)}
      {...props}
    />
  );
}

function SelectPortal({ container, ...props }: SelectPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseSelect.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function SelectPositioner({ sideOffset = 6, className, ...props }: SelectPositionerProps) {
  return (
    <BaseSelect.Positioner
      sideOffset={sideOffset}
      className={mergeClassName('z-[var(--ae-z-popover)] outline-none', className)}
      {...props}
    />
  );
}

function SelectPopup({ animated, className, ...props }: SelectPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(POPUP_CLASSES, isAnimated ? POPUP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseSelect.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SelectItem({ size, className, children, ...props }: SelectItemProps) {
  const inheritedSize = useContext(SelectSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(ITEM_BASE_CLASSES, ITEM_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseSelect.Item
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      <BaseSelect.ItemText className="min-w-0 truncate">{children}</BaseSelect.ItemText>
      <BaseSelect.ItemIndicator><CheckIcon /></BaseSelect.ItemIndicator>
    </BaseSelect.Item>
  );
}

export const Select = {
  Root: SelectRoot,
  Trigger: SelectTrigger,
  Value: SelectValue,
  Portal: SelectPortal,
  Positioner: SelectPositioner,
  Popup: SelectPopup,
  Item: SelectItem,
};
