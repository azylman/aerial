import { Menu as BaseMenu } from '@base-ui/react/menu';
import { cn } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';

export interface MenuRootProps<Payload = unknown> extends BaseMenu.Root.Props<Payload> {
  animated?: boolean;
}
export type MenuTriggerProps<Payload = unknown> = BaseMenu.Trigger.Props<Payload>;
export type MenuPortalProps = BaseMenu.Portal.Props;
export type MenuPositionerProps = BaseMenu.Positioner.Props;
export interface MenuPopupProps extends BaseMenu.Popup.Props {
  animated?: boolean;
}
export type MenuItemProps = BaseMenu.Item.Props;
export type MenuSeparatorProps = BaseMenu.Separator.Props;
export type MenuGroupProps = BaseMenu.Group.Props;
export type MenuGroupLabelProps = BaseMenu.GroupLabel.Props;
export type MenuRadioGroupProps<Value = unknown> = BaseMenu.RadioGroup.Props<Value>;
export type MenuRadioItemProps = BaseMenu.RadioItem.Props;
export type MenuRadioItemIndicatorProps = BaseMenu.RadioItemIndicator.Props;
export type MenuCheckboxItemProps = BaseMenu.CheckboxItem.Props;
export type MenuCheckboxItemIndicatorProps = BaseMenu.CheckboxItemIndicator.Props;

const POSITIONER_CLASSES = 'z-[var(--ae-z-popover)] outline-none';

const POPUP_CLASSES =
  'max-h-[var(--available-height)] min-w-[10rem] overflow-y-auto rounded-xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-1 text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] backdrop-blur-md outline-none overscroll-contain';

const POPUP_ANIMATED_CLASSES =
  'transition-[opacity,scale] duration-150 ease-out data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const ITEM_CLASSES =
  'relative flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm text-ink select-none outline-none transition-[background-color,color] duration-100 ease-out data-[highlighted]:bg-accent-soft data-[highlighted]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CHOICE_ITEM_CLASSES =
  'relative flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-sm text-ink select-none outline-none transition-[background-color,color] duration-100 ease-out data-[highlighted]:bg-accent-soft data-[highlighted]:text-ink data-[checked]:font-medium data-[checked]:text-accent data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const SEPARATOR_CLASSES = 'my-1 h-px w-full bg-border';

const GROUP_LABEL_CLASSES =
  'px-2.5 py-1.5 text-xs font-semibold leading-4 text-ink-muted select-none';

const RADIO_INDICATOR_DOT_CLASSES = 'block size-1.5 rounded-full bg-accent';

const INDICATOR_CUSTOM_CLASSES = 'inline-flex shrink-0 items-center justify-center text-accent';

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

function MenuRoot<Payload = unknown>({ animated = true, ...props }: MenuRootProps<Payload>) {
  return (
    <OverlayAnimatedProvider animated={animated}>
      <BaseMenu.Root {...props} />
    </OverlayAnimatedProvider>
  );
}

function MenuTrigger<Payload = unknown>(props: MenuTriggerProps<Payload>) {
  return <BaseMenu.Trigger {...props} />;
}

function MenuPortal({ container, ...props }: MenuPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseMenu.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function MenuPositioner({ className, sideOffset = 6, ...props }: MenuPositionerProps) {
  return (
    <BaseMenu.Positioner
      sideOffset={sideOffset}
      className={mergeClassName(POSITIONER_CLASSES, className)}
      {...props}
    />
  );
}

function MenuPopup({ animated, className, ...props }: MenuPopupProps) {
  const isAnimated = useOverlayAnimated(animated);
  const baseClasses = cn(POPUP_CLASSES, isAnimated ? POPUP_ANIMATED_CLASSES : 'transition-none');
  return (
    <BaseMenu.Popup
      data-prevent-screen-swipe="true"
      data-animated={isAnimated ? undefined : 'false'}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function MenuItem({ className, ...props }: MenuItemProps) {
  return <BaseMenu.Item className={mergeClassName(ITEM_CLASSES, className)} {...props} />;
}

function MenuSeparator({ className, ...props }: MenuSeparatorProps) {
  return (
    <BaseMenu.Separator className={mergeClassName(SEPARATOR_CLASSES, className)} {...props} />
  );
}

function MenuGroup(props: MenuGroupProps) {
  return <BaseMenu.Group {...props} />;
}

function MenuGroupLabel({ className, ...props }: MenuGroupLabelProps) {
  return (
    <BaseMenu.GroupLabel className={mergeClassName(GROUP_LABEL_CLASSES, className)} {...props} />
  );
}

function MenuRadioGroup<Value = unknown>(props: MenuRadioGroupProps<Value>) {
  return <BaseMenu.RadioGroup {...props} />;
}

function MenuRadioItem({ className, ...props }: MenuRadioItemProps) {
  return (
    <BaseMenu.RadioItem className={mergeClassName(CHOICE_ITEM_CLASSES, className)} {...props} />
  );
}

function MenuRadioItemIndicator({
  className,
  children,
  render,
  ...props
}: MenuRadioItemIndicatorProps) {
  const hasCustomContent = children !== undefined || render !== undefined;
  const baseClasses = hasCustomContent ? INDICATOR_CUSTOM_CLASSES : RADIO_INDICATOR_DOT_CLASSES;
  return (
    <BaseMenu.RadioItemIndicator
      render={render}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {children}
    </BaseMenu.RadioItemIndicator>
  );
}

function MenuCheckboxItem({ className, ...props }: MenuCheckboxItemProps) {
  return (
    <BaseMenu.CheckboxItem className={mergeClassName(CHOICE_ITEM_CLASSES, className)} {...props} />
  );
}

function MenuCheckboxItemIndicator({
  className,
  children,
  render,
  ...props
}: MenuCheckboxItemIndicatorProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseMenu.CheckboxItemIndicator
      render={render}
      className={mergeClassName(INDICATOR_CUSTOM_CLASSES, className)}
      {...props}
    >
      {isDefaultIcon ? <CheckIcon /> : children}
    </BaseMenu.CheckboxItemIndicator>
  );
}

export const Menu = {
  Root: MenuRoot,
  Trigger: MenuTrigger,
  Portal: MenuPortal,
  Positioner: MenuPositioner,
  Popup: MenuPopup,
  Item: MenuItem,
  Separator: MenuSeparator,
  Group: MenuGroup,
  GroupLabel: MenuGroupLabel,
  RadioGroup: MenuRadioGroup,
  RadioItem: MenuRadioItem,
  RadioItemIndicator: MenuRadioItemIndicator,
  CheckboxItem: MenuCheckboxItem,
  CheckboxItemIndicator: MenuCheckboxItemIndicator,
};
