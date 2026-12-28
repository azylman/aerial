import { Button, cn } from '@aerial/ui';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { BrandMark } from '../../components/BrandMark';
import { Icon } from '../../components/Icon';
import { ThemeToggle } from '../../components/ThemeToggle';
import { TabActiveContext } from '../../hooks/useTabActive';
import { useConsoleStore, type ConsoleStore } from '../../store/store';
import { useStartpageRefresh } from './data';
import { StartpageView, WeatherStrip } from './StartpageView';

function isHealthyStatus(status: string): boolean {
  const normalized = status.toLowerCase();
  return normalized === 'up' || normalized === 'ok' || normalized === 'healthy';
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
}

function selectUpSummary(s: ConsoleStore): string | null {
  const groups = s.startpage.config.data?.groups;
  const health = s.startpage.widgets.data?.health;
  if (groups === undefined || health === undefined) return null;
  let total = 0;
  let up = 0;
  for (const group of groups) {
    for (const card of group.items) {
      if (!card.has_health) continue;
      total += 1;
      const result = health[card.id];
      if (result !== undefined && isHealthyStatus(result.status)) {
        up += 1;
      }
    }
  }
  return total === 0 ? null : `${up}/${total}`;
}

const UpCountIndicator = memo(function UpCountIndicator() {
  const summary = useConsoleStore(selectUpSummary);
  if (summary === null) return null;
  const slashIdx = summary.indexOf('/');
  const up = Number(summary.slice(0, slashIdx));
  const total = Number(summary.slice(slashIdx + 1));
  const dotClass = up === total ? 'bg-ok' : up === 0 ? 'bg-danger' : 'bg-warn';
  const ringClass =
    up === total
      ? 'shadow-[0_0_0_2px_rgb(var(--ae-ok-rgb)/0.22)]'
      : up === 0
        ? 'shadow-[0_0_0_2px_rgb(var(--ae-danger-rgb)/0.22)]'
        : 'shadow-[0_0_0_2px_rgb(var(--ae-warn-rgb)/0.22)]';
  const label = `${up} of ${total} monitored services healthy`;

  return (
    <span
      role="status"
      aria-label={label}
      title={label}
      className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 font-[family-name:var(--font-mono)] text-[11px] font-semibold text-ink tabular-nums"
    >
      <span aria-hidden="true" className={cn('size-2 shrink-0 rounded-full', dotClass, ringClass)} />
      <span>{summary} up</span>
    </span>
  );
});

/** Standalone Startpage shell served at `/` without Console tabs, header chrome, or boot fetches. */
export function StartpageApp() {
  const title = useConsoleStore((s) => s.startpage.config.data?.title ?? 'Aerial');
  const weatherEnabled = useConsoleStore((s) => s.startpage.config.data?.weather_enabled ?? false);
  const { refreshing, refresh } = useStartpageRefresh();
  const [searchQuery, setSearchQuery] = useState('');
  const searchInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    document.title = title;
  }, [title]);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented) {
        return;
      }
      if (isEditableTarget(event.target)) return;
      event.preventDefault();
      searchInputRef.current?.focus();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, []);

  const handleClearSearch = useCallback(() => {
    setSearchQuery('');
    searchInputRef.current?.focus();
  }, []);

  const handleSearchKeyDown = useCallback((event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== 'Escape') return;
    setSearchQuery('');
    event.currentTarget.blur();
  }, []);

  return (
    <div className="startpage-shell relative z-[1] flex min-h-screen w-full flex-col gap-4 pt-3 pb-6 max-md:gap-3 max-md:pt-2 max-md:pb-5">
      <header className="sticky top-3 z-[100] mx-auto w-[calc(100%-2rem)] max-w-[1380px] rounded-[14px] border-[0.5px] border-solid border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-2.5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[18px] [contain:layout_style] max-md:top-2 max-md:w-[calc(100%-1.5rem)] max-md:px-3 max-md:py-2">
        <div className="flex w-full flex-wrap items-center justify-between gap-2.5 max-md:gap-2">
          <div className="flex min-w-0 shrink-0 items-center gap-2.5 max-md:order-1">
            <BrandMark />
            <h1 className="m-0 truncate font-[family-name:var(--font-heading)] text-[15px] font-bold tracking-[-0.01em] text-ink">
              {title}
            </h1>
          </div>

          <div className="relative flex min-w-[180px] flex-1 max-w-md items-center max-md:order-3 max-md:max-w-none max-md:basis-full">
            <Icon
              name="search"
              size={14}
              className="pointer-events-none absolute left-3 shrink-0 text-ink-muted"
            />
            <input
              ref={searchInputRef}
              type="search"
              value={searchQuery}
              onChange={(event) => setSearchQuery(event.target.value)}
              onKeyDown={handleSearchKeyDown}
              aria-label="Search services and bookmarks"
              placeholder="Search services…"
              autoComplete="off"
              spellCheck={false}
              className="h-8 w-full rounded-full border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] pl-8 pr-8 text-xs text-ink placeholder:text-ink-muted transition-[background-color,border-color,box-shadow] duration-150 ease-out focus:border-accent/60 focus:bg-surface focus:shadow-[0_0_0_2px_rgb(var(--ae-accent-rgb)/0.18)] focus:outline-none motion-reduce:transition-none"
            />
            {searchQuery !== '' ? (
              <button
                type="button"
                aria-label="Clear search"
                onClick={handleClearSearch}
                className="absolute right-2 inline-flex size-5 items-center justify-center rounded-full text-ink-muted transition-colors duration-150 ease-out hover:bg-surface-elevated hover:text-ink motion-reduce:transition-none"
              >
                <Icon name="x" size={12} />
              </button>
            ) : (
              <kbd
                aria-hidden="true"
                className="pointer-events-none absolute right-2.5 inline-flex h-4 min-w-4 items-center justify-center rounded border border-[var(--ae-glass-hairline)] bg-surface-elevated px-1 font-[family-name:var(--font-mono)] text-[10px] font-semibold leading-none text-ink-muted"
              >
                /
              </kbd>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2 max-md:contents">
            <div className="flex min-w-0 flex-wrap items-center gap-2 max-md:order-4 max-md:w-full">
              {weatherEnabled ? <WeatherStrip /> : null}
              <UpCountIndicator />
            </div>
            <div className="flex shrink-0 items-center gap-2 max-md:order-2">
              <Button variant="secondary" size="sm" loading={refreshing} onClick={refresh}>
                Refresh
              </Button>
              <ThemeToggle />
            </div>
          </div>
        </div>
      </header>
      <main className="mx-auto flex w-[calc(100%-2rem)] max-w-[1380px] flex-col gap-5 max-md:w-[calc(100%-1.5rem)] max-md:gap-4">
        <TabActiveContext value={true}>
          <StartpageView showHeader={false} searchQuery={searchQuery} />
        </TabActiveContext>
      </main>
    </div>
  );
}

export default StartpageApp;
