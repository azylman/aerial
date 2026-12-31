import { createContext, useContext } from 'react';
import { Select as BaseSelect } from '@base-ui/react/select';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import { CONTROL_TOUCH_TARGET_BASE_CLASSES } from '../../lib/styles/buttonStyles';
import {
  INPUT_DISABLED_CLASSES,
  INPUT_SIZE_CLASSES,
  INPUT_SURFACE_CLASSES,
} from '../../lib/styles/inputStyles';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_ITEM_BASE_CLASSES,
  POPUP_LIST_ITEM_CLASSES,
  POPUP_LIST_ITEM_SIZE_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  POPUP_POSITIONER_CLASSES,
  POPUP_SURFACE_CLASSES,
} from '../../lib/styles/popupStyles';

export type SelectSize = 'sm' | 'md';

interface SelectContextValue {
  size: SelectSize;
  touchTarget: boolean;
}

const SelectContext = createContext<SelectContextValue>({ size: 'md', touchTarget: false });

export interface SelectRootProps<
  Value = unknown,
  Multiple extends boolean | undefined = false,
> extends BaseSelect.Root.Props<Value, Multiple> {
  size?: SelectSize;
  touchTarget?: boolean;
}
export interface SelectTriggerProps extends BaseSelect.Trigger.Props {
  size?: SelectSize;
  touchTarget?: boolean;
}
export type SelectValueProps = BaseSelect.Value.Props;
export type SelectPortalProps = BaseSelect.Portal.Props;
export type SelectPositionerProps = BaseSelect.Positioner.Props;
export type SelectPopupProps = BaseSelect.Popup.Props;
export interface SelectItemProps extends BaseSelect.Item.Props {
  size?: SelectSize;
  touchTarget?: boolean;
}

const TRIGGER_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_DISABLED_CLASSES,
  'inline-flex w-full min-w-[8rem] cursor-pointer items-center justify-between gap-2 rounded-lg select-none transition-[background-color,border-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[open]:border-accent',
);

const TOUCH_TARGET_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'min-h-12 after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2',
);

const POPUP_CLASSES = cn(
  POPUP_SURFACE_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  POPUP_ANIMATED_CLASSES,
  'min-w-[var(--anchor-width)] overflow-y-auto p-1 overscroll-contain',
);

const ITEM_BASE_CLASSES = cn(POPUP_ITEM_BASE_CLASSES, POPUP_LIST_ITEM_CLASSES);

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

function SelectRoot<Value = unknown, Multiple extends boolean | undefined = false>({
  size = 'md',
  touchTarget = false,
  ...props
}: SelectRootProps<Value, Multiple>) {
  return (
    <SelectContext.Provider value={{ size, touchTarget }}>
      <BaseSelect.Root {...props} />
    </SelectContext.Provider>
  );
}

function SelectTrigger({ size, touchTarget, className, children, ...props }: SelectTriggerProps) {
  const ctx = useContext(SelectContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    TRIGGER_BASE_CLASSES,
    INPUT_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget && TOUCH_TARGET_CLASSES,
  );
  return (
    <BaseSelect.Trigger
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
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
      className={mergeClassName(POPUP_POSITIONER_CLASSES, className)}
      {...props}
    />
  );
}

function SelectPopup({ className, ...props }: SelectPopupProps) {
  return (
    <BaseSelect.Popup
      data-prevent-screen-swipe="true"
      className={mergeClassName(POPUP_CLASSES, className)}
      {...props}
    />
  );
}

function SelectItem({ size, touchTarget, className, children, ...props }: SelectItemProps) {
  const ctx = useContext(SelectContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    ITEM_BASE_CLASSES,
    POPUP_LIST_ITEM_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget && TOUCH_TARGET_CLASSES,
  );
  return (
    <BaseSelect.Item
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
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
