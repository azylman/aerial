import { Children, createContext, isValidElement, useContext, type ReactNode } from 'react';
import { Combobox as BaseCombobox } from '@base-ui/react/combobox';
import { cn, mergeClassName } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  INPUT_DISABLED_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_ICON_BUTTON_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_SIZE_CLASSES,
  INPUT_SURFACE_CLASSES,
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

export type ComboboxSize = 'sm' | 'md';

const ComboboxSizeContext = createContext<ComboboxSize>('md');

export interface ComboboxRootProps<
  Value = unknown,
  Multiple extends boolean | undefined = false,
  Item = Value,
> extends BaseCombobox.Root.Props<Value, Multiple, Item> {
  size?: ComboboxSize;
  animated?: boolean;
}
export interface ComboboxInputProps extends Omit<BaseCombobox.Input.Props, 'size'> {
  size?: ComboboxSize;
}
export interface ComboboxTriggerProps extends BaseCombobox.Trigger.Props {
  size?: ComboboxSize;
}
export type ComboboxClearProps = BaseCombobox.Clear.Props;
export type ComboboxPortalProps = BaseCombobox.Portal.Props;
export type ComboboxPositionerProps = BaseCombobox.Positioner.Props;
export interface ComboboxPopupProps extends BaseCombobox.Popup.Props {
  animated?: boolean;
}
export type ComboboxListProps = BaseCombobox.List.Props;
export interface ComboboxItemProps extends BaseCombobox.Item.Props {
  size?: ComboboxSize;
}
export type ComboboxItemIndicatorProps = BaseCombobox.ItemIndicator.Props;
export type ComboboxEmptyProps = BaseCombobox.Empty.Props;
export type ComboboxGroupProps = BaseCombobox.Group.Props;
export type ComboboxGroupLabelProps = BaseCombobox.GroupLabel.Props;
export type ComboboxCollectionProps = BaseCombobox.Collection.Props;
export type ComboboxStatusProps = BaseCombobox.Status.Props;
export type ComboboxValueProps = BaseCombobox.Value.Props;
export type ComboboxIconProps = BaseCombobox.Icon.Props;

const INPUT_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  'w-full rounded-lg placeholder:text-ink-muted pointer-coarse:text-base',
);

const TRIGGER_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'rounded-lg border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-canvas data-[open]:text-ink',
);

const TRIGGER_SIZE_CLASSES: Record<ComboboxSize, string> = {
  sm: 'size-7',
  md: 'size-8',
};

const CLEAR_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'size-7 rounded-lg border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-canvas',
);

const POPUP_CLASSES = cn(
  POPUP_SURFACE_CLASSES,
  POPUP_OPEN_CLOSED_CLASSES,
  'flex min-w-[var(--anchor-width)] flex-col overflow-hidden',
);

const LIST_CLASSES = 'min-h-0 max-h-72 flex-1 overflow-y-auto overscroll-contain p-1 outline-none';

const ITEM_BASE_CLASSES = cn(POPUP_ITEM_BASE_CLASSES, POPUP_LIST_ITEM_CLASSES);

const EMPTY_CLASSES = 'shrink-0 px-3 py-2.5 text-center text-xs text-ink-muted empty:p-0';

const GROUP_CLASSES = 'py-1';

const GROUP_LABEL_CLASSES = cn(POPUP_GROUP_LABEL_BASE_CLASSES, 'px-3 uppercase tracking-wide');

const STATUS_CLASSES = 'shrink-0 px-3 py-1.5 text-xs text-ink-muted';

const ICON_CLASSES = 'inline-flex shrink-0 items-center justify-center text-ink-muted';

function ChevronIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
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

function ClearIcon() {
  return (
    <svg aria-hidden="true" className="size-3.5 shrink-0" viewBox="0 0 24 24" fill="none">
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

function ComboboxRoot<
  Value = unknown,
  Multiple extends boolean | undefined = false,
  Item = Value,
>({ size = 'md', animated = true, ...props }: ComboboxRootProps<Value, Multiple, Item>) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <ComboboxSizeContext.Provider value={size}>
        <BaseCombobox.Root {...props} />
      </ComboboxSizeContext.Provider>
    </OverlayAnimatedProvider>
  );
}

function ComboboxInput({ size, className, ...props }: ComboboxInputProps) {
  const inheritedSize = useContext(ComboboxSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(INPUT_BASE_CLASSES, INPUT_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseCombobox.Input
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ComboboxTrigger({
  size,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ComboboxTriggerProps) {
  const inheritedSize = useContext(ComboboxSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses = render !== undefined ? '' : cn(TRIGGER_BASE_CLASSES, TRIGGER_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseCombobox.Trigger
      data-size={resolvedSize}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Toggle options' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <ChevronIcon /> : children}
    </BaseCombobox.Trigger>
  );
}

function ComboboxClear({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ComboboxClearProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses = render !== undefined ? '' : CLEAR_CLASSES;
  return (
    <BaseCombobox.Clear
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Clear selection' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <ClearIcon /> : children}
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

function ComboboxPopup({ animated, className, ...props }: ComboboxPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(POPUP_CLASSES, isAnimated ? POPUP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseCombobox.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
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

function ComboboxItem({ size, className, children, ...props }: ComboboxItemProps) {
  const inheritedSize = useContext(ComboboxSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(ITEM_BASE_CLASSES, POPUP_LIST_ITEM_SIZE_CLASSES[resolvedSize]);
  const { content, indicators } = splitItemChildren(children);
  return (
    <BaseCombobox.Item
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      <span className="min-w-0 truncate">{content}</span>
      {indicators.length > 0 ? (
        indicators
      ) : (
        <BaseCombobox.ItemIndicator className={POPUP_ITEM_INDICATOR_CLASSES}>
          <CheckIcon />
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
      {isDefaultIcon ? <CheckIcon /> : children}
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
      {isDefaultIcon ? <ChevronIcon /> : children}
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
