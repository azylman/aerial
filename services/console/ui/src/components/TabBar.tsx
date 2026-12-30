import { cn, StatusDot } from '@aerial/ui';
import { type KeyboardEvent, memo, useCallback } from 'react';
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

const TAB_BUTTON_BASE_CLASS =
  'view-tab-btn relative z-[1] inline-flex shrink-0 cursor-pointer items-center justify-center whitespace-nowrap font-sans font-medium text-ink-muted no-underline select-none transition-colors duration-150 ease-out hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset motion-reduce:transition-none';

/**
 * One button per tab, each subscribed to just its own `active` flag and badge count (both
 * primitives), so a tab switch re-renders two buttons and a poll re-renders at most one.
 */
const TabButton = memo(function TabButton({
  tab,
  mobile,
  collapsed,
  onSelect,
}: {
  readonly tab: TabMeta;
  readonly mobile: boolean;
  readonly collapsed: boolean;
  readonly onSelect: (id: TabId) => void;
}) {
  const active = useConsoleStore((s) => s.ui.activeTab === tab.id);
  const count = useConsoleStore(tab.badge ?? noBadge);
  const collapsedTitle = count === null ? tab.label : `${tab.label} (${count})`;
  return (
    <button
      type="button"
      role="tab"
      aria-selected={active}
      tabIndex={active ? 0 : -1}
      id={tabButtonId(tab.id, mobile)}
      aria-controls={tabPanelId(tab.id)}
      {...(!mobile && collapsed ? { title: collapsedTitle } : {})}
      className={cn(
        TAB_BUTTON_BASE_CLASS,
        mobile
          ? 'min-h-12 min-w-0 flex-col gap-[3px] rounded-md px-0.5 py-1 text-[0.65rem]'
          : collapsed
            ? 'h-10 w-full gap-0 rounded-lg px-0 py-0 text-[0.8125rem]'
            : 'h-auto min-h-9 w-full justify-start gap-2.5 rounded-lg px-2.5 py-2 text-[0.8125rem]',
        active
          ? mobile
            ? 'active bg-surface-elevated text-ink'
            : 'active bg-surface-elevated text-ink shadow-[inset_2px_0_0_var(--ae-accent)]'
          : 'hover:bg-surface-elevated/60',
      )}
      onClick={() => onSelect(tab.id)}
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
                  'tab-badge rounded-sm px-[3px] py-px font-mono text-[0.5625rem] font-semibold leading-[1.1] whitespace-nowrap tabular-nums',
                  active
                    ? 'bg-surface text-ink'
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
          <span className="tab-icon inline-flex shrink-0 leading-none">
            <Icon name={tab.icon} />
          </span>
          <span className={collapsed ? 'sr-only' : 'min-w-0 flex-1 truncate text-left'}>{tab.label}</span>
          {count === null ? null : (
            <span
              className={cn(
                'tab-badge',
                collapsed
                  ? 'sr-only'
                  : 'ml-auto shrink-0 rounded-sm px-[5px] py-[1px] font-mono text-[0.7rem] font-semibold tabular-nums',
                !collapsed &&
                  (active
                    ? 'bg-surface text-ink'
                    : 'bg-[var(--ae-glass-inset)] text-ink-muted'),
              )}
            >
              {count}
            </span>
          )}
          {collapsed && count !== null && count > 0 ? (
            <StatusDot
              tone="accent"
              size="xs"
              className="tab-badge-dot absolute top-1.5 right-1.5"
            />
          ) : null}
        </>
      )}
    </button>
  );
});

export interface TabBarProps {
  /** Renders the fixed mobile bottom nav (must mount outside header backdrop-blur/contain). */
  readonly mobile?: boolean;
  /** Collapses the vertical desktop rail nav to centered icons with title tooltips. */
  readonly collapsed?: boolean;
}

export const TabBar = memo(function TabBar({ mobile = false, collapsed = false }: TabBarProps) {
  const selectTab = useCallback((id: TabId) => {
    useConsoleStore.getState().setActiveTab(id);
    if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
  }, []);

  const handleKeyDown = useCallback(
    (event: KeyboardEvent<HTMLDivElement>) => {
      if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
      const prevKey = mobile ? 'ArrowLeft' : 'ArrowUp';
      const nextKey = mobile ? 'ArrowRight' : 'ArrowDown';
      const activeTab = useConsoleStore.getState().ui.activeTab;
      const idx = TABS.findIndex((t) => t.id === activeTab);
      let nextIdx = -1;
      if (event.key === nextKey) nextIdx = (idx + 1) % TABS.length;
      else if (event.key === prevKey) nextIdx = (idx - 1 + TABS.length) % TABS.length;
      else if (event.key === 'Home') nextIdx = 0;
      else if (event.key === 'End') nextIdx = TABS.length - 1;
      if (nextIdx === -1) return;
      const targetTab = TABS[nextIdx];
      if (!targetTab) return;
      event.preventDefault();
      selectTab(targetTab.id);
      document.getElementById(tabButtonId(targetTab.id, mobile))?.focus();
    },
    [mobile, selectTab],
  );

  return (
    <div className={mobile ? 'flex min-w-0 flex-col md:hidden' : 'flex w-full min-w-0 flex-col max-md:hidden'}>
      <div
        role="tablist"
        aria-orientation={mobile ? 'horizontal' : 'vertical'}
        id={mobile ? undefined : 'command-rail-nav'}
        onKeyDown={handleKeyDown}
        className={
          mobile
            ? 'hud-view-tabs hud-view-tabs-mobile fixed inset-x-0 bottom-0 z-[150] grid min-h-16 w-full grid-cols-6 border-0 border-t-[0.5px] border-solid border-t-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-1.5 pt-1 pb-[calc(4px+env(safe-area-inset-bottom,0px))] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] md:hidden'
            : 'hud-view-tabs relative flex w-full flex-col items-stretch gap-1'
        }
        aria-label={mobile ? 'Command Center Views (Mobile)' : 'Command Center Views'}
      >
        {TABS.map((tab) => (
          <TabButton
            key={tab.id}
            tab={tab}
            mobile={mobile}
            collapsed={mobile ? false : collapsed}
            onSelect={selectTab}
          />
        ))}
      </div>
    </div>
  );
});
