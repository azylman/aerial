import { Badge, Card, StatusDot, type StatusDotTone } from '@aerial/ui';
import { memo } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { formatUptime } from '../../lib/formatters';
import { useFirstPassLimit } from '../../hooks/useFirstPassLimit';
import { useConsoleStore } from '../../store/store';
import { healthyCountText } from './model';
import { selectService, selectServices } from './selectors';


const openDrawerFor = (name: string): void => useConsoleStore.getState().openDrawer({ kind: 'service', name });

const SERVICE_TONE: Readonly<Record<string, StatusDotTone>> = {
  healthy: 'ok',
  degraded: 'warn',
  down: 'danger',
  unhealthy: 'danger',
};

/**
 * One service card, subscribed to its own service by name: a poll that changes one service
 * re-renders exactly one card, and an unchanged poll re-renders none.
 */
export const ServiceCard = memo(function ServiceCard({ name }: { readonly name: string }) {
  const svc = useConsoleStore(selectService(name));
  if (svc === undefined) return null;
  const open = (): void => openDrawerFor(svc.name);
  const statusTone = SERVICE_TONE[svc.status] ?? 'neutral';
  return (
    <Card
      interactive
      render={
        <button
          type="button"
          aria-label={`${svc.name} diagnostics`}
          onClick={open}
        />
      }
      className="service-card w-full flex-row items-center justify-between gap-2"
    >
      <span className="title min-w-0 truncate font-sans text-sm font-bold tracking-wide text-ink">
        {svc.name}
      </span>
      <div className="flex shrink-0 items-center gap-1.5">
        <span className="service-uptime whitespace-nowrap font-mono text-xs text-ink-muted tabular-nums">
          {formatUptime(svc.uptime_seconds)}
        </span>
        <StatusDot
          tone={statusTone}
          pulse={svc.status === 'unhealthy' || svc.status === 'down'}
        />
        {svc.status !== 'healthy' && (
          <Badge
            tone={statusTone}
            size="sm"
            className={`badge ${svc.status}`}
          >
            {svc.status.toUpperCase()}
          </Badge>
        )}
      </div>
    </Card>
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
    <Badge tone="neutral" size="sm" id="active-count">
      {text}
    </Badge>
  );
});
