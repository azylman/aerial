import { createContext, useContext } from 'react';
import { Menu as BaseMenu } from '@base-ui/react/menu';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import { CONTROL_TOUCH_TARGET_BASE_CLASSES } from '../../lib/styles/buttonStyles';
import {
  POPUP_ANIMATED_CLASSES,
  POPUP_GROUP_LABEL_BASE_CLASSES,
  POPUP_ITEM_BASE_CLASSES,
  POPUP_ITEM_INDICATOR_CLASSES,
  POPUP_POSITIONER_CLASSES,
  POPUP_SEPARATOR_CLASSES,
  POPUP_SURFACE_CLASSES,
} from '../../lib/styles/popupStyles';
import { Icon } from '../Icon/Icon';

interface MenuContextValue {
  touchTarget: boolean;
}

const MenuContext = createContext<MenuContextValue>({ touchTarget: false });

export interface MenuRootProps<Payload = unknown> extends BaseMenu.Root.Props<Payload> {
  touchTarget?: boolean;
}
export type MenuTriggerProps<Payload = unknown> = BaseMenu.Trigger.Props<Payload>;
export type MenuPortalProps = BaseMenu.Portal.Props;
export type MenuPositionerProps = BaseMenu.Positioner.Props;
export type MenuPopupProps = BaseMenu.Popup.Props;
export interface MenuItemProps extends BaseMenu.Item.Props {
  touchTarget?: boolean;
}
export type MenuSeparatorProps = BaseMenu.Separator.Props;
export type MenuGroupProps = BaseMenu.Group.Props;
export type MenuGroupLabelProps = BaseMenu.GroupLabel.Props;
export type MenuRadioGroupProps<Value = unknown> = BaseMenu.RadioGroup.Props<Value>;
export interface MenuRadioItemProps extends BaseMenu.RadioItem.Props {
  touchTarget?: boolean;
}
export type MenuRadioItemIndicatorProps = BaseMenu.RadioItemIndicator.Props;
export interface MenuCheckboxItemProps extends BaseMenu.CheckboxItem.Props {
  touchTarget?: boolean;
}
export type MenuCheckboxItemIndicatorProps = BaseMenu.CheckboxItemIndicator.Props;

const POPUP_CLASSES = cn(
  POPUP_SURFACE_CLASSES,
  POPUP_ANIMATED_CLASSES,
  'min-w-40 overflow-y-auto p-1 overscroll-contain [[data-motion=reduced]_&]:transition-none',
);

const TOUCH_TARGET_ITEM_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'min-h-12 after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2',
);

const COARSE_ITEM_CLASSES = 'pointer-coarse:min-h-11';

const ITEM_CLASSES = cn(
  POPUP_ITEM_BASE_CLASSES,
  'gap-2 px-2.5 py-1.5 text-sm transition-[background-color,color] ease-out [[data-motion=reduced]_&]:transition-none',
);

const CHOICE_ITEM_CLASSES = cn(
  POPUP_ITEM_BASE_CLASSES,
  'justify-between gap-3 px-2.5 py-1.5 text-sm transition-[background-color,color] ease-out data-[checked]:font-medium data-[checked]:text-accent [[data-motion=reduced]_&]:transition-none',
);

const GROUP_LABEL_CLASSES = cn(
  POPUP_GROUP_LABEL_BASE_CLASSES,
  'px-2.5 leading-4 select-none',
);

const RADIO_INDICATOR_DOT_CLASSES = 'block size-1.5 rounded-full bg-accent';

const INDICATOR_CUSTOM_CLASSES = cn(POPUP_ITEM_INDICATOR_CLASSES, 'justify-center');

function MenuRoot<Payload = unknown>({ touchTarget = false, ...props }: MenuRootProps<Payload>) {
  return (
    <MenuContext.Provider value={{ touchTarget }}>
      <BaseMenu.Root {...props} />
    </MenuContext.Provider>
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

function MenuPopup({ className, ...props }: MenuPopupProps) {
  return (
    <BaseMenu.Popup
      data-prevent-screen-swipe="true"
      className={mergeClassName(POPUP_CLASSES, className)}
      {...props}
    />
  );
}

function MenuItem({ touchTarget, className, ...props }: MenuItemProps) {
  const ctx = useContext(MenuContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    ITEM_CLASSES,
    resolvedTouchTarget ? TOUCH_TARGET_ITEM_CLASSES : COARSE_ITEM_CLASSES,
  );
  return (
    <BaseMenu.Item
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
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

function MenuRadioItem({ touchTarget, className, ...props }: MenuRadioItemProps) {
  const ctx = useContext(MenuContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    CHOICE_ITEM_CLASSES,
    resolvedTouchTarget ? TOUCH_TARGET_ITEM_CLASSES : COARSE_ITEM_CLASSES,
  );
  return (
    <BaseMenu.RadioItem
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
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

function MenuCheckboxItem({ touchTarget, className, ...props }: MenuCheckboxItemProps) {
  const ctx = useContext(MenuContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    CHOICE_ITEM_CLASSES,
    resolvedTouchTarget ? TOUCH_TARGET_ITEM_CLASSES : COARSE_ITEM_CLASSES,
  );
  return (
    <BaseMenu.CheckboxItem
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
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
      {isDefaultIcon ? <Icon name="check" size={14} className="text-accent" /> : children}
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
