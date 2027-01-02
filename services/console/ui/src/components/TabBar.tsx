import { Badge, cn, Icon, type IconName, StatusDot, Tabs, Tooltip } from '@aerial/ui';
import { memo, useCallback } from 'react';
import { buildsBadgeCount, memoryBadgeCount, schedulesBadgeCount, tasksBadgeCount } from '../store/selectors';
import { type ConsoleState, type TabId, useConsoleStore } from '../store/store';

interface TabMeta {
  readonly id: TabId;
  readonly label: string;
  readonly icon: IconName;
  /** Badge count selector; `null` for tabs without a badge (telemetry, docket). */
  readonly badge: ((state: ConsoleState) => number) | null;
}

// Tab order, labels, and badges for the primary Console tabs.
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

const isTabId = (value: unknown): value is TabId =>
  typeof value === 'string' && TABS.some((t) => t.id === value);

/**
 * One tab trigger, subscribed to just its own `active` flag and badge count (both primitives),
 * so a poll re-renders at most the affected tab.
 */
const TabButton = memo(function TabButton({
  tab,
  mobile,
  collapsed,
}: {
  readonly tab: TabMeta;
  readonly mobile: boolean;
  readonly collapsed: boolean;
}) {
  const active = useConsoleStore((s) => s.ui.activeTab === tab.id);
  const count = useConsoleStore(tab.badge ?? noBadge);
  const collapsedTitle = count === null ? tab.label : `${tab.label} (${count})`;

  const tabElement = (
    <Tabs.Tab
      value={tab.id}
      id={tabButtonId(tab.id, mobile)}
      aria-controls={tabPanelId(tab.id)}
      onClick={() => {
        if (active && window.scrollY !== 0) {
          window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
        }
      }}
      {...(mobile ? { style: { minHeight: '44px' } } : {})}
      className={cn(
        mobile
          ? 'min-w-0 flex-col gap-0.5'
          : collapsed
            ? 'w-full justify-center gap-0'
            : 'w-full justify-start',
      )}
    >
      {mobile ? (
        <>
          <span className="inline-flex max-w-full items-center justify-center gap-0.5">
            <Icon name={tab.icon} size={12} />
            {count === null ? null : (
              <Badge
                tone={active ? 'accent' : 'neutral'}
                title={count >= 1000 ? String(count) : undefined}
              >
                {formatCompactBadge(count)}
              </Badge>
            )}
          </span>
          <span className="max-w-full truncate">{tab.label}</span>
        </>
      ) : (
        <>
          <Icon name={tab.icon} size={14} />
          <span className={collapsed ? 'sr-only' : 'min-w-0 flex-1 truncate text-left'}>{tab.label}</span>
          {count === null ? null : (
            <Badge
              tone={active ? 'accent' : 'neutral'}
              className={collapsed ? 'sr-only' : 'ml-auto shrink-0'}
            >
              {count}
            </Badge>
          )}
          {collapsed && count !== null && count > 0 ? (
            <StatusDot tone="accent" className="absolute top-1.5 right-1.5" />
          ) : null}
        </>
      )}
    </Tabs.Tab>
  );

  if (!mobile && collapsed) {
    return (
      <Tooltip.Root>
        <Tooltip.Trigger render={tabElement} />
        <Tooltip.Portal>
          <Tooltip.Positioner side="right" sideOffset={8}>
            <Tooltip.Popup>{collapsedTitle}</Tooltip.Popup>
          </Tooltip.Positioner>
        </Tooltip.Portal>
      </Tooltip.Root>
    );
  }

  return tabElement;
});

export interface TabBarProps {
  /** Renders the fixed mobile bottom nav (must mount outside header backdrop-blur/contain). */
  readonly mobile?: boolean;
  /** Collapses the vertical desktop rail nav to centered icons with title tooltips. */
  readonly collapsed?: boolean;
}

export const TabBar = memo(function TabBar({ mobile = false, collapsed = false }: TabBarProps) {
  const activeTab = useConsoleStore((s) => s.ui.activeTab);
  const handleValueChange = useCallback((value: unknown) => {
    if (!isTabId(value)) return;
    useConsoleStore.getState().setActiveTab(value);
    if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
  }, []);

  if (mobile) {
    return (
      <div className="safe-pb fixed inset-x-0 bottom-0 z-[var(--ae-z-header)] w-full border-t border-border bg-surface md:hidden">
        <div className="w-full px-2 py-1">
          <Tabs.Root
            value={activeTab}
            onValueChange={handleValueChange}
            orientation="horizontal"
            size="sm"
            className="w-full gap-0"
          >
            <Tabs.List
              activateOnFocus
              aria-label="Command Center Views (Mobile)"
              style={{ height: 'auto' }}
              className="grid w-full grid-cols-6"
            >
              {TABS.map((tab) => (
                <TabButton key={tab.id} tab={tab} mobile collapsed={false} />
              ))}
              <Tabs.Indicator />
            </Tabs.List>
          </Tabs.Root>
        </div>
      </div>
    );
  }

  return (
    <Tabs.Root
      value={activeTab}
      onValueChange={handleValueChange}
      orientation="vertical"
      size="sm"
      className="w-full min-w-0 gap-0 max-md:hidden"
    >
      <Tabs.List
        id="command-rail-nav"
        activateOnFocus
        aria-label="Command Center Views"
        className="w-full min-w-0"
      >
        {TABS.map((tab) => (
          <TabButton key={tab.id} tab={tab} mobile={false} collapsed={collapsed} />
        ))}
        <Tabs.Indicator />
      </Tabs.List>
    </Tabs.Root>
  );
});
