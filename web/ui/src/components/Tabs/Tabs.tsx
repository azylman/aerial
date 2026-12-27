import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import { cn } from '../../lib/cn';

export type TabsRootProps = BaseTabs.Root.Props;
export type TabsListProps = BaseTabs.List.Props;
export type TabsTabProps = BaseTabs.Tab.Props;
export type TabsIndicatorProps = BaseTabs.Indicator.Props;
export type TabsPanelProps = BaseTabs.Panel.Props;

const ROOT_CLASSES = 'flex min-w-0 flex-col gap-3 data-[orientation=vertical]:flex-row';

const LIST_CLASSES =
  'relative flex items-center gap-1 border-b border-border data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[orientation=vertical]:border-r data-[orientation=vertical]:border-b-0';

const TAB_CLASSES =
  'relative inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 whitespace-nowrap px-3 text-sm font-medium text-ink-muted select-none transition-colors duration-150 ease-out hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[active]:text-ink data-[selected]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const INDICATOR_CLASSES =
  'pointer-events-none absolute bg-accent transition-[left,top,width,height,transform] duration-200 ease-out data-[orientation=horizontal]:bottom-0 data-[orientation=horizontal]:left-[var(--active-tab-left)] data-[orientation=horizontal]:h-0.5 data-[orientation=horizontal]:w-[var(--active-tab-width)] data-[orientation=vertical]:right-0 data-[orientation=vertical]:top-[var(--active-tab-top)] data-[orientation=vertical]:h-[var(--active-tab-height)] data-[orientation=vertical]:w-0.5 motion-reduce:transition-none';

const PANEL_CLASSES =
  'min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[hidden]:hidden';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function TabsRoot({ className, ...props }: TabsRootProps) {
  return <BaseTabs.Root className={mergeClassName(ROOT_CLASSES, className)} {...props} />;
}

function TabsList({ className, ...props }: TabsListProps) {
  return <BaseTabs.List className={mergeClassName(LIST_CLASSES, className)} {...props} />;
}

function TabsTab({ className, ...props }: TabsTabProps) {
  return <BaseTabs.Tab className={mergeClassName(TAB_CLASSES, className)} {...props} />;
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
