import { AppHeader, Badge, Banner, Button, Heading, Icon, Text, ThemeToggle } from '@aerial/ui';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import {
  ApiError,
  fetchPreview,
  formatRemaining,
  parsePickMessage,
  submitPick,
  type PreviewDetail,
} from '../api';

type ShellState =
  | { status: 'loading' }
  | { status: 'error'; code: number; message: string }
  | { status: 'ready'; detail: PreviewDetail };

type PickBannerState =
  | { tone: 'ok'; message: string }
  | { tone: 'danger'; message: string }
  | null;

type LiveState = 'connecting' | 'connected' | 'reconnecting';

const BACK_ICON = <Icon name="arrow-left" size={15} />;

function describeLoadError(err: unknown): { code: number; message: string } {
  if (err instanceof ApiError) {
    if (err.status === 404) return { code: 404, message: 'Preview not found.' };
    if (err.status === 410) return { code: 410, message: 'This preview has expired.' };
    if (err.status === 400) return { code: 400, message: 'Invalid preview slug.' };
    return { code: err.status, message: err.message };
  }
  return { code: 0, message: err instanceof Error ? err.message : 'Failed to load preview.' };
}

function appendVersionQuery(appUrl: string, version: number): string {
  if (version === 0) return appUrl;
  const separator = appUrl.includes('?') ? '&' : '?';
  return `${appUrl}${separator}v=${version}`;
}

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

export interface ShellViewProps {
  slug: string;
}

export function ShellView({ slug }: ShellViewProps) {
  const [state, setState] = useState<ShellState>({ status: 'loading' });
  const [reloadCount, setReloadCount] = useState(0);
  const [frameVersion, setFrameVersion] = useState(0);
  const [liveState, setLiveState] = useState<LiveState>('connecting');
  const [pickBanner, setPickBanner] = useState<PickBannerState>(null);
  const nowMs = useMinuteNow();
  const frameRef = useRef<HTMLIFrameElement | null>(null);
  const pickAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    fetchPreview(slug, controller.signal)
      .then((detail) => {
        if (!controller.signal.aborted) {
          setFrameVersion(0);
          setState({ status: 'ready', detail });
        }
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        const { code, message } = describeLoadError(err);
        setState({ status: 'error', code, message });
      });
    return () => {
      controller.abort();
    };
  }, [slug, reloadCount]);

  const detail = state.status === 'ready' ? state.detail : null;

  useEffect(() => {
    if (detail === null) return;
    if (typeof EventSource !== 'function') return;

    const source = new EventSource(detail.events_url);
    const onOpen = () => {
      setLiveState('connected');
    };
    const onError = () => {
      setLiveState('reconnecting');
    };
    const onReload = () => {
      setFrameVersion(Date.now());
    };

    source.addEventListener('open', onOpen);
    source.addEventListener('error', onError);
    source.addEventListener('reload', onReload);

    return () => {
      source.removeEventListener('open', onOpen);
      source.removeEventListener('error', onError);
      source.removeEventListener('reload', onReload);
      source.close();
    };
  }, [detail]);

  useEffect(() => {
    if (detail === null) return;

    const onMessage = (ev: MessageEvent<unknown>) => {
      const frame = frameRef.current;
      if (!frame || ev.source !== frame.contentWindow || ev.origin !== 'null') return;
      const pick = parsePickMessage(ev.data);
      if (pick === null) return;

      pickAbortRef.current?.abort();
      const controller = new AbortController();
      pickAbortRef.current = controller;
      const payload = { option_id: pick.option_id, label: pick.label, note: pick.note };

      submitPick(detail.pick_url, payload, controller.signal)
        .then(() => {
          if (!controller.signal.aborted) {
            setPickBanner({
              tone: 'ok',
              message: `Saved: ${payload.label || payload.option_id}`,
            });
          }
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return;
          if (err instanceof ApiError) {
            setPickBanner({ tone: 'danger', message: `Pick failed (${err.status})` });
            return;
          }
          setPickBanner({ tone: 'danger', message: 'Pick failed' });
        });
    };

    window.addEventListener('message', onMessage);
    return () => {
      window.removeEventListener('message', onMessage);
      pickAbortRef.current?.abort();
    };
  }, [detail]);

  const handleRetry = useCallback(() => {
    setState({ status: 'loading' });
    setReloadCount((c) => c + 1);
  }, []);

  const dismissBanner = useCallback(() => {
    setPickBanner(null);
  }, []);

  const remaining = detail ? formatRemaining(detail.expires_at, nowMs) : null;
  const frameSrc = detail ? appendVersionQuery(detail.app_url, frameVersion) : '';
  const liveTone = liveState === 'connected' ? 'ok' : liveState === 'reconnecting' ? 'warn' : 'neutral';
  const liveLabel = liveState === 'connected' ? 'Live' : liveState === 'reconnecting' ? 'Reconnecting' : 'Connecting';

  return (
    <div className="flex h-dvh w-full flex-col overflow-hidden safe-pt safe-pb">
      <AppHeader sticky={false} maxWidth="full">
        <div className="flex w-full min-w-0 items-center gap-2.5">
          <Button
            variant="secondary"
            size="sm"
            nativeButton={false}
            role="link"
            render={<a href="/preview/" />}
            className="shrink-0"
          >
            {BACK_ICON}
            <span>Previews</span>
          </Button>

          {detail ? (
            <>
              <Heading level={1} size="sm" truncate className="min-w-0">
                {detail.title}
              </Heading>
              <Badge tone="info" title={detail.slug} className="hidden max-w-48 shrink-0 sm:inline-flex">
                <span className="min-w-0 truncate">{detail.slug}</span>
              </Badge>
            </>
          ) : (
            <Heading level={1} size="sm" truncate className="min-w-0">
              {slug}
            </Heading>
          )}

          <div className="min-w-0 flex-1" />

          {detail && remaining ? (
            <>
              <Badge
                tone={liveTone}
                aria-label={`Live reload status: ${liveLabel}`}
                className="hidden shrink-0 sm:inline-flex"
              >
                {liveLabel}
              </Badge>
              <Badge tone={remaining.expired ? 'danger' : 'neutral'} className="shrink-0">
                {remaining.label || 'active'}
              </Badge>
            </>
          ) : null}

          <ThemeToggle className="shrink-0" />
        </div>
      </AppHeader>

      <div
        role={pickBanner?.tone === 'danger' ? 'alert' : 'status'}
        aria-live={pickBanner?.tone === 'danger' ? 'assertive' : 'polite'}
        aria-atomic="true"
        className={pickBanner ? 'shrink-0 border-b border-border bg-surface px-3 py-2' : 'sr-only'}
      >
        {pickBanner ? (
          <Banner
            role="none"
            tone={pickBanner.tone}
            onDismiss={dismissBanner}
            dismissLabel="Dismiss pick status"
          >
            {pickBanner.message}
          </Banner>
        ) : null}
      </div>

      <main className="flex min-h-0 flex-1 flex-col">
        {state.status === 'loading' ? (
          <div role="status" aria-live="polite" className="flex flex-1 items-center justify-center p-6">
            <Text as="span" size="sm" tone="muted">
              Loading preview…
            </Text>
          </div>
        ) : null}

        {state.status === 'error' ? (
          <div className="mx-auto flex w-full max-w-2xl flex-1 items-center justify-center p-6">
            <Banner
              tone="danger"
              title="Unable to open preview"
              action={
                state.code !== 400 && state.code !== 404 && state.code !== 410 ? (
                  <Button variant="secondary" size="sm" onClick={handleRetry}>
                    Retry
                  </Button>
                ) : (
                  <Button
                    variant="secondary"
                    size="sm"
                    nativeButton={false}
                    role="link"
                    render={<a href="/preview/" />}
                  >
                    Back to Previews
                  </Button>
                )
              }
            >
              {state.message}
            </Banner>
          </div>
        ) : null}

        {detail ? (
          <iframe
            ref={frameRef}
            title={detail.title}
            sandbox="allow-scripts allow-forms"
            src={frameSrc}
            className="min-h-0 w-full flex-1 border-0 bg-surface"
          />
        ) : null}
      </main>
    </div>
  );
}
