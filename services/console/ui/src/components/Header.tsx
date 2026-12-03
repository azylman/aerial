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
                <linearGradient id="aerial-tile-accent" x1="20" y1="14" x2="108" y2="96" gradientUnits="userSpaceOnUse">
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
              <rect x="40" y="14" width="48" height="4" rx="2" fill="url(#aerial-tile-accent)" />
              <g transform="translate(12, 24) scale(0.8125)" fill="url(#aerial-tile-accent)">
                <polygon points="10,24 23,24 43,72 30,72" />
                <polygon points="30,24 43,24 23,72 10,72" />
                <polygon points="45,16 57,16 64,52 71,16 83,16 64,80" />
                <polygon points="85,24 98,24 118,72 105,72" />
                <polygon points="105,24 118,24 98,72 85,72" />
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
    </header>
  );
});
