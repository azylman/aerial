import {
  AppHeader,
  Badge,
  Banner,
  Button,
  Card,
  Heading,
  Icon,
  IconBadge,
  Skeleton,
  Text,
  ThemeToggle,
  Tooltip,
} from '@aerial/ui';
import { useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import { fetchPreviews, formatAge, formatRemaining, type PreviewListResponse } from '../api';

type IndexState =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; data: PreviewListResponse };

const REFRESH_ICON = <Icon name="refresh" size={16} />;

const PREVIEW_ICON = <Icon name="app-window" size={20} />;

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

export function IndexView() {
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
    <div className="flex min-h-dvh w-full flex-col safe-pb">
      <AppHeader sticky={false} maxWidth="full">
        <div className="mx-auto flex w-full max-w-5xl flex-wrap items-start justify-between gap-4 py-2">
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2.5">
              <Heading level={1} size="2xl">
                Previews
              </Heading>
              {state.status === 'ready' ? (
                <Badge tone="neutral" className="shrink-0">
                  {state.data.items.length} active
                </Badge>
              ) : null}
            </div>
            <Text size="sm" tone="muted">
              Sandboxed live mockups and UI catalog
            </Text>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Tooltip.Provider>
              <Tooltip.Root>
                <Tooltip.Trigger
                  render={
                    <Button
                      iconOnly
                      touchTarget
                      variant="secondary"
                      size="sm"
                      aria-label="Refresh previews"
                      onClick={handleRetry}
                    >
                      {REFRESH_ICON}
                    </Button>
                  }
                />
                <Tooltip.Portal>
                  <Tooltip.Positioner>
                    <Tooltip.Popup>Refresh previews</Tooltip.Popup>
                  </Tooltip.Positioner>
                </Tooltip.Portal>
              </Tooltip.Root>
            </Tooltip.Provider>
            <ThemeToggle className="shrink-0" />
          </div>
        </div>
      </AppHeader>

      <main className="w-full min-w-0 flex-1 px-4 pt-6 pb-12 sm:px-5">
        <div className="mx-auto w-full max-w-5xl">
          {state.status === 'loading' ? (
            <div role="status" aria-live="polite" className="grid grid-cols-[repeat(auto-fill,minmax(min(260px,100%),1fr))] gap-3">
              {[0, 1, 2].map((slot) => (
                <Card key={slot} aria-hidden="true">
                  <Skeleton variant="line" className="w-2/3" />
                  <Skeleton variant="line" className="w-1/3" />
                  <div className="mt-auto flex justify-between pt-2">
                    <Skeleton variant="line" className="w-16" />
                    <Skeleton variant="line" className="w-20" />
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
                <Card
                  selected
                  interactive
                  render={<a href="/preview/storybook/" />}
                >
                  <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3">
                    <Text as="span" size="base" weight="semibold" truncate className="min-w-0">
                      Component Library
                    </Text>
                    <Badge tone="accent" className="shrink-0">
                      Storybook
                    </Badge>
                  </div>
                  <div className="min-w-0 flex-1">
                    <Text size="xs" tone="info" mono truncate>
                      /preview/storybook/
                    </Text>
                  </div>
                  <div className="flex min-w-0 items-center justify-between gap-2 border-t border-border pt-3">
                    <Text as="span" size="xs" tone="muted" truncate className="min-w-0">
                      @aerial/ui primitives &amp; stories
                    </Text>
                    <Badge tone="neutral" className="shrink-0">
                      Built-in
                    </Badge>
                  </div>
                </Card>
              ) : null}

              {state.data.items.length > 0 ? (
                <section aria-label="Active previews" className="grid grid-cols-[repeat(auto-fill,minmax(min(260px,100%),1fr))] gap-3">
                  {state.data.items.map((item) => {
                    const age = formatAge(item.created_at, nowMs);
                    const remaining = formatRemaining(item.expires_at, nowMs);
                    return (
                      <Card
                        key={item.slug}
                        interactive
                        render={<a href={item.url} />}
                        className="h-full"
                      >
                        <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3">
                          <Text as="span" size="sm" weight="semibold" truncate className="min-w-0">
                            {item.title}
                          </Text>
                        </div>
                        <div className="min-w-0 flex-1">
                          <Text size="xs" tone="info" mono truncate>
                            {item.slug}
                          </Text>
                        </div>
                        <div className="flex min-w-0 items-center justify-between gap-2 border-t border-border pt-3">
                          <Badge tone="neutral" className="shrink-0">
                            {age || 'unknown'}
                          </Badge>
                          <Badge tone={remaining.expired ? 'danger' : 'info'} className="shrink-0">
                            {remaining.label || 'active'}
                          </Badge>
                        </div>
                      </Card>
                    );
                  })}
                </section>
              ) : (
                <Card variant="recessed" className="items-center justify-center gap-3 text-center">
                  <IconBadge tone="neutral" size="md" aria-hidden="true">
                    {PREVIEW_ICON}
                  </IconBadge>
                  <div className="max-w-md min-w-0 space-y-1">
                    <Text as="div" size="sm" weight="semibold">
                      No active previews
                    </Text>
                    <Text size="sm" tone="muted">
                      Published mockups will appear here until they expire.
                    </Text>
                  </div>
                </Card>
              )}
            </div>
          ) : null}
        </div>
      </main>
    </div>
  );
}
