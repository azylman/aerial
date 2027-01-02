import { Banner, Card, cn, IconBadge, Link, Separator, Skeleton, Spinner, StatusDot, Text, type TextTone } from '@aerial/ui';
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

const CARD_LINK_CLASS = 'flex min-w-0 flex-1 items-center gap-2.5';

function isHealthyStatus(status: string): boolean {
  const normalized = status.toLowerCase();
  return normalized === 'up' || normalized === 'ok' || normalized === 'healthy';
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
      <span className="relative z-[var(--ae-z-sticky)] inline-flex shrink-0">
        <StatusDot
          role="status"
          tone={healthy ? 'ok' : 'danger'}
          ring
          aria-label={label}
          title={label}
        />
      </span>
    );
  }
  if (loading) {
    return (
      <span className="relative z-[var(--ae-z-sticky)] inline-flex shrink-0">
        <Spinner size="sm" label={`Checking ${name} health`} />
      </span>
    );
  }
  const unavailableLabel = `${name}: unavailable`;
  return (
    <span className="relative z-[var(--ae-z-sticky)] inline-flex shrink-0">
      <StatusDot
        role="status"
        tone="danger"
        ring
        aria-label={unavailableLabel}
        title={unavailableLabel}
      />
    </span>
  );
}

function rowValueTone(tone?: string): TextTone {
  switch (tone?.toLowerCase()) {
    case 'ok':
    case 'positive':
    case 'healthy':
      return 'ok';
    case 'warn':
    case 'warning':
    case 'degraded':
      return 'warn';
    case 'crit':
    case 'critical':
    case 'danger':
    case 'error':
    case 'down':
    case 'negative':
      return 'danger';
    case 'info':
      return 'info';
    case 'accent':
      return 'accent';
    default:
      return 'default';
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
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5">
        <Text as="span" size="xs" weight="semibold" tone="muted" className="break-words">
          No widget data
        </Text>
      </div>
    );
  }
  if (widget.status !== 'ok') {
    return (
      <Banner tone="danger">
        {widget.error ?? 'Widget unavailable'}
      </Banner>
    );
  }
  const rows = widget.rows ?? [];
  if (rows.length === 0) {
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5">
        <Text as="span" size="xs" weight="semibold" tone="muted" className="break-words">
          No metrics reported
        </Text>
      </div>
    );
  }
  return (
    <dl
      className={cn(
        'grid min-w-0 grid-cols-2 gap-x-3 gap-y-1.5',
        featured && 'sm:grid-cols-3',
      )}
    >
      {rows.map((row, idx) => (
        <Card key={`${row.label}-${idx}`} variant="recessed" className="gap-0.5">
          <dt className="min-w-0">
            <Text as="span" size="xs" weight="medium" tone="muted" truncate className="block">
              {row.label}
            </Text>
          </dt>
          <dd className="min-w-0">
            <Text as="span" size="xs" weight="semibold" mono tabular truncate tone={rowValueTone(row.tone)} className="block">
              {row.value === '' ? '—' : row.value}
            </Text>
          </dd>
        </Card>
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
  const iconTone = accentBar ?? 'accent';

  if (isTile) {
    return (
      <Card
        data-card-id={card.id}
        data-layout="tile"
        className="h-full flex-row items-center justify-between gap-2.5"
      >
        <Link
          variant="stretched"
          href={card.href}
          external={external}
          className={CARD_LINK_CLASS}
        >
          <IconBadge tone={iconTone} size="sm">
            <StartpageIcon name={card.icon} size={15} />
          </IconBadge>
          <span className="flex min-w-0 flex-1 flex-col">
            <Text as="span" size="sm" weight="semibold" truncate>
              {card.name}
            </Text>
            {card.description !== undefined ? (
              <Text as="span" size="xs" tone="muted" truncate>{card.description}</Text>
            ) : null}
          </span>
        </Link>
        {card.has_health ? <HealthDot name={card.name} health={health} loading={widgetsLoading} /> : null}
      </Card>
    );
  }

  const hasWidget = card.widget_type !== undefined;
  const showDescription = card.description !== undefined && card.widget_type !== 'glance_custom_api';
  const hasBody = showDescription || hasWidget;

  const headerContent = (
    <>
      <Link
        variant="stretched"
        href={card.href}
        external={external}
        className={CARD_LINK_CLASS}
      >
        <IconBadge tone={iconTone} size="md">
          <StartpageIcon name={card.icon} size={16} />
        </IconBadge>
        <Text as="span" size="sm" weight="semibold" truncate className="min-w-0">
          {card.name}
        </Text>
      </Link>
      {card.has_health ? <HealthDot name={card.name} health={health} loading={widgetsLoading} /> : null}
    </>
  );

  return (
    <Card
      data-card-id={card.id}
      data-layout="widget"
      className="h-full"
    >
      <div className="flex min-w-0 items-center justify-between gap-2">
        {headerContent}
      </div>
      {hasBody ? (
        <>
          <Separator />
          <div className="flex min-w-0 flex-1 flex-col gap-2.5">
            {showDescription ? (
              <Text size="xs" tone="muted" className="min-w-0 break-words">{card.description}</Text>
            ) : null}
            {hasWidget ? (
              card.widget_type === 'glance_custom_api' ? (
                <GlanceShimWidget widget={widget} loading={widgetsLoading} />
              ) : (
                <NativeWidgetBody widget={widget} loading={widgetsLoading} featured={featured} />
              )
            ) : null}
          </div>
        </>
      ) : null}
    </Card>
  );
});
