import { Badge, cn, StatusDot, Tabs } from '@aerial/ui';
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

/**
 * One tab trigger, each subscribed to just its own `active` flag and badge count (both
 * primitives), so a tab switch re-renders two tabs and a poll re-renders at most one.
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
    <Tabs.Tab
      value={tab.id}
      id={tabButtonId(tab.id, mobile)}
      aria-controls={tabPanelId(tab.id)}
      {...(!mobile && collapsed ? { title: collapsedTitle } : {})}
      className={cn(
        'view-tab-btn',
        active && 'active',
        mobile
          ? 'min-w-0'
          : collapsed
            ? 'w-full justify-center gap-0'
            : 'w-full',
      )}
      onClick={() => onSelect(tab.id)}
    >
      {mobile ? (
        <>
          <span className="inline-flex max-w-full items-center justify-center gap-0.5 leading-none">
            <span className="tab-icon inline-flex shrink-0 leading-none">
              <Icon name={tab.icon} size={12} />
            </span>
            {count === null ? null : (
              <Badge
                tone={active ? 'accent' : 'neutral'}
                size="xs"
                shape="square"
                title={count >= 1000 ? String(count) : undefined}
                className="tab-badge"
              >
                {formatCompactBadge(count)}
              </Badge>
            )}
          </span>
          <span className="max-w-full truncate leading-tight tracking-tight">{tab.label}</span>
        </>
      ) : (
        <>
          <span className="tab-icon inline-flex shrink-0 leading-none">
            <Icon name={tab.icon} />
          </span>
          <span className={collapsed ? 'sr-only' : 'min-w-0 flex-1 truncate text-left'}>{tab.label}</span>
          {count === null ? null : (
            <Badge
              tone={active ? 'accent' : 'neutral'}
              size="xs"
              shape="square"
              className={cn('tab-badge', collapsed ? 'sr-only' : 'ml-auto shrink-0')}
            >
              {count}
            </Badge>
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
    </Tabs.Tab>
  );
});

export interface TabBarProps {
  /** Renders the fixed mobile bottom nav (must mount outside header backdrop-blur/contain). */
  readonly mobile?: boolean;
  /** Collapses the vertical desktop rail nav to centered icons with title tooltips. */
  readonly collapsed?: boolean;
}

export const TabBar = memo(function TabBar({ mobile = false, collapsed = false }: TabBarProps) {
  const activeTab = useConsoleStore((s) => s.ui.activeTab);
  const selectTab = useCallback((id: TabId) => {
    useConsoleStore.getState().setActiveTab(id);
    if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
  }, []);

  const handleValueChange = useCallback(
    (next: unknown) => {
      if (typeof next === 'string') {
        selectTab(next as TabId);
      }
    },
    [selectTab],
  );

  return (
    <Tabs.Root
      value={activeTab}
      orientation={mobile ? 'horizontal' : 'vertical'}
      size={mobile ? 'sm' : 'md'}
      onValueChange={handleValueChange}
      className={mobile ? 'flex min-w-0 flex-col md:hidden' : 'flex w-full min-w-0 flex-col max-md:hidden'}
    >
      <Tabs.List
        variant={mobile ? 'bottom-bar' : 'rail'}
        activateOnFocus
        id={mobile ? undefined : 'command-rail-nav'}
        className={
          mobile
            ? 'hud-view-tabs hud-view-tabs-mobile grid w-full grid-cols-6 md:hidden'
            : 'hud-view-tabs w-full'
        }
        aria-label={mobile ? 'Command Center Views (Mobile)' : 'Command Center Views'}
      >
        <Tabs.Indicator />
        {TABS.map((tab) => (
          <TabButton
            key={tab.id}
            tab={tab}
            mobile={mobile}
            collapsed={mobile ? false : collapsed}
            onSelect={selectTab}
          />
        ))}
      </Tabs.List>
    </Tabs.Root>
  );
});
