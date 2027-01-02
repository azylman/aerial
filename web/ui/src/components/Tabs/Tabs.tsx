import { createContext, useContext } from 'react';
import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import { cn, mergeClassName } from '../../lib/cn';
import { CONTROL_TOUCH_MANIPULATION_CLASSES } from '../../lib/styles/buttonStyles';

export type TabsSize = 'sm' | 'md';

interface TabsContextValue {
  size: TabsSize;
  touchTarget: boolean;
}

const TabsContext = createContext<TabsContextValue>({ size: 'md', touchTarget: false });

export interface TabsRootProps extends BaseTabs.Root.Props {
  size?: TabsSize;
  touchTarget?: boolean;
}
export type TabsListProps = BaseTabs.List.Props;
export interface TabsTabProps extends BaseTabs.Tab.Props {
  size?: TabsSize;
  touchTarget?: boolean;
}
export type TabsIndicatorProps = BaseTabs.Indicator.Props;
export type TabsPanelProps = BaseTabs.Panel.Props;

const ROOT_CLASSES = 'flex min-w-0 flex-col gap-3 data-[orientation=vertical]:flex-row';

const LIST_CLASSES =
  'relative inline-flex w-fit max-w-full items-center gap-1 overflow-x-auto overflow-y-hidden overscroll-x-contain rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-1 backdrop-blur-sm ae-scrollbar-none data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[orientation=vertical]:overflow-x-visible data-[orientation=vertical]:overflow-y-visible data-[orientation=vertical]:rounded-lg';

const LIST_SIZE_CLASSES: Record<TabsSize, string> = {
  sm: 'h-8 pointer-coarse:h-auto has-[[data-touch-target=true]]:h-auto data-[orientation=vertical]:h-auto',
  md: 'h-9 pointer-coarse:h-auto has-[[data-touch-target=true]]:h-auto data-[orientation=vertical]:h-auto',
};

const TAB_BASE_CLASSES =
  'relative z-1 inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full whitespace-nowrap font-medium text-ink-muted select-none transition-colors ease-out hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[active]:text-ink data-[selected]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const TAB_COARSE_CLASSES = 'pointer-coarse:min-h-11';

const TAB_SIZE_CLASSES: Record<TabsSize, string> = {
  sm: 'h-full px-2.5 text-xs data-[orientation=vertical]:h-8',
  md: 'h-full px-3.5 text-sm data-[orientation=vertical]:h-9',
};

const INDICATOR_CLASSES =
  'pointer-events-none absolute rounded-full border border-[var(--ae-control-segment-border)] bg-[var(--ae-control-segment-bg)] shadow-sm transition-[left,top,width,height,transform] ease-spring data-[orientation=horizontal]:top-1 data-[orientation=horizontal]:left-[var(--active-tab-left)] data-[orientation=horizontal]:h-[calc(100%-8px)] data-[orientation=horizontal]:w-[var(--active-tab-width)] data-[orientation=vertical]:left-1 data-[orientation=vertical]:top-[var(--active-tab-top)] data-[orientation=vertical]:h-[var(--active-tab-height)] data-[orientation=vertical]:w-[calc(100%-8px)] motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const PANEL_CLASSES =
  'min-w-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[hidden]:hidden';

function TabsRoot({ size = 'md', touchTarget = false, className, ...props }: TabsRootProps) {
  return (
    <TabsContext.Provider value={{ size, touchTarget }}>
      <BaseTabs.Root
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </TabsContext.Provider>
  );
}

function TabsList({ className, ...props }: TabsListProps) {
  const ctx = useContext(TabsContext);
  const baseClasses = cn(
    LIST_CLASSES,
    ctx.touchTarget ? 'h-auto' : LIST_SIZE_CLASSES[ctx.size],
  );
  return <BaseTabs.List className={mergeClassName(baseClasses, className)} {...props} />;
}

function TabsTab({ size, touchTarget, className, ...props }: TabsTabProps) {
  const ctx = useContext(TabsContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    TAB_BASE_CLASSES,
    TAB_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget
      ? cn('min-h-12', CONTROL_TOUCH_MANIPULATION_CLASSES)
      : TAB_COARSE_CLASSES,
  );
  return (
    <BaseTabs.Tab
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function TabsIndicator({ className, ...props }: TabsIndicatorProps) {
  return <BaseTabs.Indicator className={mergeClassName(INDICATOR_CLASSES, className)} {...props} />;
}

function TabsPanel({ className, ...props }: TabsPanelProps) {
  return <BaseTabs.Panel className={mergeClassName(PANEL_CLASSES, className)} {...props} />;
}

export const Tabs = {
  Root: TabsRoot,
  List: TabsList,
  Tab: TabsTab,
  Indicator: TabsIndicator,
  Panel: TabsPanel,
};
