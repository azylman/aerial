import { Badge, Banner, Button } from '@aerial/ui';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ApiError,
  fetchPreview,
  formatRemaining,
  parsePickMessage,
  submitPick,
  type PreviewDetail,
} from '../api';
import { ThemeToggle, type ThemeMode } from '../theme';

type ShellState =
  | { status: 'loading' }
  | { status: 'error'; code: number; message: string }
  | { status: 'ready'; detail: PreviewDetail };

type PickBannerState =
  | { tone: 'ok'; message: string }
  | { tone: 'danger'; message: string }
  | null;

type LiveState = 'connecting' | 'connected' | 'reconnecting';

const BACK_ICON = (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M19 12H5" />
    <path d="m12 19-7-7 7-7" />
  </svg>
);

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

export interface ShellViewProps {
  slug: string;
  theme: ThemeMode;
  onToggleTheme: () => void;
}

export function ShellView({ slug, theme, onToggleTheme }: ShellViewProps) {
  const [state, setState] = useState<ShellState>({ status: 'loading' });
  const [reloadCount, setReloadCount] = useState(0);
  const [frameVersion, setFrameVersion] = useState(0);
  const [liveState, setLiveState] = useState<LiveState>('connecting');
  const [pickBanner, setPickBanner] = useState<PickBannerState>(null);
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

  const remaining = detail ? formatRemaining(detail.expires_at, Date.now()) : null;
  const frameSrc = detail ? appendVersionQuery(detail.app_url, frameVersion) : '';
  const liveTone = liveState === 'connected' ? 'ok' : liveState === 'reconnecting' ? 'warn' : 'neutral';
  const liveLabel = liveState === 'connected' ? 'Live' : liveState === 'reconnecting' ? 'Reconnecting' : 'Connecting';

  return (
    <div className="flex h-dvh w-full flex-col overflow-hidden bg-canvas">
      <header className="flex min-h-[48px] shrink-0 items-center gap-2.5 border-b border-border bg-surface px-3 py-2">
        <a
          href="/preview/"
          className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-border bg-surface-elevated px-2.5 text-xs font-medium whitespace-nowrap text-ink transition-[background-color,border-color] duration-150 ease-out hover:border-accent/50 hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none"
        >
          {BACK_ICON}
          <span>Previews</span>
        </a>

        {detail ? (
          <>
            <h1 className="min-w-0 truncate text-sm font-semibold text-ink">{detail.title}</h1>
            <Badge tone="info" size="sm" className="hidden sm:inline-flex">
              {detail.slug}
            </Badge>
          </>
        ) : (
          <h1 className="min-w-0 truncate text-sm font-semibold text-ink">{slug}</h1>
        )}

        <div className="flex-1" />

        {detail && remaining ? (
          <>
            <Badge tone={liveTone} size="sm" className="hidden sm:inline-flex">
              {liveLabel}
            </Badge>
            <Badge tone={remaining.expired ? 'danger' : 'neutral'} size="sm">
              {remaining.label || 'active'}
            </Badge>
          </>
        ) : null}

        <ThemeToggle theme={theme} onToggle={onToggleTheme} />
      </header>

      {pickBanner ? (
        <div className="shrink-0 border-b border-border bg-surface px-3 py-2">
          <Banner tone={pickBanner.tone} size="sm" onDismiss={dismissBanner} dismissLabel="Dismiss pick status">
            {pickBanner.message}
          </Banner>
        </div>
      ) : null}

      {state.status === 'loading' ? (
        <div role="status" aria-live="polite" className="flex flex-1 items-center justify-center p-6 text-sm text-ink-muted">
          Loading preview...
        </div>
      ) : null}

      {state.status === 'error' ? (
        <div className="mx-auto flex w-full max-w-[640px] flex-1 items-center justify-center p-6">
          <Banner
            tone="danger"
            title="Unable to open preview"
            action={
              state.code !== 400 && state.code !== 404 && state.code !== 410 ? (
                <Button variant="secondary" size="sm" onClick={handleRetry}>
                  Retry
                </Button>
              ) : (
                <a
                  href="/preview/"
                  className="inline-flex h-8 items-center rounded-lg border border-border bg-surface-elevated px-3 text-xs font-medium text-ink hover:border-accent/50"
                >
                  Back to Previews
                </a>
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
          className="w-full flex-1 border-0 bg-white"
        />
      ) : null}
    </div>
  );
}
