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
];

const TAB_ID_SET: ReadonlySet<string> = new Set(TABS.map((t) => t.id));
const isTabId = (value: unknown): value is TabId => typeof value === 'string' && TAB_ID_SET.has(value);

export const tabButtonId = (tab: TabId, mobile = false): string =>
  mobile ? `tab-${tab}-btn-mobile` : `tab-${tab}-btn`;
export const tabPanelId = (tab: TabId): string => `${tab}-view`;

/** Formats large badge counts compactly for mobile bottom navigation (e.g. 27842 -> "27.8k"). */
export function formatCompactBadge(count: number): string {
  if (count >= 1_000_000) {
    const value = count / 1_000_000;
    return `${value >= 100 ? Math.round(value) : value.toFixed(1).replace(/\.0$/, '')}m`;
  }
  if (count >= 1000) {
    const value = count / 1000;
    return `${value >= 100 ? Math.round(value) : value.toFixed(1).replace(/\.0$/, '')}k`;
  }
  return String(count);
}

const noBadge = (): null => null;
const selectActiveTab = (s: ConsoleState): TabId => s.ui.activeTab;

/**
 * One button per tab, each subscribed to just its own `active` flag and badge count (both
 * primitives), so a tab switch re-renders two buttons and a poll re-renders at most one.
 */
const TabButton = memo(function TabButton({ tab, mobile }: { readonly tab: TabMeta; readonly mobile: boolean }) {
  const active = useConsoleStore((s) => s.ui.activeTab === tab.id);
  const count = useConsoleStore(tab.badge ?? noBadge);
  const setActiveTab = useConsoleStore((s) => s.setActiveTab);
  return (
    <Tabs.Tab
      value={tab.id}
      id={tabButtonId(tab.id, mobile)}
      aria-controls={tabPanelId(tab.id)}
      className={cn(
        'view-tab-btn relative inline-flex cursor-pointer items-center justify-center border-none font-[family-name:var(--font-main)] font-medium no-underline transition-[background-color,border-color,color,box-shadow] duration-150 ease-out motion-reduce:transition-none',
        mobile
          ? 'min-h-12 min-w-0 flex-col gap-[3px] rounded-[6px] px-0.5 py-1 text-[0.65rem]'
          : 'h-auto min-h-7 gap-1.5 rounded-[5px] px-2.5 py-1 text-[0.8rem]',
        active
          ? mobile
            ? 'active bg-[var(--tab-active-bg)] text-[var(--tab-active-fg)] shadow-none'
            : 'active bg-[var(--tab-active-bg)] text-[var(--tab-active-fg)] shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
          : 'bg-transparent text-ink-muted hover:bg-[var(--tab-hover-bg)] hover:text-ink',
      )}
      onClick={() => {
        setActiveTab(tab.id);
        if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
      }}
    >
      {mobile ? (
        <>
          <span className="inline-flex max-w-full items-center justify-center gap-0.5 leading-none">
            <span className="tab-icon inline-flex shrink-0 leading-none">
              <Icon name={tab.icon} />
            </span>
            {count === null ? null : (
              <span
                title={count >= 1000 ? String(count) : undefined}
                className={cn(
                  'tab-badge rounded-[4px] px-[3px] py-px font-[family-name:var(--font-mono)] text-[0.5625rem] font-semibold leading-[1.1] whitespace-nowrap tabular-nums',
                  active
                    ? 'bg-[var(--tab-track-bg)] text-[var(--tab-active-fg)]'
                    : 'bg-[var(--ae-glass-inset)] text-ink-muted',
                )}
              >
                {formatCompactBadge(count)}
              </span>
            )}
          </span>
          <span className="max-w-full truncate leading-tight">{tab.label}</span>
        </>
      ) : (
        <>
          <span className="tab-icon inline-flex leading-none">
            <Icon name={tab.icon} />
          </span>
          <span>{tab.label}</span>
          {count === null ? null : (
            <span
              className={cn(
                'tab-badge rounded-[4px] px-[5px] py-[1px] font-[family-name:var(--font-mono)] text-[0.7rem] font-semibold tabular-nums',
                active
                  ? 'bg-[var(--tab-track-bg)] text-[var(--tab-active-fg)]'
                  : 'bg-[var(--ae-glass-inset)] text-ink-muted',
              )}
            >
              {count}
            </span>
          )}
        </>
      )}
    </Tabs.Tab>
  );
});

export interface TabBarProps {
  /** Renders the fixed mobile bottom nav (must mount outside header backdrop-blur/contain). */
  readonly mobile?: boolean;
}

export const TabBar = memo(function TabBar({ mobile = false }: TabBarProps) {
  const activeTab = useConsoleStore(selectActiveTab);
  const handleValueChange = useCallback((value: unknown) => {
    if (isTabId(value)) {
      useConsoleStore.getState().setActiveTab(value);
      if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
    }
  }, []);
  return (
    <Tabs.Root value={activeTab} onValueChange={handleValueChange} className={mobile ? 'gap-0 md:hidden' : 'gap-0 max-md:hidden'}>
      <Tabs.List
        className={
          mobile
            ? 'hud-view-tabs hud-view-tabs-mobile fixed inset-x-0 bottom-0 z-[150] grid min-h-16 w-full grid-cols-6 rounded-none border-0 border-t-[0.5px] border-solid border-t-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-1.5 pt-1 pb-[calc(4px+env(safe-area-inset-bottom,0px))] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] md:hidden'
            : 'hud-view-tabs inline-flex items-center gap-0.5 rounded-[7px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--tab-track-bg)] p-[3px]'
        }
        aria-label={mobile ? 'Command Center Views (Mobile)' : 'Command Center Views'}
      >
        {TABS.map((tab) => (
          <TabButton key={tab.id} tab={tab} mobile={mobile} />
        ))}
      </Tabs.List>
    </Tabs.Root>
  );
});
