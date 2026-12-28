import { cn, Tabs } from '@aerial/ui';
import { memo, useCallback } from 'react';
import { type ConsoleState, type TabId, useConsoleStore } from '../store/store';
import { buildsBadgeCount, memoryBadgeCount, schedulesBadgeCount, tasksBadgeCount } from '../store/selectors';
import { Icon, type IconName } from './Icon';

interface TabMeta {
  readonly id: TabId;
  readonly label: string;
  readonly icon: IconName;
  /** Badge count selector; `null` for tabs without a badge (telemetry, docket). */
  readonly badge: ((state: ConsoleState) => number) | null;
}

// Tab order, labels and badges for the `.hud-view-tabs` nav.
export const TABS: readonly TabMeta[] = [
  { id: 'telemetry', label: 'Overview', icon: 'bolt', badge: null },
  { id: 'tasks', label: 'Tasks', icon: 'target', badge: (s) => tasksBadgeCount(s.status.cluster.data, s.selectedAgent) },
  { id: 'schedules', label: 'Schedules', icon: 'alarm', badge: (s) => schedulesBadgeCount(s.schedules.list.data, s.selectedAgent) },
  { id: 'memory', label: 'Memory', icon: 'brain', badge: (s) => memoryBadgeCount(s.memory.facts.data, s.selectedAgent, s.memory.factsCount) },
  { id: 'builds', label: 'Builds', icon: 'wrench', badge: (s) => buildsBadgeCount(s.builds.list.data, s.selectedAgent) },
  { id: 'docket', label: 'Docket', icon: 'checklist', badge: null },
  { id: 'startpage', label: 'Home', icon: 'home', badge: null },
];

const TAB_ID_SET: ReadonlySet<string> = new Set(TABS.map((t) => t.id));
const isTabId = (value: unknown): value is TabId => typeof value === 'string' && TAB_ID_SET.has(value);

export const tabButtonId = (tab: TabId): string => `tab-${tab}-btn`;
export const tabPanelId = (tab: TabId): string => `${tab}-view`;

const noBadge = (): null => null;
const selectActiveTab = (s: ConsoleState): TabId => s.ui.activeTab;

/**
 * One button per tab, each subscribed to just its own `active` flag and badge count (both
 * primitives), so a tab switch re-renders two buttons and a poll re-renders at most one.
 */
const TabButton = memo(function TabButton({ tab }: { readonly tab: TabMeta }) {
  const active = useConsoleStore((s) => s.ui.activeTab === tab.id);
  const count = useConsoleStore(tab.badge ?? noBadge);
  const setActiveTab = useConsoleStore((s) => s.setActiveTab);
  return (
    <Tabs.Tab
      value={tab.id}
      id={tabButtonId(tab.id)}
      aria-controls={tabPanelId(tab.id)}
      className={cn(
        'view-tab-btn relative inline-flex h-auto min-h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[5px] border-none px-2.5 py-1 font-[family-name:var(--font-main)] text-[0.8rem] font-medium no-underline transition-[background-color,border-color,color,box-shadow] duration-150 ease-out max-md:min-h-12 max-md:flex-col max-md:gap-[3px] max-md:rounded-[6px] max-md:px-0.5 max-md:py-1 max-md:text-[0.65rem] motion-reduce:transition-none',
        active
          ? 'active bg-[var(--tab-active-bg)] text-[var(--tab-active-fg)] shadow-[0_1px_2px_rgba(0,0,0,0.06)] max-md:shadow-none'
          : 'bg-transparent text-ink-muted hover:bg-[var(--tab-hover-bg)] hover:text-ink',
      )}
      onClick={() => {
        setActiveTab(tab.id);
        if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
      }}
    >
      <span className="tab-icon inline-flex leading-none">
        <Icon name={tab.icon} />
      </span>
      <span>{tab.label}</span>
      {count === null ? null : (
        <span
          className={cn(
            'tab-badge rounded-[4px] px-[5px] py-[1px] font-[family-name:var(--font-mono)] text-[0.7rem] font-semibold tabular-nums max-md:absolute max-md:top-0.5 max-md:right-0.5 max-md:px-[3px] max-md:text-[0.6rem]',
            active
              ? 'bg-[var(--tab-track-bg)] text-[var(--tab-active-fg)]'
              : 'bg-[var(--ae-glass-inset)] text-ink-muted',
          )}
        >
          {count}
        </span>
      )}
    </Tabs.Tab>
  );
});

export const TabBar = memo(function TabBar() {
  const activeTab = useConsoleStore(selectActiveTab);
  const handleValueChange = useCallback((value: unknown) => {
    if (isTabId(value)) {
      useConsoleStore.getState().setActiveTab(value);
      if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
    }
  }, []);
  return (
    <Tabs.Root value={activeTab} onValueChange={handleValueChange} className="gap-0 max-md:contents">
      <Tabs.List
        className="hud-view-tabs inline-flex items-center gap-0.5 rounded-[7px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--tab-track-bg)] p-[3px] max-md:fixed max-md:inset-x-0 max-md:bottom-0 max-md:z-[150] max-md:grid max-md:min-h-16 max-md:w-full max-md:grid-cols-7 max-md:rounded-none max-md:border-0 max-md:border-t-[0.5px] max-md:border-solid max-md:border-t-[var(--ae-glass-hairline)] max-md:bg-[var(--ae-glass-card)] max-md:px-1.5 max-md:pt-1 max-md:pb-[calc(4px+env(safe-area-inset-bottom,0px))] max-md:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] max-md:backdrop-blur-[16px]"
        aria-label="Command Center Views"
      >
        {TABS.map((tab) => (
          <TabButton key={tab.id} tab={tab} />
        ))}
      </Tabs.List>
    </Tabs.Root>
  );
});
