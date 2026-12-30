import { cn, StatusDot, type StatusDotTone } from '@aerial/ui';
import { type KeyboardEvent, memo } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { formatUptime } from '../../lib/formatters';
import { useFirstPassLimit } from '../../hooks/useFirstPassLimit';
import { useConsoleStore } from '../../store/store';
import { healthyCountText } from './model';
import { selectService, selectServices } from './selectors';


const openDrawerFor = (name: string): void => useConsoleStore.getState().openDrawer({ kind: 'service', name });

const SERVICE_DOT_TONE: Readonly<Record<string, StatusDotTone>> = {
  healthy: 'ok',
  degraded: 'warn',
  down: 'danger',
  unhealthy: 'danger',
};
const SERVICE_BADGE_CLASS: Readonly<Record<string, string>> = {
  healthy: 'border border-[rgb(var(--ae-ok-rgb)/0.3)] bg-[rgb(var(--ae-ok-rgb)/0.12)] text-[var(--accent-emerald)]',
  degraded: 'border border-[rgb(var(--ae-warn-rgb)/0.3)] bg-[rgb(var(--ae-warn-rgb)/0.12)] text-[var(--accent-amber)]',
  down: 'border border-[rgb(var(--ae-danger-rgb)/0.3)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
  unhealthy: 'border border-[rgb(var(--ae-danger-rgb)/0.3)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
};

/** Enter/Space activate a `role="button"` element, matching native button semantics. */
export function onActivateKey(event: KeyboardEvent, activate: () => void): void {
  if (event.key !== 'Enter' && event.key !== ' ') return;
  event.preventDefault();
  activate();
}

/**
 * One service card, subscribed to its own service by name: a poll that changes one service
 * re-renders exactly one card, and an unchanged poll re-renders none.
 */
export const ServiceCard = memo(function ServiceCard({ name }: { readonly name: string }) {
  const svc = useConsoleStore(selectService(name));
  if (svc === undefined) return null;
  const open = (): void => openDrawerFor(svc.name);
  return (
    <div
      className="service-card relative box-border flex cursor-pointer flex-row items-center justify-between gap-2 rounded-[10px] border border-border bg-surface-elevated px-2.5 py-2 transition-[background-color,border-color,box-shadow] duration-200 ease-[cubic-bezier(0.16,1,0.3,1)] hover:border-accent/50 hover:bg-surface hover:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] motion-reduce:transition-none"
      role="button"
      tabIndex={0}
      aria-label={`${svc.name} diagnostics`}
      onClick={open}
      onKeyDown={(e) => onActivateKey(e, open)}
    >
      <span className="title min-w-0 truncate font-[family-name:var(--font-heading)] text-[0.82rem] font-bold tracking-[0.02em] text-ink">
        {svc.name}
      </span>
      <div className="status-badge-container flex shrink-0 items-center gap-1.5">
        <span className="service-uptime whitespace-nowrap font-[family-name:var(--font-mono)] text-[0.7rem] text-[var(--text-dim)] tabular-nums">
          {formatUptime(svc.uptime_seconds)}
        </span>
        <StatusDot
          tone={SERVICE_DOT_TONE[svc.status] ?? 'neutral'}
          size="sm"
          pulse={svc.status === 'unhealthy' || svc.status === 'down'}
        />
        {svc.status !== 'healthy' && (
          <span
            className={`badge ${svc.status} ${cn(
              'rounded-[4px] px-1.5 py-0.5 text-[0.65rem] font-extrabold tracking-[0.04em]',
              SERVICE_BADGE_CLASS[svc.status],
            )}`}
          >
            {svc.status.toUpperCase()}
          </span>
        )}
      </div>
    </div>
  );
});

/** About one screen of service cards; the rest arrive right after the first paint. */
const FIRST_PASS_SERVICES = 20;

/** The grid only tracks the list of names, so it re-renders when services appear or vanish. */
export const ServicesGrid = memo(function ServicesGrid() {
  const names = useConsoleStore(useShallow((s) => selectServices(s).map((svc) => svc.name)));
  const shown = useFirstPassLimit(names.length, FIRST_PASS_SERVICES);
  return (
    <div className="services-grid grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-2 max-[480px]:grid-cols-1">
      {names.slice(0, shown).map((name) => (
        <ServiceCard key={name} name={name} />
      ))}
    </div>
  );
});

export const HealthyCount = memo(function HealthyCount() {
  const text = useConsoleStore((s) => healthyCountText(s.status.cluster.data?.services ?? null));
  return (
    <span className="section-badge" id="active-count">
      {text}
    </span>
  );
});
