import { createContext, useContext } from 'react';
import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import { cn } from '../../lib/cn';

export type TabsSize = 'md' | 'touch';

const TabsSizeContext = createContext<TabsSize>('md');

export interface TabsRootProps extends BaseTabs.Root.Props {
  size?: TabsSize;
}
export type TabsListVariant = 'pill' | 'plain';
export interface TabsListProps extends BaseTabs.List.Props {
  variant?: TabsListVariant;
}
export interface TabsTabProps extends BaseTabs.Tab.Props {
  size?: TabsSize;
}
export type TabsIndicatorProps = BaseTabs.Indicator.Props;
export type TabsPanelProps = BaseTabs.Panel.Props;

const ROOT_CLASSES = 'flex min-w-0 flex-col gap-3 data-[orientation=vertical]:flex-row';

const LIST_BASE_CLASSES =
  'relative data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch';

const LIST_VARIANT_CLASSES: Record<TabsListVariant, string> = {
  pill: 'inline-flex w-fit items-center gap-1 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-1 backdrop-blur-[18px] backdrop-saturate-[160%] data-[orientation=vertical]:rounded-2xl',
  plain: 'flex items-center gap-1',
};

const TAB_BASE_CLASSES =
  'relative z-[1] inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full whitespace-nowrap font-medium text-ink-muted select-none transition-colors duration-150 ease-out hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[active]:text-ink data-[selected]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TAB_SIZE_CLASSES: Record<TabsSize, string> = {
  md: 'h-9 px-3.5 text-sm',
  touch: 'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const INDICATOR_CLASSES =
  'pointer-events-none absolute rounded-full border border-[var(--ae-control-segment-border)] bg-[var(--ae-control-segment-bg)] shadow-[var(--ae-control-segment-shadow)] transition-[left,top,width,height,transform] duration-300 ease-[var(--ae-ease-spring)] data-[orientation=horizontal]:top-1 data-[orientation=horizontal]:left-[var(--active-tab-left)] data-[orientation=horizontal]:h-[calc(100%-8px)] data-[orientation=horizontal]:w-[var(--active-tab-width)] data-[orientation=vertical]:left-1 data-[orientation=vertical]:top-[var(--active-tab-top)] data-[orientation=vertical]:h-[var(--active-tab-height)] data-[orientation=vertical]:w-[calc(100%-8px)] motion-reduce:transition-none';

const PANEL_CLASSES =
  'min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[hidden]:hidden';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function TabsRoot({ size = 'md', className, ...props }: TabsRootProps) {
  return (
    <TabsSizeContext.Provider value={size}>
      <BaseTabs.Root
        data-size={size}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </TabsSizeContext.Provider>
  );
}

function TabsList({ variant = 'pill', className, ...props }: TabsListProps) {
  const baseClasses = cn(LIST_BASE_CLASSES, LIST_VARIANT_CLASSES[variant]);
  return (
    <BaseTabs.List
      data-variant={variant}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function TabsTab({ size, className, ...props }: TabsTabProps) {
  const inheritedSize = useContext(TabsSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TAB_BASE_CLASSES, TAB_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseTabs.Tab
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function TabsIndicator({ className, ...props }: TabsIndicatorProps) {
  return (
    <BaseTabs.Indicator className={mergeClassName(INDICATOR_CLASSES, className)} {...props} />
  );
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
