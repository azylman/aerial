import { Card, CardBody, CardHeader, cn, EmptyState, Skeleton, Spinner } from '@aerial/ui';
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

export type ServiceCardLayout = 'widget' | 'tile';
export type ServiceCardAccent = 'ok' | 'info' | 'warn' | 'accent';

const ICON_ACCENT_CLASS: Readonly<Record<ServiceCardAccent, string>> = {
  ok: 'text-ok',
  info: 'text-info',
  warn: 'text-warn',
  accent: 'text-accent',
};

function isHealthyStatus(status: string): boolean {
  const normalized = status.toLowerCase();
  return normalized === 'up' || normalized === 'ok' || normalized === 'healthy';
}

function healthDotClass(status: string): string {
  return isHealthyStatus(status) ? 'bg-ok' : 'bg-danger';
}

function healthRingClass(healthy: boolean): string {
  return healthy
    ? 'shadow-[0_0_0_2px_rgb(var(--ae-ok-rgb)/0.22)]'
    : 'shadow-[0_0_0_2px_rgb(var(--ae-danger-rgb)/0.22)]';
}

function describeHealth(cardName: string, health: StartpageHealthResult): string {
  const code = health.status_code !== undefined ? ` ${health.status_code}` : '';
  const detail = health.error !== undefined ? ` — ${health.error}` : '';
  return `${cardName}: ${health.status}${code}${detail} (${health.latency_ms}ms)`;
}

function HealthDot({
  name,
  health,
  loading,
}: {
  readonly name: string;
  readonly health: StartpageHealthResult | null;
  readonly loading: boolean;
}) {
  if (health !== null) {
    const healthy = isHealthyStatus(health.status);
    const label = describeHealth(name, health);
    return (
      <span
        role="status"
        aria-label={label}
        title={label}
        className={cn(
          'relative z-10 size-2.5 shrink-0 rounded-full',
          healthDotClass(health.status),
          healthRingClass(healthy),
        )}
      />
    );
  }
  if (loading) {
    return <Spinner size="xs" label={`Checking ${name} health`} />;
  }
  const unavailableLabel = `${name}: unavailable`;
  return (
    <span
      role="status"
      aria-label={unavailableLabel}
      title={unavailableLabel}
      className={cn('relative z-10 size-2.5 shrink-0 rounded-full bg-danger', healthRingClass(false))}
    />
  );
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
  featured,
}: {
  readonly widget: StartpageWidgetResult | null;
  readonly loading: boolean;
  readonly featured: boolean;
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
    <dl
      className={cn(
        'grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs',
        featured && 'sm:grid-cols-3',
      )}
    >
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
  readonly layout?: ServiceCardLayout | undefined;
  readonly featured?: boolean | undefined;
  readonly accentBar?: ServiceCardAccent | undefined;
}

/**
 * Leaf card component subscribed atomically to only its own health probe and widget result, so
 * refreshing one card never re-renders sibling cards or the parent grid.
 */
export const ServiceCard = memo(function ServiceCard({
  card,
  layout = 'widget',
  featured = false,
  accentBar,
}: ServiceCardProps) {
  const isTile = layout === 'tile';
  const health = useConsoleStore((s) => (card.has_health ? (s.startpage.widgets.data?.health[card.id] ?? null) : null));
  const widget = useConsoleStore((s) =>
    !isTile && card.widget_type !== undefined ? (s.startpage.widgets.data?.widgets[card.id] ?? null) : null,
  );
  const widgetsLoading = useConsoleStore(
    (s) => s.startpage.widgets.data === null && s.startpage.widgets.error === null,
  );

  const external = isExternalHref(card.href);
  const iconToneClass = ICON_ACCENT_CLASS[accentBar ?? 'accent'];

  if (isTile) {
    return (
      <Card
        size="sm"
        interactive
        data-card-id={card.id}
        data-layout="tile"
        className="group h-full flex-row items-center justify-between gap-2.5 px-3 py-2.5 focus-within:border-accent focus-within:ring-1 focus-within:ring-accent hover:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] motion-reduce:transition-none"
      >
        <a
          href={card.href}
          target={external ? '_blank' : undefined}
          rel={external ? 'noopener noreferrer' : undefined}
          className="flex min-w-0 flex-1 items-center gap-2.5 text-ink no-underline transition-colors duration-150 ease-out after:absolute after:inset-0 after:content-[''] hover:text-accent group-hover:text-accent focus-visible:outline-none motion-reduce:transition-none"
        >
          <span
            className={cn(
              'inline-flex size-7 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-elevated',
              iconToneClass,
            )}
          >
            <StartpageIcon name={card.icon} size={15} />
          </span>
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-sm font-semibold leading-5">{card.name}</span>
            {card.description !== undefined ? (
              <span className="truncate text-[11px] leading-4 text-ink-muted">{card.description}</span>
            ) : null}
          </span>
        </a>
        {card.has_health ? <HealthDot name={card.name} health={health} loading={widgetsLoading} /> : null}
      </Card>
    );
  }

  const hasWidget = card.widget_type !== undefined;
  const hasBody = card.description !== undefined || hasWidget;

  return (
    <Card
      size="sm"
      interactive
      data-card-id={card.id}
      data-layout="widget"
      className="group h-full focus-within:border-accent focus-within:ring-1 focus-within:ring-accent hover:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] motion-reduce:transition-none"
    >
      <CardHeader size="sm" {...(hasBody ? {} : { className: 'border-b-0 pb-0' })}>
        <a
          href={card.href}
          target={external ? '_blank' : undefined}
          rel={external ? 'noopener noreferrer' : undefined}
          className="flex min-w-0 flex-1 items-center gap-2.5 text-ink no-underline transition-colors duration-150 ease-out after:absolute after:inset-0 after:content-[''] hover:text-accent group-hover:text-accent focus-visible:outline-none motion-reduce:transition-none"
        >
          <span
            className={cn(
              'inline-flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-elevated',
              iconToneClass,
            )}
          >
            <StartpageIcon name={card.icon} size={16} />
          </span>
          <span className="min-w-0 truncate text-sm font-semibold">{card.name}</span>
        </a>
        {card.has_health ? <HealthDot name={card.name} health={health} loading={widgetsLoading} /> : null}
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
              <NativeWidgetBody widget={widget} loading={widgetsLoading} featured={featured} />
            )
          ) : null}
        </CardBody>
      ) : null}
    </Card>
  );
});
