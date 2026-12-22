import { memo } from 'react';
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

export const tabButtonId = (tab: TabId): string => `tab-${tab}-btn`;
export const tabPanelId = (tab: TabId): string => `${tab}-view`;

const noBadge = (): null => null;

/**
 * One button per tab, each subscribed to just its own `active` flag and badge count (both
 * primitives), so a tab switch re-renders two buttons and a poll re-renders at most one.
 */
const TabButton = memo(function TabButton({ tab }: { readonly tab: TabMeta }) {
  const active = useConsoleStore((s) => s.ui.activeTab === tab.id);
  const count = useConsoleStore(tab.badge ?? noBadge);
  const setActiveTab = useConsoleStore((s) => s.setActiveTab);
  return (
    <button
      type="button"
      className={active ? 'view-tab-btn active' : 'view-tab-btn'}
      id={tabButtonId(tab.id)}
      role="tab"
      aria-selected={active}
      aria-controls={tabPanelId(tab.id)}
      onClick={() => {
        setActiveTab(tab.id);
        if (window.scrollY !== 0) window.scrollTo({ top: 0, left: 0, behavior: 'instant' });
      }}
    >
      <span className="tab-icon">
        <Icon name={tab.icon} />
      </span>
      <span>{tab.label}</span>
      {count === null ? null : <span className="tab-badge">{count}</span>}
    </button>
  );
});

export const TabBar = memo(function TabBar() {
  return (
    <nav className="hud-view-tabs" role="tablist" aria-label="Command Center Views">
      {TABS.map((tab) => (
        <TabButton key={tab.id} tab={tab} />
      ))}
    </nav>
  );
});
