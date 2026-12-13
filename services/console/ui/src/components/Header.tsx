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

const PermetGauge = memo(function PermetGauge() {
  const services = useConsoleStore((s) => s.status.cluster.data?.services ?? null);
  const score = useMemo(() => permetScore(services), [services]);
  const color = TONE_COLOR[score.tone];
  return (
    <div className="permet-gauge status-pill">
      <span className="pulse-dot healthy" />
      <span id="permet-score-val" className={`permet-val ${score.tone}`} style={color === undefined ? undefined : { color }}>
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
    <button
      type="button"
      className="theme-toggle-btn"
      aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
      title={theme === 'dark' ? 'Switch to light theme (Polar Slate)' : 'Switch to dark theme (Catppuccin Mocha)'}
      onClick={() => {
        const next = nextTheme(theme);
        applyTheme(next);
        setTheme(next);
      }}
    >
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={14} />
      <span className="theme-toggle-label">{theme === 'dark' ? 'Light' : 'Dark'}</span>
    </button>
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

  return (
    <nav className="agent-selector-bar" role="toolbar" aria-label="Agent Selector">
      {agents.map((agent) => {
        const isSelected = selectedAgent === agent;
        const label = agent === 'all' ? 'All' : agent.charAt(0).toUpperCase() + agent.slice(1);
        const palette = getAgentPaletteIndex(agent);
        return (
          <button
            key={agent}
            type="button"
            className={isSelected ? 'agent-pill active' : 'agent-pill'}
            data-agent={agent}
            {...(palette >= 0 ? { 'data-agent-palette': String(palette) } : {})}
            aria-pressed={isSelected}
            onClick={() => setSelectedAgent(agent)}
          >
            {label}
          </button>
        );
      })}
    </nav>
  );
});

/**
 * The HUD header. It subscribes to nothing itself: the gauge, tab buttons and dock each select
 * their own slice of state, so the header shell renders exactly once.
 */
export const Header = memo(function Header() {
  return (
    <header className="hud-header">
      <div className="hud-header-inner">
        <div className="cmd-left">
          <div className="brand-block">
            <div className="brand-badge">
              <svg
                xmlns="http://www.w3.org/2000/svg"
                viewBox="0 0 128 128"
                fill="none"
                aria-hidden="true"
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
            <div className="brand-text">
              <h1>Aerial Console</h1>
            </div>
          </div>
          <TabBar />
        </div>
        <div className="cmd-right">
          <AgentSelector />
          <PermetGauge />
          <ThemeToggle />
        </div>
      </div>
    </header>
  );
});
