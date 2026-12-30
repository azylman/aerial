import { Children, createContext, isValidElement, useContext, type ReactNode } from 'react';
import { Combobox as BaseCombobox } from '@base-ui/react/combobox';
import { cn } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';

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

const INPUT_BASE_CLASSES =
  'w-full min-w-0 rounded-lg border border-border bg-surface text-ink placeholder:text-ink-muted pointer-coarse:text-base transition-[border-color,background-color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring data-[invalid]:border-danger data-[invalid]:focus-visible:ring-danger-ring data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const INPUT_SIZE_CLASSES: Record<ComboboxSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
};

const TRIGGER_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-canvas data-[open]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TRIGGER_SIZE_CLASSES: Record<ComboboxSize, string> = {
  sm: 'size-7',
  md: 'size-8',
};

const CLEAR_CLASSES =
  'inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const POPUP_CLASSES =
  'flex max-h-[var(--available-height)] min-w-[var(--anchor-width)] flex-col overflow-hidden rounded-xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] backdrop-blur-md outline-none data-[open]:scale-100 data-[open]:opacity-100 data-[closed]:pointer-events-none data-[closed]:scale-95 data-[closed]:opacity-0';

const POPUP_ANIMATED_CLASSES =
  'transition-[opacity,scale] duration-150 ease-out data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const LIST_CLASSES = 'min-h-0 max-h-72 flex-1 overflow-y-auto overscroll-contain p-1 outline-none';

const ITEM_BASE_CLASSES =
  'relative flex cursor-pointer items-center justify-between gap-2 rounded-lg text-ink select-none outline-none transition-colors duration-100 data-[highlighted]:bg-accent-soft data-[highlighted]:text-ink data-[selected]:font-medium data-[selected]:text-accent data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const ITEM_SIZE_CLASSES: Record<ComboboxSize, string> = {
  sm: 'px-2.5 py-1.5 text-xs',
  md: 'px-3 py-2 text-sm',
};

const ITEM_INDICATOR_CLASSES = 'inline-flex shrink-0 items-center text-accent';

const EMPTY_CLASSES = 'shrink-0 px-3 py-2.5 text-center text-xs text-ink-muted empty:p-0';

const GROUP_CLASSES = 'py-1';

const GROUP_LABEL_CLASSES =
  'px-3 py-1.5 text-xs font-semibold uppercase tracking-wide text-ink-muted';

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

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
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
      className={mergeClassName('z-[var(--ae-z-popover)] outline-none', className)}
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
  const baseClasses = cn(ITEM_BASE_CLASSES, ITEM_SIZE_CLASSES[resolvedSize]);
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
        <BaseCombobox.ItemIndicator className={ITEM_INDICATOR_CLASSES}>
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
      className={mergeClassName(ITEM_INDICATOR_CLASSES, className)}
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
