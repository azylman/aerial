import { Badge, Banner, Button, Card, CardBody, EmptyState, Skeleton, Spinner } from '@aerial/ui';
import { memo, useCallback, useState } from 'react';
import {
  isExternalHref,
  type StartpageBookmarkGroup,
  type StartpageGroup,
} from '../../api/startpage';
import { usePollingSync } from '../../hooks/usePollingSync';
import { useTabActive } from '../../hooks/useTabActive';
import { useConsoleStore } from '../../store/store';
import { syncStartpageConfig, syncStartpageWidgets } from './data';
import { StartpageIcon } from './icons';
import { ServiceCard } from './ServiceCard';

const STARTPAGE_CONFIG_POLL_MS = 300_000;
const STARTPAGE_WIDGETS_POLL_MS = 30_000;

const DEFAULT_GRID_CLASS = 'grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-3';

const GROUP_GRID_CLASS: Readonly<Record<number, string>> = {
  1: 'grid grid-cols-1 gap-3.5',
  2: 'grid grid-cols-1 gap-3.5 md:grid-cols-2',
  3: DEFAULT_GRID_CLASS,
  4: 'grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-4',
};

function groupGridClass(columns: number): string {
  return GROUP_GRID_CLASS[columns] ?? DEFAULT_GRID_CLASS;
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

const ServiceGroupSection = memo(function ServiceGroupSection({ group }: { readonly group: StartpageGroup }) {
  return (
    <section className="flex flex-col gap-3" aria-label={group.name}>
      <div className="flex items-center justify-between gap-2 border-b border-[var(--ae-glass-hairline)] pb-1.5">
        <h3 className="m-0 font-[family-name:var(--font-heading)] text-sm font-semibold tracking-wide text-ink uppercase">
          {group.name}
        </h3>
        <Badge tone="neutral" size="sm">
          <span>{group.items.length}</span>
        </Badge>
      </div>
      {group.items.length === 0 ? (
        <EmptyState variant="dashed" size="sm" title="No services in this group" />
      ) : (
        <div className={groupGridClass(group.columns)}>
          {group.items.map((card) => (
            <ServiceCard key={card.id} card={card} />
          ))}
        </div>
      )}
    </section>
  );
});

const BookmarksSection = memo(function BookmarksSection({
  bookmarks,
}: {
  readonly bookmarks: readonly StartpageBookmarkGroup[];
}) {
  if (bookmarks.length === 0) return null;
  return (
    <section className="flex flex-col gap-3" aria-label="Bookmarks">
      <div className="flex items-center justify-between gap-2 border-b border-[var(--ae-glass-hairline)] pb-1.5">
        <h3 className="m-0 font-[family-name:var(--font-heading)] text-sm font-semibold tracking-wide text-ink uppercase">
          Bookmarks
        </h3>
      </div>
      <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-3">
        {bookmarks.map((group) => (
          <Card key={group.name} variant="glass" size="sm">
            <CardBody size="sm" className="flex flex-col gap-2">
              <div className="text-xs font-semibold text-ink-muted">{group.name}</div>
              {group.items.length === 0 ? (
                <EmptyState variant="inline" size="sm" title="No bookmarks" />
              ) : (
                <ul className="m-0 flex list-none flex-wrap gap-2 p-0">
                  {group.items.map((item) => {
                    const external = isExternalHref(item.href);
                    return (
                      <li key={`${item.name}-${item.href}`}>
                        <a
                          href={item.href}
                          target={external ? '_blank' : undefined}
                          rel={external ? 'noopener noreferrer' : undefined}
                          title={item.description}
                          className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-surface-elevated px-2.5 py-1.5 text-xs font-medium text-ink no-underline transition-[border-color,color,background-color] duration-150 ease-out hover:border-accent/50 hover:text-accent motion-reduce:transition-none"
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
              )}
            </CardBody>
          </Card>
        ))}
      </div>
    </section>
  );
});

export interface StartpageViewProps {
  /** When false, StartpageApp renders the standalone sticky header with title, weather, and Refresh. */
  readonly showHeader?: boolean;
}

export function StartpageView({ showHeader = true }: StartpageViewProps = {}) {
  const tabActive = useTabActive();
  const config = useConsoleStore((s) => s.startpage.config.data);
  const configError = useConsoleStore((s) => s.startpage.config.error);
  const widgetsError = useConsoleStore((s) => s.startpage.widgets.error);
  const [refreshing, setRefreshing] = useState(false);

  usePollingSync(syncStartpageConfig, STARTPAGE_CONFIG_POLL_MS, tabActive);
  usePollingSync(syncStartpageWidgets, STARTPAGE_WIDGETS_POLL_MS, tabActive);

  const handleRetry = useCallback(() => {
    setRefreshing(true);
    const signal = new AbortController().signal;
    void Promise.allSettled([syncStartpageConfig(signal), syncStartpageWidgets(signal)]).finally(() => {
      setRefreshing(false);
    });
  }, []);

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
  const isEmpty = config.groups.length === 0 && config.bookmarks.length === 0;

  return (
    <div className="flex flex-col gap-6">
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
      ) : (
        <>
          {config.groups.map((group) => (
            <ServiceGroupSection key={group.name} group={group} />
          ))}
          <BookmarksSection bookmarks={config.bookmarks} />
        </>
      )}
    </div>
  );
}

export default StartpageView;
