import { Badge, Banner, Button, Card, CardBody, CardFooter, CardHeader, EmptyState, IconButton } from '@aerial/ui';
import { useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import { fetchPreviews, formatAge, formatRemaining, type PreviewListResponse } from '../api';
import { ThemeToggle, type ThemeMode } from '../theme';

type IndexState =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; data: PreviewListResponse };

const REFRESH_ICON = (
  <svg
    width="16"
    height="16"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
    <path d="M21 3v6h-6" />
  </svg>
);

const PREVIEW_ICON = (
  <svg
    width="20"
    height="20"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M3 9h18" />
  </svg>
);

function subscribeVisibility(listener: () => void): () => void {
  document.addEventListener('visibilitychange', listener);
  return () => {
    document.removeEventListener('visibilitychange', listener);
  };
}

function getDocumentVisible(): boolean {
  return !document.hidden;
}

function useMinuteNow(): number {
  const isVisible = useSyncExternalStore(subscribeVisibility, getDocumentVisible, () => true);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    const onVisibilityChange = () => {
      if (!document.hidden) {
        setNowMs(Date.now());
      }
    };
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, []);

  useEffect(() => {
    if (!isVisible) return;
    let timer: number | undefined;
    const scheduleNext = () => {
      const msUntilNextMinute = 60_000 - (Date.now() % 60_000);
      timer = window.setTimeout(() => {
        setNowMs(Date.now());
        scheduleNext();
      }, msUntilNextMinute);
    };
    scheduleNext();
    return () => {
      if (timer !== undefined) {
        window.clearTimeout(timer);
      }
    };
  }, [isVisible]);

  return nowMs;
}

export interface IndexViewProps {
  theme: ThemeMode;
  onToggleTheme: () => void;
}

export function IndexView({ theme, onToggleTheme }: IndexViewProps) {
  const [state, setState] = useState<IndexState>({ status: 'loading' });
  const [reloadCount, setReloadCount] = useState(0);
  const nowMs = useMinuteNow();

  useEffect(() => {
    const controller = new AbortController();
    fetchPreviews(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) {
          setState({ status: 'ready', data });
        }
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        const message = err instanceof Error ? err.message : 'Failed to load previews';
        setState({ status: 'error', message });
      });
    return () => {
      controller.abort();
    };
  }, [reloadCount]);

  const handleRetry = useCallback(() => {
    setState({ status: 'loading' });
    setReloadCount((c) => c + 1);
  }, []);

  return (
    <main className="mx-auto w-full max-w-[960px] px-4 py-6 pb-12 sm:px-6">
      <header className="mb-6 flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-2xl font-semibold tracking-[-0.02em] text-ink">Previews</h1>
            {state.status === 'ready' ? (
              <Badge tone="neutral" size="sm">
                {state.data.items.length} active
              </Badge>
            ) : null}
          </div>
          <p className="text-sm text-ink-muted">Sandboxed live mockups and UI catalog</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <IconButton
            variant="secondary"
            size="sm"
            className="size-[34px] rounded-full border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-xl hover:border-accent/55 hover:text-ink"
            aria-label="Refresh previews"
            title="Refresh previews"
            onClick={handleRetry}
          >
            {REFRESH_ICON}
          </IconButton>
          <ThemeToggle theme={theme} onToggle={onToggleTheme} />
        </div>
      </header>

      {state.status === 'loading' ? (
        <div role="status" aria-live="polite" className="grid grid-cols-[repeat(auto-fill,minmax(260px,1fr))] gap-3">
          {[0, 1, 2].map((slot) => (
            <Card key={slot} variant="surface" size="sm" className="h-[116px] animate-pulse motion-reduce:animate-none">
              <div className="h-4 w-2/3 rounded bg-surface-elevated" />
              <div className="h-3 w-1/3 rounded bg-surface-elevated" />
              <div className="mt-auto flex justify-between">
                <div className="h-4 w-16 rounded-full bg-surface-elevated" />
                <div className="h-4 w-20 rounded-full bg-surface-elevated" />
              </div>
            </Card>
          ))}
          <span className="sr-only">Loading previews</span>
        </div>
      ) : null}

      {state.status === 'error' ? (
        <Banner
          tone="danger"
          title="Could not load previews"
          action={
            <Button variant="secondary" size="sm" onClick={handleRetry}>
              Retry
            </Button>
          }
        >
          {state.message}
        </Banner>
      ) : null}

      {state.status === 'ready' ? (
        <div className="space-y-4">
          {state.data.has_storybook ? (
            <a
              href="/preview/storybook/"
              className="group block rounded-[14px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
            >
              <Card
                variant="glass"
                size="md"
                className="border-accent/40 transition-[border-color,transform] duration-150 ease-out group-hover:border-accent motion-reduce:transition-none"
              >
                <CardHeader className="border-border/70">
                  <span className="min-w-0 truncate text-base font-semibold text-ink">Component Library</span>
                  <Badge tone="accent" size="sm">
                    Storybook
                  </Badge>
                </CardHeader>
                <CardBody>
                  <p className="font-mono text-xs text-info">/preview/storybook/</p>
                </CardBody>
                <CardFooter className="justify-between border-border/70 text-xs text-ink-muted">
                  <span>@aerial/ui primitives &amp; stories</span>
                  <Badge tone="neutral" size="sm">
                    Built-in
                  </Badge>
                </CardFooter>
              </Card>
            </a>
          ) : null}

          {state.data.items.length > 0 ? (
            <section aria-label="Active previews" className="grid grid-cols-[repeat(auto-fill,minmax(260px,1fr))] gap-3">
              {state.data.items.map((item) => {
                const age = formatAge(item.created_at, nowMs);
                const remaining = formatRemaining(item.expires_at, nowMs);
                return (
                  <a
                    key={item.slug}
                    href={item.url}
                    className="group block rounded-[14px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
                  >
                    <Card
                      variant="surface"
                      size="sm"
                      className="h-full transition-[border-color,transform] duration-150 ease-out group-hover:border-accent motion-reduce:transition-none"
                    >
                      <CardHeader className="border-border/70">
                        <span className="min-w-0 truncate text-sm font-semibold text-ink">{item.title}</span>
                      </CardHeader>
                      <CardBody>
                        <p className="truncate font-mono text-xs text-info">{item.slug}</p>
                      </CardBody>
                      <CardFooter className="justify-between border-border/70">
                        <Badge tone="neutral" size="sm">
                          {age || 'unknown'}
                        </Badge>
                        <Badge tone={remaining.expired ? 'danger' : 'info'} size="sm">
                          {remaining.label || 'active'}
                        </Badge>
                      </CardFooter>
                    </Card>
                  </a>
                );
              })}
            </section>
          ) : (
            <EmptyState
              variant="dashed"
              size="md"
              icon={PREVIEW_ICON}
              title="No active previews"
              description="Published mockups will appear here until they expire."
            />
          )}
        </div>
      ) : null}
    </main>
  );
}
