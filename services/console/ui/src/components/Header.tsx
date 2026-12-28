import { cn, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, useMemo } from 'react';
import { getAgentPaletteIndex } from '../lib/formatters';
import { type PermetTone, permetScore } from '../store/selectors';
import { useConsoleStore } from '../store/store';
import { BrandMark } from './BrandMark';
import { TabBar } from './TabBar';
import { ThemeToggle } from './ThemeToggle';

export { ThemeToggle };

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
            <BrandMark />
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
          <ThemeToggle className="max-md:order-2" />
        </div>
      </div>
    </header>
  );
});
