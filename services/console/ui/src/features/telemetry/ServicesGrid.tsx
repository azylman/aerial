import { Badge, Card, StatusDot, type StatusDotTone, Text } from '@aerial/ui';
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
  const uptime = formatUptime(svc.uptime_seconds);
  return (
    <Card
      interactive
      render={
        <button
          type="button"
          aria-label={`${svc.name}: ${svc.status}, uptime ${uptime}, open diagnostics`}
          onClick={open}
        />
      }
      className="service-card w-full flex-row items-center justify-between gap-2"
    >
      <Text as="span" size="sm" weight="bold" truncate className="title min-w-0 flex-1">
        {svc.name}
      </Text>
      <div className="flex shrink-0 items-center gap-1.5">
        <Text as="span" size="xs" tone="muted" mono tabular className="service-uptime whitespace-nowrap">
          {uptime}
        </Text>
        <StatusDot
          tone={statusTone}
          pulse={svc.status === 'unhealthy' || svc.status === 'down'}
        />
        {svc.status !== 'healthy' && (
          <Badge tone={statusTone} data-status={svc.status}>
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
  const loaded = useConsoleStore((s) => s.status.cluster.data !== null);
  const names = useConsoleStore(useShallow((s) => selectServices(s).map((svc) => svc.name)));
  const shown = useFirstPassLimit(names.length, FIRST_PASS_SERVICES);
  if (loaded && names.length === 0) {
    return (
      <Card variant="recessed" className="items-center justify-center text-center">
        <Text size="sm" tone="muted">No cluster services reported</Text>
      </Card>
    );
  }
  return (
    <div className="services-grid grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-2 2xl:grid-cols-3">
      {names.slice(0, shown).map((name) => (
        <ServiceCard key={name} name={name} />
      ))}
    </div>
  );
});

export const HealthyCount = memo(function HealthyCount() {
  const text = useConsoleStore((s) => healthyCountText(s.status.cluster.data?.services ?? null));
  const label = text.toLowerCase().includes('healthy') ? text : `${text} healthy`;
  return (
    <Badge tone="neutral" id="active-count" aria-label={label}>
      {text}
    </Badge>
  );
});
