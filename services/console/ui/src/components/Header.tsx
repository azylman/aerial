import { Button, cn, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, useEffect, useMemo, useState } from 'react';
import { getAgentPaletteIndex } from '../lib/formatters';
import { applyTheme, initTheme, nextTheme, subscribeTheme, type ThemeMode } from '../lib/theme';
import { type PermetTone, permetScore } from '../store/selectors';
import { useConsoleStore } from '../store/store';
import { Icon } from './Icon';
import { TabBar } from './TabBar';

const TONE_COLOR: Readonly<Record<PermetTone, string | undefined>> = {
  idle: undefined,
  optimal: 'var(--accent-emerald)',
  stable: 'var(--accent-amber)',
  warning: 'var(--accent-crimson)',
};

const TONE_TEXT_CLASS: Readonly<Record<PermetTone, string>> = {
  idle: 'text-ink-muted',
  optimal: 'text-ok',
  stable: 'text-warn',
  warning: 'text-danger',
};

const PermetGauge = memo(function PermetGauge() {
  const services = useConsoleStore((s) => s.status.cluster.data?.services ?? null);
  const score = useMemo(() => permetScore(services), [services]);
  const color = TONE_COLOR[score.tone];
  return (
    <div className="permet-gauge status-pill inline-flex items-center gap-1.5 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 font-[family-name:var(--font-mono)] text-[11px] font-semibold leading-none whitespace-nowrap text-ink max-md:order-2">
      <span className="pulse-dot healthy" />
      <span
        id="permet-score-val"
        className={cn('permet-val tabular-nums', score.tone, TONE_TEXT_CLASS[score.tone])}
        style={color === undefined ? undefined : { color }}
      >
        {score.label}
      </span>
    </div>
  );
});

const ThemeToggle = memo(function ThemeToggle() {
  const [theme, setTheme] = useState<ThemeMode>(() => initTheme());
  // Another tab, or another app on the shared cookie domain, changed the theme: follow it live.
  useEffect(() => subscribeTheme(setTheme), []);

  return (
    <Button
      variant="secondary"
      size="sm"
      className="theme-toggle-btn h-auto min-h-7 gap-1.5 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 font-[family-name:var(--font-mono)] text-[11px] font-semibold leading-none text-ink transition-[background-color,border-color,color] duration-150 ease-out hover:border-[var(--card-border-hover)] hover:bg-surface hover:text-ink max-md:order-2 motion-reduce:transition-none"
      aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
      title={theme === 'dark' ? 'Switch to light theme (Polar Slate)' : 'Switch to dark theme (Catppuccin Mocha)'}
      onClick={() => {
        const next = nextTheme(theme);
        applyTheme(next);
        setTheme(next);
      }}
    >
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={14} />
      <span className="theme-toggle-label tabular-nums">{theme === 'dark' ? 'Light' : 'Dark'}</span>
    </Button>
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
      className="agent-selector-bar inline-flex items-center gap-0.5 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] p-0.5 max-md:order-2"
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

/**
 * The HUD header. It subscribes to nothing itself: the gauge, tab buttons and dock each select
 * their own slice of state, so the header shell renders exactly once.
 */
export const Header = memo(function Header() {
  return (
    <header className="hud-header sticky top-0 z-[100] mb-0 min-h-[54px] w-full rounded-none border-0 border-b-[0.5px] border-solid border-b-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-5 py-2 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] [contain:layout_style] max-md:min-h-0 max-md:px-3 max-md:py-2">
      <div className="hud-header-inner mx-auto flex w-full max-w-[1440px] flex-wrap items-center justify-between gap-[14px] max-md:gap-2">
        <div className="cmd-left flex flex-wrap items-center gap-4 max-md:order-1 max-md:w-auto">
          <div className="brand-block flex items-center gap-2.5">
            <div className="brand-badge inline-flex size-6 shrink-0 items-center justify-center leading-none">
              <svg
                xmlns="http://www.w3.org/2000/svg"
                viewBox="0 0 128 128"
                fill="none"
                aria-hidden="true"
                className="block size-full"
              >
                <defs>
                  <linearGradient id="aerial-tile-bg" x1="0" y1="0" x2="0" y2="128" gradientUnits="userSpaceOnUse">
                    <stop offset="0%" stopColor="#181825" />
                    <stop offset="100%" stopColor="#1e1e2e" />
                  </linearGradient>
                  <linearGradient id="aerial-tile-accent" x1="8" y1="0" x2="120" y2="0" gradientUnits="userSpaceOnUse">
                    <stop offset="0%" stopColor="#cba6f7" />
                    <stop offset="100%" stopColor="#89b4fa" />
                  </linearGradient>
                </defs>
                <rect
                  x="2"
                  y="2"
                  width="124"
                  height="124"
                  rx="24"
                  fill="url(#aerial-tile-bg)"
                  stroke="#313244"
                  strokeWidth="1.5"
                />
                <rect x="42" y="12" width="44" height="3.5" rx="1.75" fill="url(#aerial-tile-accent)" />
                <g transform="translate(6, 24) scale(0.90625)" fill="url(#aerial-tile-accent)">
                  <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
                  <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
                  <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
                  <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
                </g>
              </svg>
            </div>
            <div className="brand-text min-w-0">
              <h1 className="m-0 whitespace-nowrap font-[family-name:var(--font-heading)] text-[14px] font-bold tracking-[-0.01em] text-ink">
                Aerial Console
              </h1>
            </div>
          </div>
          <TabBar />
        </div>
        <div className="cmd-right flex flex-wrap items-center gap-3 max-md:contents">
          <AgentSelector />
          <PermetGauge />
          <ThemeToggle />
        </div>
      </div>
    </header>
  );
});
