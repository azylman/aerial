import { Menu as BaseMenu } from '@base-ui/react/menu';
import { cn, mergeClassName } from '../../lib/cn';
import { OverlayAnimatedProvider, useOverlayAnimated } from '../../lib/OverlayAnimated';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_GROUP_LABEL_BASE_CLASSES,
  POPUP_ITEM_BASE_CLASSES,
  POPUP_ITEM_INDICATOR_CLASSES,
  POPUP_POSITIONER_CLASSES,
  POPUP_SEPARATOR_CLASSES,
  POPUP_SURFACE_CLASSES,
} from '../../lib/styles/popupStyles';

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

const POPUP_CLASSES = cn(
  POPUP_SURFACE_CLASSES,
  'min-w-[10rem] overflow-y-auto p-1 overscroll-contain',
);

const ITEM_CLASSES = cn(
  POPUP_ITEM_BASE_CLASSES,
  'gap-2 px-2.5 py-1.5 text-sm transition-[background-color,color] duration-100 ease-out',
);

const CHOICE_ITEM_CLASSES = cn(
  POPUP_ITEM_BASE_CLASSES,
  'justify-between gap-3 px-2.5 py-1.5 text-sm transition-[background-color,color] duration-100 ease-out data-[checked]:font-medium data-[checked]:text-accent',
);

const GROUP_LABEL_CLASSES = cn(
  POPUP_GROUP_LABEL_BASE_CLASSES,
  'px-2.5 leading-4 select-none',
);

const RADIO_INDICATOR_DOT_CLASSES = 'block size-1.5 rounded-full bg-accent';

const INDICATOR_CUSTOM_CLASSES = cn(POPUP_ITEM_INDICATOR_CLASSES, 'justify-center');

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
      className={mergeClassName(POPUP_POSITIONER_CLASSES, className)}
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
    <BaseMenu.Separator className={mergeClassName(POPUP_SEPARATOR_CLASSES, className)} {...props} />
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
