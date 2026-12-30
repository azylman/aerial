import { Badge, Banner, Button, cn, EmptyState, Skeleton, Spinner } from '@aerial/ui';
import { memo, useMemo } from 'react';
import {
  isExternalHref,
  type StartpageBookmarkGroup,
  type StartpageBookmarkItem,
  type StartpageCard,
} from '../../api/startpage';
import { usePollingSync } from '../../hooks/usePollingSync';
import { useTabActive } from '../../hooks/useTabActive';
import { useConsoleStore } from '../../store/store';
import { syncStartpageConfig, syncStartpageWidgets, useStartpageRefresh } from './data';
import { StartpageIcon } from './icons';
import { ServiceCard, type ServiceCardAccent } from './ServiceCard';

const STARTPAGE_CONFIG_POLL_MS = 300_000;
const STARTPAGE_WIDGETS_POLL_MS = 30_000;
const DENSE_WIDGET_ROW_THRESHOLD = 4;
const BENTO_ACCENTS: readonly ServiceCardAccent[] = ['ok', 'accent', 'info', 'warn'];

interface PositionedCard {
  readonly card: StartpageCard;
  readonly groupName: string;
  readonly accent: ServiceCardAccent;
}

function sortByOrder<T extends { readonly order: number }>(items: readonly T[]): T[] {
  return [...items].sort((a, b) => a.order - b.order);
}

function matchesCardQuery(card: StartpageCard, groupName: string, query: string): boolean {
  if (query === '') return true;
  return (
    card.name.toLowerCase().includes(query) ||
    (card.description?.toLowerCase().includes(query) ?? false) ||
    groupName.toLowerCase().includes(query) ||
    card.href.toLowerCase().includes(query) ||
    card.id.toLowerCase().includes(query)
  );
}

function matchesBookmarkQuery(item: StartpageBookmarkItem, groupName: string, query: string): boolean {
  if (query === '') return true;
  return (
    item.name.toLowerCase().includes(query) ||
    (item.abbr?.toLowerCase().includes(query) ?? false) ||
    (item.description?.toLowerCase().includes(query) ?? false) ||
    groupName.toLowerCase().includes(query) ||
    item.href.toLowerCase().includes(query)
  );
}

function formatTemp(value: number, units: string): string {
  const suffix = units === 'imperial' ? '°F' : '°C';
  return `${Math.round(value)}${suffix}`;
}

function formatWind(value: number, units: string): string {
  const suffix = units === 'imperial' ? 'mph' : 'km/h';
  return `${Math.round(value)} ${suffix}`;
}

export const WeatherStrip = memo(function WeatherStrip() {
  const weather = useConsoleStore((s) => s.startpage.widgets.data?.weather ?? null);
  const loading = useConsoleStore(
    (s) => s.startpage.widgets.data === null && s.startpage.widgets.error === null,
  );

  if (loading && weather === null) {
    return (
      <div className="flex items-center gap-2 rounded-full border border-border bg-[var(--ae-glass-card)] px-3 py-1.5 backdrop-blur-md">
        <Spinner size="xs" label="Loading weather" />
        <Skeleton variant="line" className="h-3 w-24" />
      </div>
    );
  }
  if (weather === null) return null;
  if (weather.status !== 'ok') {
    return (
      <Badge tone="warn" size="md">
        <span>{weather.error ?? 'Weather unavailable'}</span>
      </Badge>
    );
  }

  return (
    <div
      aria-label="Current weather"
      className="flex flex-wrap items-center gap-2.5 rounded-full border border-border bg-[var(--ae-glass-card)] px-3.5 py-1.5 text-xs text-ink backdrop-blur-md"
    >
      <span className="inline-flex items-center gap-1.5 font-semibold text-accent">
        <StartpageIcon name="sun" size={14} />
        <span className="font-[family-name:var(--font-mono)] tabular-nums">
          {formatTemp(weather.temperature, weather.units)}
        </span>
      </span>
      <span className="text-ink-muted">{weather.condition}</span>
      <span className="font-[family-name:var(--font-mono)] text-[11px] text-ink-muted tabular-nums">
        H {formatTemp(weather.temp_high, weather.units)} · L {formatTemp(weather.temp_low, weather.units)}
      </span>
      <span className="font-[family-name:var(--font-mono)] text-[11px] text-ink-muted tabular-nums max-sm:hidden">
        Wind {formatWind(weather.wind_speed, weather.units)}
      </span>
    </div>
  );
});

/**
 * Atomic bento slot subscribing only to a boolean dense-layout flag so row value updates never
 * re-render the surrounding grid or sibling cards.
 */
const BentoWidgetSlot = memo(function BentoWidgetSlot({
  card,
  accent,
}: {
  readonly card: StartpageCard;
  readonly accent: ServiceCardAccent;
}) {
  const isWide = useConsoleStore((s) => {
    if (card.widget_type === 'homeassistant') return true;
    const rows = s.startpage.widgets.data?.widgets[card.id]?.rows;
    return rows !== undefined && rows.length >= DENSE_WIDGET_ROW_THRESHOLD;
  });

  return (
    <div
      data-bento-span={isWide ? 'wide' : 'compact'}
      className={cn('min-w-0', isWide ? 'md:col-span-2 lg:col-span-6' : 'lg:col-span-3')}
    >
      <ServiceCard card={card} layout="widget" featured={isWide} accentBar={accent} />
    </div>
  );
});

const LiveTelemetrySection = memo(function LiveTelemetrySection({
  items,
}: {
  readonly items: readonly PositionedCard[];
}) {
  if (items.length === 0) return null;
  return (
    <section className="flex flex-col gap-2.5" aria-label="Live telemetry">
      <div className="flex items-center justify-between gap-2 px-0.5">
        <h3 className="m-0 font-[family-name:var(--font-heading)] text-[11px] font-semibold tracking-[var(--ae-tracking)] text-ink-muted uppercase">
          Live telemetry
        </h3>
        <Badge tone="neutral" size="sm">
          <span>{items.length}</span>
        </Badge>
      </div>
      <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-12">
        {items.map((item, idx) => (
          <BentoWidgetSlot
            key={item.card.id}
            card={item.card}
            accent={BENTO_ACCENTS[idx % BENTO_ACCENTS.length] ?? 'accent'}
          />
        ))}
      </div>
    </section>
  );
});

const ServicesSection = memo(function ServicesSection({
  items,
}: {
  readonly items: readonly PositionedCard[];
}) {
  if (items.length === 0) return null;
  const lgCols =
    items.length > 0 && items.length % 3 === 0 && items.length % 4 !== 0
      ? 'lg:grid-cols-3'
      : 'lg:grid-cols-4';
  return (
    <section className="flex flex-col gap-2.5" aria-label="Services">
      <div className="flex items-center justify-between gap-2 px-0.5">
        <h3 className="m-0 font-[family-name:var(--font-heading)] text-[11px] font-semibold tracking-[var(--ae-tracking)] text-ink-muted uppercase">
          Services
        </h3>
        <Badge tone="neutral" size="sm">
          <span>{items.length}</span>
        </Badge>
      </div>
      <div className="rounded-[16px] border border-[var(--ae-glass-hairline)] bg-[rgb(var(--ae-canvas-rgb)/0.45)] p-3.5 shadow-[inset_0_1px_2px_rgb(16_12_28/0.16)] max-md:p-2.5">
        <div className={`grid grid-cols-1 gap-2.5 sm:grid-cols-2 ${lgCols}`}>
          {items.map((item) => (
            <ServiceCard key={item.card.id} card={item.card} layout="tile" accentBar={item.accent} />
          ))}
        </div>
      </div>
    </section>
  );
});

const ExternalLinksSection = memo(function ExternalLinksSection({
  bookmarks,
}: {
  readonly bookmarks: readonly StartpageBookmarkGroup[];
}) {
  if (bookmarks.length === 0) return null;
  return (
    <section
      aria-label="External links"
      className="rounded-[14px] border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-3.5 py-2.5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md"
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <h3 className="m-0 shrink-0 font-[family-name:var(--font-heading)] text-[11px] font-semibold tracking-[var(--ae-tracking)] text-ink-muted uppercase">
          External links
        </h3>
        {bookmarks.map((group) => (
          <div key={group.name} className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] font-medium text-ink-muted">{group.name}</span>
            <ul className="m-0 flex list-none flex-wrap items-center gap-1.5 p-0">
              {group.items.map((item) => {
                const external = isExternalHref(item.href);
                return (
                  <li key={`${group.name}-${item.name}-${item.href}`}>
                    <a
                      href={item.href}
                      target={external ? '_blank' : undefined}
                      rel={external ? 'noopener noreferrer' : undefined}
                      title={item.description}
                      className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface-elevated px-2.5 py-1 text-xs font-medium text-ink no-underline transition-[border-color,color,background-color] duration-150 ease-out hover:border-accent/50 hover:text-accent motion-reduce:transition-none"
                    >
                      {item.icon !== undefined ? (
                        <StartpageIcon name={item.icon} size={13} className="shrink-0 text-accent" />
                      ) : item.abbr !== undefined ? (
                        <span className="font-[family-name:var(--font-mono)] text-[10px] font-bold text-accent uppercase">
                          {item.abbr}
                        </span>
                      ) : (
                        <StartpageIcon name="link" size={13} className="shrink-0 text-accent" />
                      )}
                      <span>{item.name}</span>
                    </a>
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
      </div>
    </section>
  );
});

export interface StartpageViewProps {
  /** When false, StartpageApp renders the standalone sticky header with title, weather, and Refresh. */
  readonly showHeader?: boolean;
  /** Optional live search query from the standalone header to filter widgets, tiles, and bookmarks. */
  readonly searchQuery?: string;
}

export function StartpageView({ showHeader = true, searchQuery = '' }: StartpageViewProps = {}) {
  const tabActive = useTabActive();
  const config = useConsoleStore((s) => s.startpage.config.data);
  const configError = useConsoleStore((s) => s.startpage.config.error);
  const widgetsError = useConsoleStore((s) => s.startpage.widgets.error);
  const { refreshing, refresh: handleRetry } = useStartpageRefresh();

  usePollingSync(syncStartpageConfig, STARTPAGE_CONFIG_POLL_MS, tabActive);
  usePollingSync(syncStartpageWidgets, STARTPAGE_WIDGETS_POLL_MS, tabActive);

  const trimmedQuery = searchQuery.trim();
  const normalizedQuery = trimmedQuery.toLowerCase();

  const partitioned = useMemo(() => {
    if (config === null) {
      return {
        widgets: [] as PositionedCard[],
        tiles: [] as PositionedCard[],
        bookmarks: [] as StartpageBookmarkGroup[],
        totalItems: 0,
      };
    }

    const widgets: PositionedCard[] = [];
    const tiles: PositionedCard[] = [];
    let totalItems = 0;

    const orderedGroups = sortByOrder(config.groups);
    for (let groupIdx = 0; groupIdx < orderedGroups.length; groupIdx += 1) {
      const group = orderedGroups[groupIdx];
      if (group === undefined) continue;
      const accent = BENTO_ACCENTS[groupIdx % BENTO_ACCENTS.length] ?? 'accent';
      for (const card of group.items) {
        totalItems += 1;
        if (!matchesCardQuery(card, group.name, normalizedQuery)) continue;
        const entry: PositionedCard = { card, groupName: group.name, accent };
        if (card.widget_type !== undefined) {
          widgets.push(entry);
        } else {
          tiles.push(entry);
        }
      }
    }

    const bookmarks: StartpageBookmarkGroup[] = [];
    for (const group of sortByOrder(config.bookmarks)) {
      totalItems += group.items.length;
      const matchedItems = group.items.filter((item) => matchesBookmarkQuery(item, group.name, normalizedQuery));
      if (matchedItems.length > 0) {
        bookmarks.push({ ...group, items: matchedItems });
      }
    }

    return { widgets, tiles, bookmarks, totalItems };
  }, [config, normalizedQuery]);

  if (config === null && configError !== null) {
    return (
      <div className="flex flex-col gap-4">
        <Banner
          tone="danger"
          title="Unable to load Startpage"
          action={
            <Button variant="secondary" size="sm" loading={refreshing} onClick={handleRetry}>
              Retry
            </Button>
          }
        >
          {configError}
        </Banner>
      </div>
    );
  }

  if (config === null) {
    return (
      <div className="flex flex-col gap-5" aria-busy="true">
        <div className="flex items-center justify-between gap-3">
          <Skeleton variant="line" className="h-6 w-40" />
          <Spinner size="sm" label="Loading startpage" srOnly={false} />
        </div>
        <Skeleton
          variant="block"
          count={6}
          label="Loading services"
          className="grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-3"
        />
      </div>
    );
  }

  const staleError = configError ?? widgetsError;
  const isEmpty = partitioned.totalItems === 0;
  const noMatches =
    !isEmpty &&
    trimmedQuery !== '' &&
    partitioned.widgets.length === 0 &&
    partitioned.tiles.length === 0 &&
    partitioned.bookmarks.length === 0;

  return (
    <div className="flex flex-col gap-5">
      {showHeader ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="m-0 font-[family-name:var(--font-heading)] text-lg font-bold tracking-tight text-ink">
            {config.title}
          </h2>
          <div className="flex flex-wrap items-center gap-2.5">
            {config.weather_enabled ? <WeatherStrip /> : null}
            <Button variant="secondary" size="sm" loading={refreshing} onClick={handleRetry}>
              Refresh
            </Button>
          </div>
        </div>
      ) : null}

      {staleError !== null ? (
        <Banner
          tone="warn"
          size="sm"
          title="Showing last known startpage data"
          action={
            <Button variant="secondary" size="sm" loading={refreshing} onClick={handleRetry}>
              Retry
            </Button>
          }
        >
          {staleError}
        </Banner>
      ) : null}

      {isEmpty ? (
        <EmptyState
          variant="dashed"
          title="No startpage services configured"
          description="Add service groups or bookmarks in your startpage configuration to display them here."
          action={
            <Button variant="secondary" size="sm" loading={refreshing} onClick={handleRetry}>
              Retry
            </Button>
          }
        />
      ) : noMatches ? (
        <EmptyState
          variant="dashed"
          title={`No matches for "${trimmedQuery}"`}
          description="Try a different service name, group, or bookmark keyword."
        />
      ) : (
        <>
          <LiveTelemetrySection items={partitioned.widgets} />
          <ServicesSection items={partitioned.tiles} />
          <ExternalLinksSection bookmarks={partitioned.bookmarks} />
        </>
      )}
    </div>
  );
}

export default StartpageView;
