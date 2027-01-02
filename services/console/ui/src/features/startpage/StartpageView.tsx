import { Badge, Banner, Button, Card, cn, Heading, Link, Skeleton, Spinner, Text } from '@aerial/ui';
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
      <Card className="min-w-0 flex-row items-center gap-2">
        <Spinner size="sm" label="Loading weather" />
        <Skeleton variant="line" className="h-3 w-24" />
      </Card>
    );
  }
  if (weather === null) return null;
  if (weather.status !== 'ok') {
    return (
      <Badge tone="warn" className="max-w-full">
        <span className="truncate">{weather.error ?? 'Weather unavailable'}</span>
      </Badge>
    );
  }

  return (
    <Card
      role="group"
      aria-label="Current weather"
      className="min-w-0 flex-row flex-wrap items-center gap-2.5"
    >
      <Text as="span" size="xs" tone="accent" weight="semibold" className="inline-flex items-center gap-1.5">
        <StartpageIcon name="sun" size={14} />
        <Text as="span" size="xs" tone="accent" weight="semibold" mono tabular>
          {formatTemp(weather.temperature, weather.units)}
        </Text>
      </Text>
      <Text as="span" size="xs" tone="muted">{weather.condition}</Text>
      <Text as="span" size="xs" tone="muted" mono tabular className="inline-flex items-center gap-2">
        <span>H {formatTemp(weather.temp_high, weather.units)}</span>
        <span>L {formatTemp(weather.temp_low, weather.units)}</span>
      </Text>
      <Text as="span" size="xs" tone="muted" mono tabular className="max-sm:hidden">
        Wind {formatWind(weather.wind_speed, weather.units)}
      </Text>
    </Card>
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

const ServicesSection = memo(function ServicesSection({
  widgets,
  tiles,
}: {
  readonly widgets: readonly PositionedCard[];
  readonly tiles: readonly PositionedCard[];
}) {
  if (widgets.length === 0 && tiles.length === 0) return null;
  const lgCols =
    tiles.length > 0 && tiles.length % 3 === 0 && tiles.length % 4 !== 0
      ? 'lg:grid-cols-3'
      : 'lg:grid-cols-4';
  return (
    <section className="flex min-w-0 flex-col gap-3.5" aria-label="Services">
      {widgets.length > 0 ? (
        <div className="grid min-w-0 grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-12">
          {widgets.map((item, idx) => (
            <BentoWidgetSlot
              key={item.card.id}
              card={item.card}
              accent={BENTO_ACCENTS[idx % BENTO_ACCENTS.length] ?? 'accent'}
            />
          ))}
        </div>
      ) : null}
      {tiles.length > 0 ? (
        <div className={`grid min-w-0 grid-cols-1 gap-3.5 sm:grid-cols-2 ${lgCols}`}>
          {tiles.map((item) => (
            <ServiceCard key={item.card.id} card={item.card} layout="tile" accentBar={item.accent} />
          ))}
        </div>
      ) : null}
    </section>
  );
});

const ExternalLinksSection = memo(function ExternalLinksSection({
  bookmarks,
  headingLevel = 3,
}: {
  readonly bookmarks: readonly StartpageBookmarkGroup[];
  readonly headingLevel?: 2 | 3;
}) {
  if (bookmarks.length === 0) return null;
  return (
    <Card padding="none">
      <section aria-label="External links" className="min-w-0 px-3.5 py-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2">
          <Heading level={headingLevel} size="xs" tone="muted" className="shrink-0">
            External links
          </Heading>
          {bookmarks.map((group) => (
            <div key={group.name} className="flex min-w-0 flex-wrap items-center gap-1.5">
              <Text as="span" size="xs" tone="muted" weight="medium">{group.name}</Text>
              <ul className="m-0 flex min-w-0 list-none flex-wrap items-center gap-1.5 p-0">
                {group.items.map((item) => {
                  const external = isExternalHref(item.href);
                  return (
                    <li key={`${group.name}-${item.name}-${item.href}`}>
                      <Link
                        variant="subtle"
                        href={item.href}
                        external={external}
                        title={item.description}
                        className="inline-flex items-center gap-1.5"
                      >
                        <span className="inline-flex items-center gap-1.5 max-md:min-h-11">
                        {item.icon !== undefined ? (
                          <span className="inline-flex shrink-0 text-accent">
                            <StartpageIcon name={item.icon} size={13} />
                          </span>
                        ) : item.abbr !== undefined ? (
                          <Text as="span" size="xs" tone="accent" weight="semibold">
                            {item.abbr}
                          </Text>
                        ) : (
                          <span className="inline-flex shrink-0 text-accent">
                            <StartpageIcon name="link" size={13} />
                          </span>
                        )}
                        <span>{item.name}</span>
                        </span>
                      </Link>
                    </li>
                  );
                })}
              </ul>
            </div>
          ))}
        </div>
      </section>
    </Card>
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
      <div className="flex min-w-0 flex-col gap-4">
        <Banner
          tone="danger"
          title="Unable to load Startpage"
          action={
            <Button variant="secondary" size="sm" touchTarget loading={refreshing} onClick={handleRetry}>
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
      <div className="flex min-w-0 flex-col gap-5" aria-busy="true">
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
    <div className="flex min-w-0 flex-col gap-5">
      {showHeader ? (
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
          <Heading level={2} size="lg" truncate className="min-w-0">
            {config.title}
          </Heading>
          <div className="flex min-w-0 flex-wrap items-center gap-2.5">
            {config.weather_enabled ? <WeatherStrip /> : null}
            <Button variant="secondary" size="sm" touchTarget loading={refreshing} onClick={handleRetry}>
              Refresh
            </Button>
          </div>
        </div>
      ) : null}

      {staleError !== null ? (
        <Banner
          tone="warn"
          title="Showing last known startpage data"
          action={
            <Button variant="secondary" size="sm" touchTarget loading={refreshing} onClick={handleRetry}>
              Retry
            </Button>
          }
        >
          {staleError}
        </Banner>
      ) : null}

      {isEmpty ? (
        <Card variant="recessed" className="items-center justify-center gap-3 text-center">
          <div className="max-w-md min-w-0 space-y-1">
            <Text as="div" size="sm" weight="semibold">No startpage services configured</Text>
            <Text size="sm" tone="muted">
              Add service groups or bookmarks in your startpage configuration to display them here.
            </Text>
          </div>
          <div className="mt-1 flex shrink-0 items-center gap-2">
            <Button variant="secondary" size="sm" touchTarget loading={refreshing} onClick={handleRetry}>
              Retry
            </Button>
          </div>
        </Card>
      ) : noMatches ? (
        <Card variant="recessed" className="items-center justify-center gap-3 text-center">
          <div className="max-w-md min-w-0 space-y-1">
            <Text as="div" size="sm" weight="semibold" className="break-words">{`No matches for "${trimmedQuery}"`}</Text>
            <Text size="sm" tone="muted">
              Try a different service name, group, or bookmark keyword.
            </Text>
          </div>
        </Card>
      ) : (
        <>
          <ServicesSection widgets={partitioned.widgets} tiles={partitioned.tiles} />
          <ExternalLinksSection bookmarks={partitioned.bookmarks} headingLevel={showHeader ? 3 : 2} />
        </>
      )}
    </div>
  );
}

export default StartpageView;
