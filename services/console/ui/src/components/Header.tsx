import { cn, IconButton, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, type ReactNode, useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import { getAgentPaletteIndex } from '../lib/formatters';
import { type PermetTone, permetScore } from '../store/selectors';
import { useConsoleStore } from '../store/store';
import { BrandMark } from './BrandMark';
import { Icon } from './Icon';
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

const DESKTOP_MEDIA_QUERY = '(min-width: 768px)';

function subscribeDesktopQuery(listener: () => void): () => void {
  if (typeof window.matchMedia !== 'function') return () => undefined;
  const mq = window.matchMedia(DESKTOP_MEDIA_QUERY);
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

const TONE_COLOR: Readonly<Record<PermetTone, string | undefined>> = {
  idle: undefined,
  optimal: 'var(--accent-emerald)',
  stable: 'var(--accent-amber)',
  warning: 'var(--accent-crimson)',
};

const TONE_DOT_CLASS: Readonly<Record<PermetTone, string>> = {
  idle: 'healthy',
  optimal: 'healthy',
  stable: 'degraded',
  warning: 'down',
};

const TONE_TEXT_CLASS: Readonly<Record<PermetTone, string>> = {
  idle: 'text-ink-muted',
  optimal: 'text-ok',
  stable: 'text-warn',
  warning: 'text-danger',
};

export interface PermetGaugeProps {
  readonly compact?: boolean;
  readonly className?: string;
}

export const PermetGauge = memo(function PermetGauge({ compact = false, className }: PermetGaugeProps) {
  const services = useConsoleStore((s) => s.status.cluster.data?.services ?? null);
  const score = useMemo(() => permetScore(services), [services]);
  const color = TONE_COLOR[score.tone];
  return (
    <div
      title={score.label}
      className={cn(
        'permet-gauge status-pill inline-flex items-center rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] font-[family-name:var(--font-mono)] text-[11px] font-semibold leading-none whitespace-nowrap text-ink',
        compact ? 'size-9 justify-center gap-0 p-0' : 'gap-1.5 px-2.5 py-1.5',
        className,
      )}
    >
      <span className={cn('pulse-dot shrink-0', TONE_DOT_CLASS[score.tone])} />
      <span
        id="permet-score-val"
        className={cn(
          'permet-val tabular-nums',
          score.tone,
          compact ? 'sr-only' : cn('truncate', TONE_TEXT_CLASS[score.tone]),
        )}
        style={color === undefined ? undefined : { color }}
      >
        {score.label}
      </span>
    </div>
  );
});

const DEFAULT_AGENTS = ['all', 'aerial'] as const;

export const AgentSelector = memo(function AgentSelector() {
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
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0];
        if (value !== undefined) setSelectedAgent(value);
      }}
      className="agent-selector-bar inline-flex items-center gap-0.5 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] p-0.5"
      aria-label="Agent Selector"
    >
      {agents.map((agent) => {
        const isSelected = selectedAgent === agent;
        const label = agent === 'all' ? 'All' : agent.charAt(0).toUpperCase() + agent.slice(1);
        const palette = getAgentPaletteIndex(agent);
        return (
          <Toggle
            key={agent}
            value={agent}
            variant="segmented"
            size="sm"
            className={cn(
              'agent-pill h-auto min-h-6 cursor-pointer rounded-full border-none px-[9px] py-[3px] font-[family-name:var(--font-mono)] text-[11px] font-semibold leading-none whitespace-nowrap shadow-none transition-[background-color,color,box-shadow] duration-150 ease-out motion-reduce:transition-none',
              isSelected
                ? 'active bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_2px_rgba(0,0,0,0.08)] data-[pressed]:border-transparent data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
                : 'bg-transparent text-ink-muted hover:bg-[var(--tab-hover-bg)] hover:text-ink',
            )}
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
    <h1 className="m-0 min-w-0 truncate font-[family-name:var(--font-heading)] text-[17px] font-bold tracking-[-0.015em] text-ink">
      {title}
    </h1>
  );
});

export interface CommandRailProps {
  readonly collapsed: boolean;
  readonly onToggle: () => void;
}

export const CommandRail = memo(function CommandRail({ collapsed, onToggle }: CommandRailProps) {
  return (
    <aside
      id="command-rail"
      aria-label="Command Rail"
      data-collapsed={collapsed ? 'true' : 'false'}
      className={cn(
        'command-rail sticky top-0 z-[100] flex h-dvh shrink-0 flex-col border-0 border-r-[0.5px] border-solid border-r-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] transition-[width] duration-200 ease-out [contain:layout_style] motion-reduce:transition-none',
        collapsed ? 'w-[68px]' : 'w-[236px]',
      )}
    >
      <div
        className={cn(
          'flex shrink-0 border-0 border-b-[0.5px] border-solid border-b-[var(--ae-glass-hairline)]',
          collapsed ? 'flex-col items-center gap-2 px-2 py-3' : 'h-[54px] items-center justify-between gap-2 px-3.5',
        )}
      >
        <div
          className={cn('brand-block flex min-w-0 items-center', collapsed ? 'justify-center' : 'gap-2.5')}
          {...(collapsed ? { title: 'Aerial Console' } : {})}
        >
          <BrandMark />
          <span
            className={cn(
              'm-0 min-w-0 truncate whitespace-nowrap font-[family-name:var(--font-heading)] text-[14px] font-bold tracking-[-0.01em] text-ink',
              collapsed && 'sr-only',
            )}
          >
            Aerial Console
          </span>
        </div>
        <IconButton
          id="command-rail-toggle"
          variant="ghost"
          size="sm"
          aria-controls="command-rail-nav"
          aria-expanded={!collapsed}
          aria-label={collapsed ? 'Expand navigation rail' : 'Collapse navigation rail'}
          title={collapsed ? 'Expand navigation rail' : 'Collapse navigation rail'}
          onClick={onToggle}
        >
          <Icon
            name="chevron-right"
            size={14}
            className={cn(
              'transition-transform duration-150 ease-out motion-reduce:transition-none',
              !collapsed && 'rotate-180',
            )}
          />
        </IconButton>
      </div>

      <div className={cn('min-h-0 flex-1 overflow-y-auto overscroll-contain', collapsed ? 'px-2 py-2.5' : 'px-2.5 py-2.5')}>
        <TabBar collapsed={collapsed} />
      </div>

      <div
        className={cn(
          'rail-footer flex shrink-0 flex-col gap-2 border-0 border-t-[0.5px] border-solid border-t-[var(--ae-glass-hairline)]',
          collapsed ? 'items-center px-2 py-3' : 'p-3',
        )}
      >
        <PermetGauge
          compact={collapsed}
          {...(collapsed ? {} : { className: 'w-full justify-start rounded-[8px] px-2.5 py-2' })}
        />
        <ThemeToggle
          className={
            collapsed
              ? 'size-9 justify-center rounded-[8px] p-0 [&_.theme-toggle-label]:hidden'
              : 'w-full justify-start rounded-[8px] px-2.5 py-2'
          }
        />
      </div>
    </aside>
  );
});

export interface WorkspaceHeaderProps {
  readonly mobile?: boolean;
}

export const WorkspaceHeader = memo(function WorkspaceHeader({ mobile = false }: WorkspaceHeaderProps) {
  if (mobile) {
    return (
      <header className="hud-header workspace-utility-bar sticky top-0 z-[100] mb-0 min-h-0 w-full shrink-0 rounded-none border-0 border-b-[0.5px] border-solid border-b-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-3 py-2 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] [contain:layout_style]">
        <div className="hud-header-inner flex w-full flex-wrap items-center justify-between gap-2">
          <div className="brand-block flex min-w-0 items-center gap-2.5">
            <BrandMark />
            <h1 className="m-0 whitespace-nowrap font-[family-name:var(--font-heading)] text-[14px] font-bold tracking-[-0.01em] text-ink">
              Aerial Console
            </h1>
          </div>
          <div className="cmd-right flex flex-wrap items-center gap-2">
            <AgentSelector />
            <PermetGauge />
            <ThemeToggle />
          </div>
        </div>
      </header>
    );
  }
  return (
    <header className="hud-header workspace-utility-bar sticky top-0 z-[90] mb-0 flex h-[54px] w-full shrink-0 items-center justify-between gap-4 rounded-none border-0 border-b-[0.5px] border-solid border-b-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] [contain:layout_style]">
      <WorkspaceTitle />
      <AgentSelector />
    </header>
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

  if (!isDesktop) {
    return (
      <div className="hud-container relative z-[1] m-0 flex min-h-dvh w-full max-w-none flex-col gap-0">
        <WorkspaceHeader mobile />
        <main className="relative min-w-0 flex-1">{children}</main>
      </div>
    );
  }

  return (
    <div className="hud-container relative z-[1] m-0 flex min-h-dvh w-full max-w-none flex-row gap-0">
      <CommandRail collapsed={collapsed} onToggle={handleToggle} />
      <div className="flex min-w-0 flex-1 flex-col">
        <WorkspaceHeader />
        <main className="relative min-w-0 flex-1">{children}</main>
      </div>
    </div>
  );
});
