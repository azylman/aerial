import { Button } from '@aerial/ui';
import { useCallback, useEffect, useState } from 'react';
import { BrandMark } from '../../components/BrandMark';
import { ThemeToggle } from '../../components/ThemeToggle';
import { TabActiveContext } from '../../hooks/useTabActive';
import { useConsoleStore } from '../../store/store';
import { syncStartpageConfig, syncStartpageWidgets } from './data';
import { StartpageView, WeatherStrip } from './StartpageView';

/** Standalone Startpage shell served at `/` without Console tabs, header chrome, or boot fetches. */
export function StartpageApp() {
  const title = useConsoleStore((s) => s.startpage.config.data?.title ?? 'Aerial');
  const weatherEnabled = useConsoleStore((s) => s.startpage.config.data?.weather_enabled ?? false);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    document.title = title;
  }, [title]);

  const handleRefresh = useCallback(() => {
    setRefreshing(true);
    const signal = new AbortController().signal;
    void Promise.allSettled([syncStartpageConfig(signal), syncStartpageWidgets(signal)]).finally(() => {
      setRefreshing(false);
    });
  }, []);

  return (
    <div className="startpage-shell relative z-[1] flex min-h-screen w-full flex-col">
      <header className="sticky top-0 z-[100] w-full border-0 border-b-[0.5px] border-solid border-b-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-5 py-2.5 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[16px] [contain:layout_style] max-md:px-3.5 max-md:py-2">
        <div className="mx-auto flex w-full max-w-[1440px] flex-wrap items-center justify-between gap-3 max-md:gap-2">
          <div className="flex min-w-0 items-center gap-2.5 max-md:order-1">
            <BrandMark />
            <h1 className="m-0 truncate font-[family-name:var(--font-heading)] text-[15px] font-bold tracking-[-0.01em] text-ink">
              {title}
            </h1>
          </div>
          <div className="flex flex-wrap items-center gap-2.5 max-md:contents">
            {weatherEnabled ? (
              <div className="flex min-w-0 flex-wrap items-center max-md:order-3 max-md:w-full">
                <WeatherStrip />
              </div>
            ) : null}
            <div className="flex shrink-0 items-center gap-2 max-md:order-2">
              <Button variant="secondary" size="sm" loading={refreshing} onClick={handleRefresh}>
                Refresh
              </Button>
              <ThemeToggle />
            </div>
          </div>
        </div>
      </header>
      <main className="mx-auto flex w-full max-w-[1440px] flex-col gap-5 px-5 py-4 max-md:px-3.5 max-md:py-3">
        <TabActiveContext value={true}>
          <StartpageView showHeader={false} />
        </TabActiveContext>
      </main>
    </div>
  );
}

export default StartpageApp;
