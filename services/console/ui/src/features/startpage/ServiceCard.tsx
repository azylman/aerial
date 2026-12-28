import { Badge, type BadgeTone, Card, CardBody, CardHeader, EmptyState, Skeleton, Spinner } from '@aerial/ui';
import { memo } from 'react';
import {
  isExternalHref,
  type StartpageCard,
  type StartpageHealthResult,
  type StartpageWidgetResult,
} from '../../api/startpage';
import { useConsoleStore } from '../../store/store';
import { GlanceShimWidget } from './GlanceShimWidget';
import { StartpageIcon } from './icons';

function healthBadgeTone(status: string): BadgeTone {
  const normalized = status.toLowerCase();
  if (normalized === 'up' || normalized === 'ok' || normalized === 'healthy') return 'ok';
  if (normalized === 'degraded' || normalized === 'warn' || normalized === 'warning') return 'warn';
  return 'danger';
}

function healthDotClass(status: string): string {
  const normalized = status.toLowerCase();
  if (normalized === 'up' || normalized === 'ok' || normalized === 'healthy') return 'bg-ok';
  if (normalized === 'degraded' || normalized === 'warn' || normalized === 'warning') return 'bg-warn';
  return 'bg-danger';
}

function healthLabel(health: StartpageHealthResult): string {
  const normalized = health.status.toLowerCase();
  if (normalized === 'up' || normalized === 'ok' || normalized === 'healthy') {
    return `${health.latency_ms}ms`;
  }
  return health.error ?? health.status;
}

function rowValueClass(tone?: string): string {
  switch (tone?.toLowerCase()) {
    case 'ok':
    case 'positive':
    case 'healthy':
      return 'text-ok';
    case 'warn':
    case 'warning':
    case 'degraded':
      return 'text-warn';
    case 'crit':
    case 'critical':
    case 'danger':
    case 'error':
    case 'down':
    case 'negative':
      return 'text-danger';
    case 'info':
      return 'text-info';
    case 'accent':
      return 'text-accent';
    default:
      return 'text-ink';
  }
}

function NativeWidgetBody({
  widget,
  loading,
}: {
  readonly widget: StartpageWidgetResult | null;
  readonly loading: boolean;
}) {
  if (loading && widget === null) {
    return <Skeleton variant="line" count={2} label="Loading widget data" />;
  }
  if (widget === null) {
    return <EmptyState variant="inline" size="sm" title="No widget data" />;
  }
  if (widget.status !== 'ok') {
    return (
      <div role="alert" className="rounded-lg border border-danger/35 bg-danger/10 px-2.5 py-1.5 text-xs text-danger">
        {widget.error ?? 'Widget unavailable'}
      </div>
    );
  }
  const rows = widget.rows ?? [];
  if (rows.length === 0) {
    return <EmptyState variant="inline" size="sm" title="No metrics reported" />;
  }
  return (
    <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
      {rows.map((row, idx) => (
        <div key={`${row.label}-${idx}`} className="flex min-w-0 flex-col gap-0.5 rounded-md bg-[var(--ae-glass-inset)] px-2 py-1.5">
          <dt className="truncate text-[11px] font-medium text-ink-muted">{row.label}</dt>
          <dd className={`truncate font-[family-name:var(--font-mono)] font-semibold tabular-nums ${rowValueClass(row.tone)}`}>
            {row.value === '' ? '—' : row.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

export interface ServiceCardProps {
  readonly card: StartpageCard;
}

/**
 * Leaf card component subscribed atomically to only its own health probe and widget result, so
 * refreshing one card never re-renders sibling cards or the parent grid.
 */
export const ServiceCard = memo(function ServiceCard({ card }: ServiceCardProps) {
  const health = useConsoleStore((s) => (card.has_health ? (s.startpage.widgets.data?.health[card.id] ?? null) : null));
  const widget = useConsoleStore((s) =>
    card.widget_type !== undefined ? (s.startpage.widgets.data?.widgets[card.id] ?? null) : null,
  );
  const widgetsLoading = useConsoleStore(
    (s) => s.startpage.widgets.data === null && s.startpage.widgets.error === null,
  );

  const external = isExternalHref(card.href);
  const hasWidget = card.widget_type !== undefined;
  const hasBody = card.description !== undefined || hasWidget;

  return (
    <Card
      variant="glass"
      size="sm"
      data-card-id={card.id}
      className="h-full transition-[border-color,box-shadow] duration-150 ease-out hover:border-accent/45 motion-reduce:transition-none"
    >
      <CardHeader size="sm" className={hasBody ? 'border-border/70' : 'border-b-0 pb-0'}>
        <a
          href={card.href}
          target={external ? '_blank' : undefined}
          rel={external ? 'noopener noreferrer' : undefined}
          className="flex min-w-0 flex-1 items-center gap-2.5 text-ink no-underline transition-colors duration-150 ease-out hover:text-accent motion-reduce:transition-none"
        >
          <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-elevated text-accent">
            <StartpageIcon name={card.icon} size={16} />
          </span>
          <span className="min-w-0 truncate text-sm font-semibold">{card.name}</span>
        </a>
        {card.has_health ? (
          health !== null ? (
            <Badge
              tone={healthBadgeTone(health.status)}
              size="sm"
              title={health.error ?? `Status ${health.status_code ?? health.status} (${health.latency_ms}ms)`}
            >
              <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${healthDotClass(health.status)}`} />
              <span>{healthLabel(health)}</span>
            </Badge>
          ) : widgetsLoading ? (
            <Spinner size="xs" label={`Checking ${card.name} health`} />
          ) : (
            <Badge tone="neutral" size="sm">
              <span>Unavailable</span>
            </Badge>
          )
        ) : null}
      </CardHeader>
      {hasBody ? (
        <CardBody size="sm" className="flex flex-col gap-2.5">
          {card.description !== undefined ? (
            <p className="m-0 text-xs leading-5 text-ink-muted">{card.description}</p>
          ) : null}
          {hasWidget ? (
            card.widget_type === 'glance_custom_api' ? (
              <GlanceShimWidget widget={widget} loading={widgetsLoading} />
            ) : (
              <NativeWidgetBody widget={widget} loading={widgetsLoading} />
            )
          ) : null}
        </CardBody>
      ) : null}
    </Card>
  );
});
