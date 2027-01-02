import { Children, createContext, isValidElement, useContext, type ReactNode } from 'react';
import { Combobox as BaseCombobox } from '@base-ui/react/combobox';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
} from '../../lib/styles/buttonStyles';
import {
  INPUT_DISABLED_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_ICON_BUTTON_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_SIZE_CLASSES,
  INPUT_SURFACE_CLASSES,
  INPUT_TOUCH_SIZE_CLASSES,
  INPUT_TRANSITION_CLASSES,
} from '../../lib/styles/inputStyles';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_GROUP_LABEL_BASE_CLASSES,
  POPUP_ITEM_BASE_CLASSES,
  POPUP_ITEM_INDICATOR_CLASSES,
  POPUP_LIST_ITEM_CLASSES,
  POPUP_LIST_ITEM_SIZE_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  POPUP_POSITIONER_CLASSES,
  POPUP_SURFACE_CLASSES,
} from '../../lib/styles/popupStyles';
import { Icon } from '../Icon/Icon';

export type ComboboxSize = 'sm' | 'md';

interface ComboboxContextValue {
  size: ComboboxSize;
  touchTarget: boolean;
}

const ComboboxContext = createContext<ComboboxContextValue>({ size: 'md', touchTarget: false });

export interface ComboboxRootProps<
  Value = unknown,
  Multiple extends boolean | undefined = false,
  Item = Value,
> extends BaseCombobox.Root.Props<Value, Multiple, Item> {
  size?: ComboboxSize;
  touchTarget?: boolean;
}
export interface ComboboxInputProps extends Omit<BaseCombobox.Input.Props, 'size'> {
  size?: ComboboxSize;
  touchTarget?: boolean;
}
export interface ComboboxTriggerProps extends BaseCombobox.Trigger.Props {
  size?: ComboboxSize;
  touchTarget?: boolean;
}
export interface ComboboxClearProps extends BaseCombobox.Clear.Props {
  touchTarget?: boolean;
}
export type ComboboxPortalProps = BaseCombobox.Portal.Props;
export type ComboboxPositionerProps = BaseCombobox.Positioner.Props;
export type ComboboxPopupProps = BaseCombobox.Popup.Props;
export type ComboboxListProps = BaseCombobox.List.Props;
export interface ComboboxItemProps extends BaseCombobox.Item.Props {
  size?: ComboboxSize;
  touchTarget?: boolean;
}
export type ComboboxItemIndicatorProps = BaseCombobox.ItemIndicator.Props;
export type ComboboxEmptyProps = BaseCombobox.Empty.Props;
export type ComboboxGroupProps = BaseCombobox.Group.Props;
export type ComboboxGroupLabelProps = BaseCombobox.GroupLabel.Props;
export type ComboboxCollectionProps = BaseCombobox.Collection.Props;
export type ComboboxStatusProps = BaseCombobox.Status.Props;
export type ComboboxValueProps = BaseCombobox.Value.Props;
export type ComboboxIconProps = BaseCombobox.Icon.Props;

const COARSE_ICON_TOUCH_TARGET_CLASSES =
  "pointer-coarse:relative pointer-coarse:overflow-visible pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";

const ITEM_TOUCH_TARGET_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'min-h-12 after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2',
);

const COARSE_INPUT_CLASSES = 'pointer-coarse:min-h-11';

const COARSE_ITEM_CLASSES = 'pointer-coarse:min-h-11';

const INPUT_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  'w-full rounded-md placeholder:text-ink-muted pointer-coarse:text-base [[data-motion=reduced]_&]:transition-none',
);

const TRIGGER_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'rounded-md border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[open]:text-ink [[data-motion=reduced]_&]:transition-none',
);

const TRIGGER_SIZE_CLASSES: Record<ComboboxSize, string> = {
  sm: 'size-7',
  md: 'size-8',
};

const CLEAR_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'size-7 rounded-md border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas [[data-motion=reduced]_&]:transition-none',
);

const POPUP_CLASSES = cn(
  POPUP_SURFACE_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  POPUP_ANIMATED_CLASSES,
  'flex min-w-[var(--anchor-width)] flex-col overflow-hidden [[data-motion=reduced]_&]:transition-none',
);

const LIST_CLASSES =
  'min-h-0 max-h-72 flex-1 overflow-y-auto overscroll-contain p-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset';

const ITEM_BASE_CLASSES = cn(
  POPUP_ITEM_BASE_CLASSES,
  POPUP_LIST_ITEM_CLASSES,
  '[[data-motion=reduced]_&]:transition-none',
);

const EMPTY_CLASSES = 'shrink-0 px-3 py-2.5 text-center text-xs text-ink-muted empty:p-0';

const GROUP_CLASSES = 'py-1';

const GROUP_LABEL_CLASSES = cn(POPUP_GROUP_LABEL_BASE_CLASSES, 'px-3 uppercase tracking-wider');

const STATUS_CLASSES = 'shrink-0 px-3 py-1.5 text-xs text-ink-muted';

const ICON_CLASSES = 'inline-flex shrink-0 items-center justify-center text-ink-muted';

function ComboboxRoot<
  Value = unknown,
  Multiple extends boolean | undefined = false,
  Item = Value,
>({ size = 'md', touchTarget = false, ...props }: ComboboxRootProps<Value, Multiple, Item>) {
  return (
    <ComboboxContext.Provider value={{ size, touchTarget }}>
      <BaseCombobox.Root {...props} />
    </ComboboxContext.Provider>
  );
}

function ComboboxInput({ size, touchTarget, className, ...props }: ComboboxInputProps) {
  const ctx = useContext(ComboboxContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    INPUT_BASE_CLASSES,
    resolvedTouchTarget
      ? INPUT_TOUCH_SIZE_CLASSES
      : cn(INPUT_SIZE_CLASSES[resolvedSize], COARSE_INPUT_CLASSES),
  );
  return (
    <BaseCombobox.Input
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ComboboxTrigger({
  size,
  touchTarget,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ComboboxTriggerProps) {
  const ctx = useContext(ComboboxContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          TRIGGER_BASE_CLASSES,
          TRIGGER_SIZE_CLASSES[resolvedSize],
          resolvedTouchTarget
            ? CONTROL_TOUCH_TARGET_CENTERED_CLASSES
            : COARSE_ICON_TOUCH_TARGET_CLASSES,
        );
  return (
    <BaseCombobox.Trigger
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Toggle options' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="chevron-down" size={16} /> : children}
    </BaseCombobox.Trigger>
  );
}

function ComboboxClear({
  touchTarget,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ComboboxClearProps) {
  const ctx = useContext(ComboboxContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          CLEAR_CLASSES,
          resolvedTouchTarget
            ? CONTROL_TOUCH_TARGET_CENTERED_CLASSES
            : COARSE_ICON_TOUCH_TARGET_CLASSES,
        );
  return (
    <BaseCombobox.Clear
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Clear selection' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="x" size={14} /> : children}
    </BaseCombobox.Clear>
  );
}

function ComboboxPortal({ container, ...props }: ComboboxPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseCombobox.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function ComboboxPositioner({ sideOffset = 6, className, ...props }: ComboboxPositionerProps) {
  return (
    <BaseCombobox.Positioner
      sideOffset={sideOffset}
      className={mergeClassName(POPUP_POSITIONER_CLASSES, className)}
      {...props}
    />
  );
}

function ComboboxPopup({ className, ...props }: ComboboxPopupProps) {
  return (
    <BaseCombobox.Popup
      data-prevent-screen-swipe="true"
      className={mergeClassName(POPUP_CLASSES, className)}
      {...props}
    />
  );
}

function ComboboxList({ className, ...props }: ComboboxListProps) {
  return <BaseCombobox.List className={mergeClassName(LIST_CLASSES, className)} {...props} />;
}

function splitItemChildren(children: ReactNode): {
  content: ReactNode[];
  indicators: ReactNode[];
} {
  const content: ReactNode[] = [];
  const indicators: ReactNode[] = [];
  for (const child of Children.toArray(children)) {
    if (isValidElement(child) && child.type === ComboboxItemIndicator) {
      indicators.push(child);
    } else {
      content.push(child);
    }
  }
  return { content, indicators };
}

function ComboboxItem({ size, touchTarget, className, children, ...props }: ComboboxItemProps) {
  const ctx = useContext(ComboboxContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    ITEM_BASE_CLASSES,
    POPUP_LIST_ITEM_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget ? ITEM_TOUCH_TARGET_CLASSES : COARSE_ITEM_CLASSES,
  );
  const { content, indicators } = splitItemChildren(children);
  return (
    <BaseCombobox.Item
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      <span className="min-w-0 truncate">{content}</span>
      {indicators.length > 0 ? (
        indicators
      ) : (
        <BaseCombobox.ItemIndicator className={POPUP_ITEM_INDICATOR_CLASSES}>
          <Icon name="check" size={14} className="text-accent" />
        </BaseCombobox.ItemIndicator>
      )}
    </BaseCombobox.Item>
  );
}

function ComboboxItemIndicator({
  className,
  children,
  render,
  ...props
}: ComboboxItemIndicatorProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseCombobox.ItemIndicator
      render={render}
      className={mergeClassName(POPUP_ITEM_INDICATOR_CLASSES, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="check" size={14} className="text-accent" /> : children}
    </BaseCombobox.ItemIndicator>
  );
}

function ComboboxEmpty({ className, ...props }: ComboboxEmptyProps) {
  return <BaseCombobox.Empty className={mergeClassName(EMPTY_CLASSES, className)} {...props} />;
}

function ComboboxGroup({ className, ...props }: ComboboxGroupProps) {
  return <BaseCombobox.Group className={mergeClassName(GROUP_CLASSES, className)} {...props} />;
}

function ComboboxGroupLabel({ className, ...props }: ComboboxGroupLabelProps) {
  return (
    <BaseCombobox.GroupLabel className={mergeClassName(GROUP_LABEL_CLASSES, className)} {...props} />
  );
}

function ComboboxCollection(props: ComboboxCollectionProps) {
  return <BaseCombobox.Collection {...props} />;
}

function ComboboxStatus({ className, ...props }: ComboboxStatusProps) {
  return <BaseCombobox.Status className={mergeClassName(STATUS_CLASSES, className)} {...props} />;
}

function ComboboxValue(props: ComboboxValueProps) {
  return <BaseCombobox.Value {...props} />;
}

function ComboboxIcon({ className, children, render, ...props }: ComboboxIconProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseCombobox.Icon
      render={render}
      className={mergeClassName(ICON_CLASSES, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="chevron-down" size={16} /> : children}
    </BaseCombobox.Icon>
  );
}

export const Combobox = {
  Root: ComboboxRoot,
  Input: ComboboxInput,
  Trigger: ComboboxTrigger,
  Clear: ComboboxClear,
  Portal: ComboboxPortal,
  Positioner: ComboboxPositioner,
  Popup: ComboboxPopup,
  List: ComboboxList,
  Item: ComboboxItem,
  ItemIndicator: ComboboxItemIndicator,
  Empty: ComboboxEmpty,
  Group: ComboboxGroup,
  GroupLabel: ComboboxGroupLabel,
  Collection: ComboboxCollection,
  Status: ComboboxStatus,
  Value: ComboboxValue,
  Icon: ComboboxIcon,
};
