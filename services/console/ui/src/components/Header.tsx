import { AppHeader, Badge, type BadgeTone, BrandMark, Button, cn, Heading, Icon, Separator, Sidebar, Text, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, type ReactNode, useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import { getAgentPaletteIndex } from '../lib/formatters';
import { type PermetTone, permetScore } from '../store/selectors';
import { useConsoleStore } from '../store/store';
import { TabBar, TABS } from './TabBar';
import { ThemeToggle } from './ThemeToggle';

export { ThemeToggle };

export const RAIL_COLLAPSED_STORAGE_KEY = 'aerial_console_rail_collapsed';

export function readRailCollapsed(): boolean {
  try {
    return window.localStorage.getItem(RAIL_COLLAPSED_STORAGE_KEY) === 'true';
  } catch {
    return false;
  }
}

export function writeRailCollapsed(collapsed: boolean): void {
  try {
    window.localStorage.setItem(RAIL_COLLAPSED_STORAGE_KEY, collapsed ? 'true' : 'false');
  } catch {
    // Storage write may fail in restricted or private browsing contexts.
  }
}

const DESKTOP_MEDIA_QUERY = '(min-width: 48rem)';

function subscribeDesktopQuery(listener: () => void): () => void {
  if (typeof window.matchMedia !== 'function') return () => undefined;
  const mq = window.matchMedia(DESKTOP_MEDIA_QUERY);
  if (typeof mq?.addEventListener !== 'function') return () => undefined;
  mq.addEventListener('change', listener);
  return () => mq.removeEventListener('change', listener);
}

function getDesktopSnapshot(): boolean {
  if (typeof window.matchMedia !== 'function') return true;
  return window.matchMedia(DESKTOP_MEDIA_QUERY).matches;
}

export function useIsDesktop(): boolean {
  return useSyncExternalStore(subscribeDesktopQuery, getDesktopSnapshot, () => true);
}

const TONE_BADGE_TONE: Readonly<Record<PermetTone, BadgeTone>> = {
  idle: 'neutral',
  optimal: 'ok',
  stable: 'warn',
  warning: 'danger',
};

export interface PermetGaugeProps {
  readonly compact?: boolean;
  readonly className?: string;
}

export const PermetGauge = memo(function PermetGauge({ compact = false, className }: PermetGaugeProps) {
  const services = useConsoleStore((s) => s.status.cluster.data?.services ?? null);
  const score = useMemo(() => permetScore(services), [services]);
  return (
    <Badge
      role="status"
      aria-live="polite"
      tone={TONE_BADGE_TONE[score.tone]}
      dot={score.tone === 'warning' ? 'pulse' : true}
      title={score.label}
      className={cn(compact && 'justify-center gap-0', className)}
    >
      <span
        id="permet-score-val"
        className={compact ? 'sr-only' : 'truncate'}
      >
        {score.label}
      </span>
    </Badge>
  );
});

const DEFAULT_AGENTS = ['all', 'aerial'] as const;

export interface AgentSelectorProps {
  readonly mobile?: boolean;
}

export const AgentSelector = memo(function AgentSelector({ mobile = false }: AgentSelectorProps) {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const setSelectedAgent = useConsoleStore((s) => s.setSelectedAgent);
  const configured = useConsoleStore((s) => s.status.cluster.data?.configured_agents);

  const agents = useMemo(() => {
    if (configured && configured.length > 0) {
      const list = ['all', ...configured.map((a) => a.toLowerCase())];
      return Array.from(new Set(list));
    }
    return DEFAULT_AGENTS;
  }, [configured]);

  const groupValue = useMemo(() => [selectedAgent], [selectedAgent]);

  return (
    <ToggleGroup
      variant="segmented"
      size="sm"
      touchTarget={mobile}
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0];
        if (value !== undefined) setSelectedAgent(value);
      }}
      aria-label="Agent Selector"
    >
      {agents.map((agent) => {
        const label = agent === 'all' ? 'All' : agent.charAt(0).toUpperCase() + agent.slice(1);
        const palette = getAgentPaletteIndex(agent);
        return (
          <Toggle
            key={agent}
            value={agent}
            variant="segmented"
            size="sm"
            data-agent={agent}
            {...(palette >= 0 ? { 'data-agent-palette': String(palette) } : {})}
          >
            {label}
          </Toggle>
        );
      })}
    </ToggleGroup>
  );
});

const WorkspaceTitle = memo(function WorkspaceTitle() {
  const activeTab = useConsoleStore((s) => s.ui.activeTab);
  const title = TABS.find((t) => t.id === activeTab)?.label ?? 'Overview';
  return (
    <Heading level={1} size="md" truncate className="min-w-0">
      {title}
    </Heading>
  );
});

export interface CommandRailProps {
  readonly collapsed: boolean;
  readonly onToggle: () => void;
}

export const CommandRail = memo(function CommandRail({ collapsed, onToggle }: CommandRailProps) {
  return (
    <Sidebar
      id="command-rail"
      side="left"
      width="sm"
      collapsed={collapsed}
      sticky
      aria-label="Command Rail"
    >
      <div
        className={cn(
          'flex shrink-0',
          collapsed ? 'flex-col items-center gap-2 px-2 py-3' : 'h-14 items-center justify-between gap-2 px-3.5',
        )}
      >
        <div
          className={cn('flex min-w-0 items-center', collapsed ? 'justify-center' : 'gap-2.5')}
          {...(collapsed ? { title: 'Aerial Console' } : {})}
        >
          <BrandMark size="sm" />
          <Text
            as="span"
            size="sm"
            weight="bold"
            truncate
            className={cn('min-w-0 whitespace-nowrap', collapsed && 'sr-only')}
          >
            Aerial Console
          </Text>
        </div>
        <Button
          iconOnly
          touchTarget
          id="command-rail-toggle"
          variant="ghost"
          size="sm"
          aria-controls="command-rail-nav"
          aria-expanded={!collapsed}
          aria-label={collapsed ? 'Expand navigation rail' : 'Collapse navigation rail'}
          title={collapsed ? 'Expand navigation rail' : 'Collapse navigation rail'}
          onClick={onToggle}
        >
          <Icon name={collapsed ? 'chevron-right' : 'chevron-left'} size={14} />
        </Button>
      </div>

      <Separator />

      <div className={cn('min-h-0 flex-1 overflow-y-auto overscroll-contain', collapsed ? 'px-2 py-2.5' : 'px-2.5 py-2.5')}>
        <TabBar collapsed={collapsed} />
      </div>

      <Separator />

      <div
        className={cn(
          'flex shrink-0 flex-col gap-2',
          collapsed ? 'items-center px-2 py-3' : 'p-3',
        )}
      >
        <PermetGauge
          compact={collapsed}
          {...(collapsed ? {} : { className: 'w-full justify-start' })}
        />
        <ThemeToggle />
      </div>
    </Sidebar>
  );
});

export interface WorkspaceHeaderProps {
  readonly mobile?: boolean;
}

export const WorkspaceHeader = memo(function WorkspaceHeader({ mobile = false }: WorkspaceHeaderProps) {
  if (mobile) {
    return (
      <AppHeader sticky maxWidth="full">
        <div className="flex w-full min-w-0 flex-wrap items-center justify-between gap-2 py-2">
          <div className="flex min-w-0 items-center gap-2.5">
            <BrandMark size="sm" />
            <Heading level={1} size="sm" truncate className="min-w-0 whitespace-nowrap">
              Aerial Console
            </Heading>
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <AgentSelector mobile />
            <PermetGauge />
            <ThemeToggle />
          </div>
        </div>
      </AppHeader>
    );
  }
  return (
    <AppHeader sticky maxWidth="full">
      <div className="flex w-full items-center justify-between gap-4">
        <WorkspaceTitle />
        <AgentSelector />
      </div>
    </AppHeader>
  );
});

export interface HeaderProps {
  readonly children?: ReactNode;
}

/**
 * The Console shell. It subscribes to no store slice itself: the rail nav buttons, gauge,
 * workspace title, and agent selector each select their own slice, so the shell never cascades
 * re-renders on polls or tab switches.
 */
export const Header = memo(function Header({ children }: HeaderProps) {
  const isDesktop = useIsDesktop();
  const [collapsed, setCollapsed] = useState<boolean>(() => readRailCollapsed());

  const handleToggle = useCallback(() => {
    setCollapsed((prev) => {
      const next = !prev;
      writeRailCollapsed(next);
      return next;
    });
  }, []);

  return (
    <div
      className={cn(
        'relative flex min-h-dvh w-full',
        isDesktop ? 'flex-row' : 'flex-col',
      )}
    >
      {isDesktop ? <CommandRail collapsed={collapsed} onToggle={handleToggle} /> : null}
      <div className="flex min-w-0 flex-1 flex-col">
        <WorkspaceHeader mobile={!isDesktop} />
        <main className="relative min-w-0 flex-1">{children}</main>
      </div>
    </div>
  );
});
