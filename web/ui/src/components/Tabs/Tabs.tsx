import { createContext, useContext } from 'react';
import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import { cn } from '../../lib/cn';

export type TabsSize = 'sm' | 'md' | 'touch';
export type TabsListVariant = 'pill' | 'plain' | 'rail' | 'bottom-bar';

const TabsSizeContext = createContext<TabsSize>('md');
const TabsVariantContext = createContext<TabsListVariant>('pill');

export interface TabsRootProps extends BaseTabs.Root.Props {
  size?: TabsSize;
}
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
  rail: 'flex flex-col items-stretch gap-1 p-2',
  'bottom-bar':
    'fixed inset-x-0 bottom-0 z-[var(--ae-z-header)] flex w-full items-stretch justify-around gap-1 border-t border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-2 pt-1 pb-[calc(0.25rem+env(safe-area-inset-bottom,0px))] backdrop-blur-[18px] backdrop-saturate-[160%]',
};

const TAB_BASE_CLASSES =
  'relative z-[1] inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 whitespace-nowrap font-medium text-ink-muted select-none transition-colors duration-150 ease-out hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[active]:text-ink data-[selected]:text-ink data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TAB_SIZE_CLASSES: Record<TabsSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3.5 text-sm',
  touch: 'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const TAB_VARIANT_CLASSES: Record<TabsListVariant, string> = {
  pill: 'rounded-full',
  plain: 'rounded-full',
  rail: 'w-full justify-start gap-2.5 rounded-lg hover:bg-surface-muted data-[active]:hover:bg-transparent data-[selected]:hover:bg-transparent',
  'bottom-bar':
    'h-auto min-h-12 flex-1 flex-col justify-center gap-0.5 rounded-lg px-2 py-1.5 text-[11px] leading-tight touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const PILL_INDICATOR_CLASSES =
  'pointer-events-none absolute rounded-full border border-[var(--ae-control-segment-border)] bg-[var(--ae-control-segment-bg)] shadow-[var(--ae-control-segment-shadow)] transition-[left,top,width,height,transform] duration-300 ease-[var(--ae-ease-spring)] data-[orientation=horizontal]:top-1 data-[orientation=horizontal]:left-[var(--active-tab-left)] data-[orientation=horizontal]:h-[calc(100%-8px)] data-[orientation=horizontal]:w-[var(--active-tab-width)] data-[orientation=vertical]:left-1 data-[orientation=vertical]:top-[var(--active-tab-top)] data-[orientation=vertical]:h-[var(--active-tab-height)] data-[orientation=vertical]:w-[calc(100%-8px)] motion-reduce:transition-none';

const INDICATOR_VARIANT_CLASSES: Record<TabsListVariant, string> = {
  pill: PILL_INDICATOR_CLASSES,
  plain: PILL_INDICATOR_CLASSES,
  rail: "pointer-events-none absolute left-2 top-[var(--active-tab-top)] h-[var(--active-tab-height)] w-[calc(100%-16px)] rounded-lg border border-[var(--ae-control-segment-border)] bg-surface-elevated shadow-[var(--ae-control-segment-shadow)] transition-[top,height,transform] duration-300 ease-[var(--ae-ease-spring)] before:absolute before:top-2 before:bottom-2 before:left-0 before:w-[3px] before:rounded-full before:bg-accent before:content-[''] motion-reduce:transition-none",
  'bottom-bar':
    'pointer-events-none absolute top-0 left-[var(--active-tab-left)] h-0.5 w-[var(--active-tab-width)] rounded-full bg-accent transition-[left,width,transform] duration-300 ease-[var(--ae-ease-spring)] motion-reduce:transition-none',
};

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
    <TabsVariantContext.Provider value={variant}>
      <BaseTabs.List
        data-variant={variant}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </TabsVariantContext.Provider>
  );
}

function TabsTab({ size, className, ...props }: TabsTabProps) {
  const inheritedSize = useContext(TabsSizeContext);
  const variant = useContext(TabsVariantContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(
    TAB_BASE_CLASSES,
    TAB_SIZE_CLASSES[resolvedSize],
    TAB_VARIANT_CLASSES[variant],
  );
  return (
    <BaseTabs.Tab
      data-size={resolvedSize}
      data-variant={variant}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function TabsIndicator({ className, ...props }: TabsIndicatorProps) {
  const variant = useContext(TabsVariantContext);
  return (
    <BaseTabs.Indicator
      data-variant={variant}
      className={mergeClassName(INDICATOR_VARIANT_CLASSES[variant], className)}
      {...props}
    />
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
