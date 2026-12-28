import { Suspense, lazy, useEffect, useRef, useState } from 'react';
import { Banner, Button, Card, Spinner, Toolbar, cn } from '@aerial/ui';
import { defaultDesktopBridge } from './bridge';
import { ProgressBanner } from './components/ProgressBanner';
import { useDesktopStore } from './store/desktopStore';
import type {
  AllUpdatesStatus,
  DesktopBridge,
  DesktopPrefs,
  DesktopView,
  VMState,
} from './types';

const SettingsView = lazy(() => import('./views/SettingsView'));
const OnboardingView = lazy(() => import('./views/OnboardingView'));

const STATE_LABELS: Readonly<Record<VMState, string>> = {
  not_installed: 'Not Installed',
  stopped: 'Stopped',
  starting: 'Starting',
  running: 'Running',
  error: 'Error',
};

const LOGO_ICON = (
  <svg width="24" height="24" viewBox="0 0 128 128" fill="none" aria-hidden="true">
    <defs>
      <clipPath id="aerial-tile-clip">
        <rect x="2" y="2" width="124" height="124" rx="24" />
      </clipPath>
      <linearGradient id="aerial-tile-bg" x1="64" y1="2" x2="64" y2="126" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#252438" />
        <stop offset="48%" stopColor="#181826" />
        <stop offset="100%" stopColor="#0f0f19" />
      </linearGradient>
      <radialGradient id="aerial-jewel-glow" cx="64" cy="66" r="56" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#8b5cf6" stopOpacity="0.52" />
        <stop offset="45%" stopColor="#6346e8" stopOpacity="0.22" />
        <stop offset="100%" stopColor="#181826" stopOpacity="0" />
      </radialGradient>
      <linearGradient id="aerial-tile-rim" x1="64" y1="2" x2="64" y2="126" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#9e7ce8" stopOpacity="0.82" />
        <stop offset="48%" stopColor="#584688" stopOpacity="0.62" />
        <stop offset="100%" stopColor="#2c2446" stopOpacity="0.9" />
      </linearGradient>
      <linearGradient id="aerial-tile-accent" x1="8" y1="0" x2="120" y2="0" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#b85cff" />
        <stop offset="48%" stopColor="#7466ff" />
        <stop offset="100%" stopColor="#369eff" />
      </linearGradient>
      <linearGradient id="aerial-pill-accent" x1="42" y1="12" x2="86" y2="15.8" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#c26eff" />
        <stop offset="50%" stopColor="#8276ff" />
        <stop offset="100%" stopColor="#44a8ff" />
      </linearGradient>
    </defs>
    <g clipPath="url(#aerial-tile-clip)">
      <rect x="2" y="2" width="124" height="124" rx="24" fill="url(#aerial-tile-bg)" />
      <rect x="2" y="2" width="124" height="124" rx="24" fill="url(#aerial-jewel-glow)" />
    </g>
    <rect x="2" y="2" width="124" height="124" rx="24" stroke="url(#aerial-tile-rim)" strokeWidth="2" />
    <rect x="42" y="12" width="44" height="3.8" rx="1.9" fill="url(#aerial-pill-accent)" />
    <g transform="translate(6, 24) scale(0.90625)" fill="url(#aerial-tile-accent)">
      <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
      <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
      <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
      <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
    </g>
  </svg>
);

const CONSOLE_GRID_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <rect x="2" y="2" width="5" height="5" rx="1.2" stroke="currentColor" strokeWidth="1.4" />
    <rect x="9" y="2" width="5" height="5" rx="1.2" stroke="currentColor" strokeWidth="1.4" />
    <rect x="2" y="9" width="5" height="5" rx="1.2" stroke="currentColor" strokeWidth="1.4" />
    <rect x="9" y="9" width="5" height="5" rx="1.2" stroke="currentColor" strokeWidth="1.4" />
  </svg>
);

const DISCORD_CHAT_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M3 3.5h10a1.5 1.5 0 0 1 1.5 1.5v5.5A1.5 1.5 0 0 1 13 12H7.2l-2.9 2.1c-.4.3-.9 0-.9-.5V12H3a1.5 1.5 0 0 1-1.5-1.5V5A1.5 1.5 0 0 1 3 3.5Z"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinejoin="round"
    />
  </svg>
);

const EXTERNAL_ARROW_ICON = (
  <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M5.5 10.5 11 5m0 0H6.5M11 5v4.5"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const CHECK_ICON = (
  <svg width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M3.5 8.5 6.5 11.5 12.5 4.5"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const PLUG_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M6 2.5v3M10 2.5v3M4.5 5.5h7v2.25a3.5 3.5 0 0 1-7 0V5.5ZM8 11.25V14"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const SETTINGS_GEAR_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <circle cx="8" cy="8" r="2.2" stroke="currentColor" strokeWidth="1.35" />
    <path
      d="M8 2.2v1.4M8 12.4v1.4M2.2 8h1.4M12.4 8h1.4M3.9 3.9l1 1M11.1 11.1l1 1M12.1 3.9l-1 1M4.9 11.1l-1 1"
      stroke="currentColor"
      strokeWidth="1.35"
      strokeLinecap="round"
    />
  </svg>
);

const POWER_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M8 2.5v5M11.2 4.3a4.8 4.8 0 1 1-6.4 0"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
    />
  </svg>
);

export function resolveDesktopView(explicitView?: DesktopView): DesktopView {
  if (explicitView) {
    return explicitView;
  }
  if (typeof window === 'undefined') {
    return 'popover';
  }
  const param = new URLSearchParams(window.location.search).get('view');
  if (param === 'settings' || param === 'onboarding') {
    return param;
  }
  return 'popover';
}

export interface PopoverStatusHeaderProps {
  readonly onRender?: (() => void) | undefined;
}

export function PopoverStatusHeader({ onRender }: PopoverStatusHeaderProps) {
  onRender?.();
  const statusState = useDesktopStore((s) => s.status.state);
  const statusLoaded = useDesktopStore((s) => s.statusLoaded);
  const busyAction = useDesktopStore((s) => s.busyAction);

  const badgeState = !statusLoaded
    ? 'checking'
    : busyAction === 'install'
      ? 'starting'
      : statusState;
  const badgeLabel = !statusLoaded
    ? 'Checking...'
    : busyAction === 'install'
      ? 'Installing'
      : STATE_LABELS[statusState];

  return (
    <header className="flex items-center justify-between gap-2">
      <div className="flex min-w-0 items-center gap-2">
        {LOGO_ICON}
        <h1 className="m-0 text-sm font-semibold tracking-[-0.01em]">Aerial</h1>
      </div>
      <span
        className="inline-flex shrink-0 items-center gap-1.5 py-0.5 text-[11px] font-medium text-ink-muted"
        data-state={badgeState}
        role="status"
      >
        <span
          className={cn(
            'size-[7px] rounded-full',
            badgeState === 'running'
              ? 'bg-ok'
              : badgeState === 'starting'
                ? 'bg-warn'
                : badgeState === 'error'
                  ? 'bg-danger'
                  : 'bg-ink-muted',
          )}
          aria-hidden="true"
        />
        <span>{badgeLabel}</span>
      </span>
    </header>
  );
}

export interface AppProps {
  readonly bridge?: DesktopBridge;
  readonly view?: DesktopView;
  readonly onProfileRender?: () => void;
  readonly onHeaderRender?: () => void;
}

export function App({
  bridge = defaultDesktopBridge,
  view,
  onProfileRender,
  onHeaderRender,
}: AppProps) {
  const activeView = resolveDesktopView(view);
  const status = useDesktopStore((s) => s.status);
  const statusLoaded = useDesktopStore((s) => s.statusLoaded);
  const setupComplete = useDesktopStore((s) => s.setupComplete);
  const supportsSelfUpdate = useDesktopStore((s) => s.supportsSelfUpdate);
  const lastSelfUpdateError = useDesktopStore((s) => s.lastSelfUpdateError);
  const wizard = useDesktopStore((s) => s.wizard);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const progress = useDesktopStore((s) => s.progress);
  const errorMessage = useDesktopStore((s) => s.errorMessage);

  const [cancelling, setCancelling] = useState(false);
  const [confirmingStop, setConfirmingStop] = useState(false);
  const [allUpdates, setAllUpdates] = useState<AllUpdatesStatus | null>(null);
  const [checkingUpdates, setCheckingUpdates] = useState(false);
  const [updateDismissed, setUpdateDismissed] = useState(false);
  const [selfUpdateError, setSelfUpdateError] = useState<string | null>(null);
  const cancelRequestedRef = useRef(false);
  const popoverRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    let active = true;
    let snapshotHydrated = false;
    const store = useDesktopStore.getState();

    void bridge
      .getSnapshot()
      .then((snap) => {
        if (active) {
          snapshotHydrated = true;
          store.hydrateSnapshot(snap);
        }
      })
      .catch(() => undefined);

    void bridge
      .getStatus()
      .then((st) => {
        if (active && !snapshotHydrated) {
          store.setStatus(st);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          store.markStatusLoaded();
          store.setErrorMessage(err instanceof Error ? err.message : 'Failed to load Aerial status');
        }
      });

    void bridge
      .getVersionInfo()
      .then((info) => {
        if (active) {
          store.setVersionInfo(info);
        }
      })
      .catch(() => undefined);

    void bridge
      .getPreferences()
      .then((prefs) => {
        if (active) {
          store.setPrefs(prefs);
        }
      })
      .catch(() => undefined);

    void bridge
      .checkAllUpdates()
      .then((info) => {
        if (active) {
          setAllUpdates(info);
        }
      })
      .catch(() => undefined);

    const unsubscribe = bridge.subscribe({
      onStatus: (st) => {
        if (st.state !== 'running') {
          setConfirmingStop(false);
        }
        useDesktopStore.getState().setStatus(st);
      },
      onProgress: (prog) => {
        useDesktopStore.getState().setProgress(prog);
      },
      onProfile: (prof) => {
        useDesktopStore.getState().setProfile(prof);
      },
      onSnapshot: (snap) => {
        if (snap.status.state !== 'running') {
          setConfirmingStop(false);
        }
        useDesktopStore.getState().hydrateSnapshot(snap);
      },
      onLog: (line) => {
        useDesktopStore.getState().appendLogLine(line);
      },
    });

    function handleWindowFocus() {
      void bridge
        .getSnapshot()
        .then((snap) => {
          if (active) {
            useDesktopStore.getState().hydrateSnapshot(snap);
          }
        })
        .catch(() => undefined);
    }
    window.addEventListener('focus', handleWindowFocus);

    return () => {
      active = false;
      window.removeEventListener('focus', handleWindowFocus);
      unsubscribe();
    };
  }, [bridge]);

  useEffect(() => {
    if (activeView !== 'popover') {
      return undefined;
    }
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') {
        setConfirmingStop(false);
        void bridge.hide().catch(() => undefined);
        return;
      }
      if (event.metaKey || event.ctrlKey) {
        if (event.key === ',') {
          event.preventDefault();
          void openLink('open settings', () => bridge.showSettings(), true);
        } else if (event.key.toLowerCase() === 'q') {
          event.preventDefault();
          void openLink('quit Aerial', () => bridge.quit());
        }
      }
    }
    function handleWindowBlur() {
      setConfirmingStop(false);
    }
    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('blur', handleWindowBlur);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('blur', handleWindowBlur);
    };
  }, [activeView, bridge]);

  useEffect(() => {
    if (activeView !== 'popover' || typeof ResizeObserver === 'undefined') {
      return undefined;
    }
    const el = popoverRef.current;
    if (!el) {
      return undefined;
    }
    let lastHeight = 0;
    const reportHeight = (rawHeight: number) => {
      const nextHeight = Math.ceil(rawHeight);
      if (nextHeight > 0 && nextHeight !== lastHeight) {
        lastHeight = nextHeight;
        void bridge.resizePopover?.(nextHeight)?.catch(() => undefined);
      }
    };
    reportHeight(el.getBoundingClientRect().height);
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const boxHeight = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
        reportHeight(boxHeight);
      }
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [activeView, bridge]);

  async function openLink(label: string, fn: () => Promise<unknown>, hideOnSuccess = false) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await fn();
      if (hideOnSuccess) {
        setConfirmingStop(false);
        void bridge.hide().catch(() => undefined);
      }
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : `Failed to ${label}`);
    }
  }

  async function handleCancelOperation() {
    setCancelling(true);
    try {
      const cancelled = await bridge.cancelOperation();
      if (cancelled) {
        cancelRequestedRef.current = true;
      } else {
        cancelRequestedRef.current = false;
        setCancelling(false);
      }
    } catch (err: unknown) {
      cancelRequestedRef.current = false;
      setCancelling(false);
      useDesktopStore
        .getState()
        .setErrorMessage(err instanceof Error ? err.message : 'Failed to cancel operation');
    }
  }

  async function runAction(name: string, fn: () => Promise<unknown>) {
    const store = useDesktopStore.getState();
    cancelRequestedRef.current = false;
    setCancelling(false);
    store.setBusyAction(name);
    store.setErrorMessage(null);
    try {
      await fn();
      const nextStatus = await bridge.getStatus();
      store.setStatus(nextStatus);
      if (name === 'install' && nextStatus.state === 'running') {
        try {
          await bridge.openSetupWizard();
        } catch {
          // Non-fatal: the user can open setup manually.
        }
      }
    } catch (err: unknown) {
      if (!cancelRequestedRef.current) {
        store.setErrorMessage(err instanceof Error ? err.message : `${name} failed`);
      }
    } finally {
      cancelRequestedRef.current = false;
      setCancelling(false);
      setConfirmingStop(false);
      store.setProgress(null);
      store.setBusyAction(null);
    }
  }

  async function refreshLogs() {
    const store = useDesktopStore.getState();
    store.setLogsState({ kind: 'loading' });
    try {
      const lines = await bridge.getLogs(200);
      store.setLogsState({ kind: 'ready', lines });
    } catch (err: unknown) {
      store.setLogsState({
        kind: 'error',
        message: err instanceof Error ? err.message : 'Failed to load logs',
      });
    }
  }

  function handleToggleLogs() {
    const store = useDesktopStore.getState();
    const nextOpen = !store.logsOpen;
    store.setLogsOpen(nextOpen);
    if (nextOpen) {
      void refreshLogs();
    }
  }

  async function handleSetVMResources(cpus: number, memoryGib: number) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.setVMResources(cpus, memoryGib);
      store.setVMResources({ cpus, memory_gib: memoryGib });
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to update VM resources');
    }
  }

  async function handleUpdatePrefs(nextPrefs: DesktopPrefs) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      const saved = await bridge.setPreferences(nextPrefs);
      store.setPrefs(saved);
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to update preferences');
    }
  }

  async function refreshUpdateState() {
    try {
      const [nextUpdates, nextVersion] = await Promise.all([
        bridge.checkAllUpdates(),
        bridge.getVersionInfo(),
      ]);
      setAllUpdates(nextUpdates);
      useDesktopStore.getState().setVersionInfo(nextVersion);
    } catch {
      // Non-fatal: update status and version will refresh on next check.
    }
  }

  async function handleCheckUpdates() {
    setCheckingUpdates(true);
    try {
      const [info, nextVersion] = await Promise.all([
        bridge.checkAllUpdates(),
        bridge.getVersionInfo().catch(() => null),
      ]);
      setAllUpdates(info);
      if (nextVersion) {
        useDesktopStore.getState().setVersionInfo(nextVersion);
      }
      if (info.any_update) {
        setUpdateDismissed(false);
      }
    } catch (err: unknown) {
      useDesktopStore
        .getState()
        .setErrorMessage(err instanceof Error ? err.message : 'Failed to check for updates');
    } finally {
      setCheckingUpdates(false);
    }
  }

  async function handleApplyClusterUpdates() {
    await runAction('update', async () => {
      await bridge.applyClusterUpdates();
      await refreshUpdateState();
    });
  }

  async function handleRefreshRuntime() {
    await runAction('repull', async () => {
      await bridge.repullVMImage();
      await refreshUpdateState();
    });
  }

  function handleDismissSelfUpdateError() {
    setSelfUpdateError(null);
    useDesktopStore.getState().setLastSelfUpdateError(null);
    void bridge.clearSelfUpdateError?.()?.catch(() => undefined);
  }

  async function handleUpdateDesktopApp() {
    if (!bridge.updateDesktopApp) {
      setSelfUpdateError('In-app self-update is unavailable in this build.');
      return;
    }
    const store = useDesktopStore.getState();
    cancelRequestedRef.current = false;
    setCancelling(false);
    setSelfUpdateError(null);
    store.setLastSelfUpdateError(null);
    store.setBusyAction('self_update');
    try {
      const relaunching = await bridge.updateDesktopApp();
      if (!relaunching) {
        store.setProgress(null);
        store.setBusyAction(null);
        try {
          const info = await bridge.checkAllUpdates();
          setAllUpdates(info);
        } catch {
          // Non-fatal: update status will refresh on next check.
        }
      }
    } catch (err: unknown) {
      store.setProgress(null);
      store.setBusyAction(null);
      setSelfUpdateError(err instanceof Error ? err.message : 'Failed to update Aerial Desktop');
    }
  }

  const activeSelfUpdateError = selfUpdateError ?? lastSelfUpdateError;
  const desktopReleaseURL = allUpdates?.desktop.release_url;

  if (activeView === 'settings') {
    return (
      <Suspense
        fallback={
          <main className="mx-auto flex max-w-[560px] flex-col gap-4 overscroll-contain px-5 py-6">
            <Spinner size="sm" label="Loading settings..." srOnly={false} />
          </main>
        }
      >
        <SettingsView
          allUpdates={allUpdates}
          checkingUpdates={checkingUpdates}
          cancelling={cancelling}
          selfUpdateError={activeSelfUpdateError}
          onSetVMResources={(cpus, mem) => void handleSetVMResources(cpus, mem)}
          onGetBuildConcurrency={() => bridge.getBuildConcurrency()}
          onSetBuildConcurrency={(n) => bridge.setBuildConcurrency(n)}
          onUpdatePrefs={(p) => void handleUpdatePrefs(p)}
          onCheckUpdates={() => void handleCheckUpdates()}
          onApplyClusterUpdates={() => void handleApplyClusterUpdates()}
          onUpdateDesktopApp={() => void handleUpdateDesktopApp()}
          onDismissSelfUpdateError={handleDismissSelfUpdateError}
          onRefreshRuntime={() => void handleRefreshRuntime()}
          onReset={() => void runAction('reset', () => bridge.reset())}
          onCancelOperation={() => void handleCancelOperation()}
          onToggleLogs={handleToggleLogs}
          onRefreshLogs={() => void refreshLogs()}
          onCopyDiagnostics={() => bridge.buildDiagnostics()}
          onOpenLogFolder={() => void openLink('open log folder', () => bridge.openLogFolder())}
          onOpenURL={(url) => void openLink('open link', () => bridge.openURL(url))}
          onProfileRender={onProfileRender}
        />
      </Suspense>
    );
  }

  if (activeView === 'onboarding') {
    return (
      <Suspense
        fallback={
          <main className="relative flex min-h-screen items-center justify-center overscroll-contain px-6 pt-14 pb-6">
            <Spinner size="sm" label="Loading..." srOnly={false} />
          </main>
        }
      >
        <OnboardingView
          cancelling={cancelling}
          onInstall={() => void runAction('install', () => bridge.start())}
          onCancelOperation={() => void handleCancelOperation()}
          onOpenSetupWizard={() => void openLink('open setup', () => bridge.openSetupWizard())}
        />
      </Suspense>
    );
  }

  const isRunning = status.state === 'running';
  const isBusy = busyAction !== null;
  const isCancellable =
    (busyAction === 'install' || busyAction === 'start' || busyAction === 'repull') &&
    progress?.non_cancellable !== true &&
    progress?.stage !== 'refreshing';
  const isFreshInstall = statusLoaded && (status.state === 'not_installed' || busyAction === 'install');
  const showUpdateBanner = allUpdates?.any_update === true && !updateDismissed;
  const updateBannerItems: string[] = [];
  if (allUpdates?.desktop.update_available) {
    updateBannerItems.push(
      allUpdates.desktop.latest_version
        ? `Desktop App ${allUpdates.desktop.latest_version}`
        : 'Desktop App',
    );
  }
  if (allUpdates?.runtime.update_available) {
    updateBannerItems.push(
      allUpdates.runtime.latest_version
        ? `VM Runtime ${allUpdates.runtime.latest_version}`
        : 'VM Runtime',
    );
  }
  if (allUpdates?.core.update_available) {
    const svcCount = allUpdates.core.changed_services?.length ?? 0;
    updateBannerItems.push(
      svcCount > 0
        ? `Aerial Core (${svcCount} ${svcCount === 1 ? 'service' : 'services'} + skills)`
        : 'Aerial Core (services + skills)',
    );
  }
  const hasDiscordLink = Boolean(wizard?.discord_channel_url || wizard?.discord_web_url);
  const discordSubtitle = wizard?.discord_channel_name
    ? `#${wizard.discord_channel_name}`
    : 'Open channel';
  const showStopConfirm = confirmingStop && isRunning && !isBusy;

  return (
    <main className="mx-auto flex max-w-[340px] flex-col gap-2.5 overscroll-contain p-3" ref={popoverRef}>
      <PopoverStatusHeader onRender={onHeaderRender} />

      {showUpdateBanner && allUpdates ? (
        <Banner
          tone="info"
          size="sm"
          role="status"
          aria-label="Updates available"
          title="Updates available"
          dismissLabel="Dismiss update"
          onDismiss={() => setUpdateDismissed(true)}
          className="border-accent bg-[var(--ae-glass-card)] px-2.5 py-2"
        >
          <div className="flex flex-col gap-1.5">
            <span className="text-[11px] leading-[1.35] text-ink-muted">
              {updateBannerItems.join(' · ')}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {allUpdates.any_cluster ? (
                <Button
                  variant="primary"
                  size="sm"
                  className="h-7 px-2.5"
                  disabled={isBusy}
                  onClick={() => void handleApplyClusterUpdates()}
                >
                  {busyAction === 'update' ? 'Updating...' : 'Update'}
                </Button>
              ) : null}
              {allUpdates.desktop.update_available ? (
                supportsSelfUpdate ? (
                  <Button
                    variant={allUpdates.any_cluster ? 'secondary' : 'primary'}
                    size="sm"
                    className="h-7 px-2.5"
                    disabled={isBusy}
                    onClick={() => void handleUpdateDesktopApp()}
                  >
                    {busyAction === 'self_update'
                      ? 'Updating...'
                      : activeSelfUpdateError
                        ? 'Retry Update'
                        : 'Update & Relaunch'}
                  </Button>
                ) : desktopReleaseURL ? (
                  <Button
                    variant={allUpdates.any_cluster ? 'secondary' : 'primary'}
                    size="sm"
                    className="h-7 px-2.5"
                    onClick={() =>
                      void openLink('open release notes', () => bridge.openURL(desktopReleaseURL))
                    }
                  >
                    Download App
                  </Button>
                ) : null
              ) : null}
            </div>
          </div>
        </Banner>
      ) : null}

      {activeSelfUpdateError ? (
        <Banner
          tone="danger"
          size="sm"
          dismissLabel="Dismiss update error"
          onDismiss={handleDismissSelfUpdateError}
          className="px-2.5 py-2"
        >
          <div className="flex flex-col gap-2">
            <span className="break-words">{activeSelfUpdateError}</span>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                size="sm"
                className="h-7 px-2.5"
                disabled={isBusy}
                onClick={() => void handleUpdateDesktopApp()}
              >
                {busyAction === 'self_update' ? 'Updating...' : 'Retry Update'}
              </Button>
              {desktopReleaseURL ? (
                <button
                  type="button"
                  className="cursor-pointer border-0 bg-transparent p-0 text-[11px] font-medium text-ink-muted underline underline-offset-2 transition-[color,opacity] duration-120 ease-out hover:not-disabled:text-ink focus-visible:rounded-[3px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:cursor-not-allowed disabled:opacity-55 motion-reduce:transition-none"
                  onClick={() =>
                    void openLink('open release notes', () => bridge.openURL(desktopReleaseURL))
                  }
                >
                  Download manually
                </button>
              ) : null}
            </div>
          </div>
        </Banner>
      ) : null}

      {errorMessage ? (
        <Banner
          tone="danger"
          size="sm"
          dismissLabel="Dismiss error"
          onDismiss={() => useDesktopStore.getState().setErrorMessage(null)}
          className="px-2.5 py-2"
        >
          <span className="break-words">{errorMessage}</span>
        </Banner>
      ) : null}

      <ProgressBanner
        onCancel={isCancellable ? () => void handleCancelOperation() : undefined}
        cancelling={cancelling}
      />

      {statusLoaded ? (
        <section className="flex flex-col gap-2" aria-label="Primary actions">
          {isFreshInstall ? (
            <Card
              variant="glass"
              size="sm"
              className="gap-2.5 rounded-[10px] border-[0.5px] border-[rgb(var(--ae-accent-rgb)/0.34)] [background:linear-gradient(180deg,rgb(var(--ae-accent-rgb)/0.14)_0%,rgb(var(--ae-accent-rgb)/0.05)_100%),var(--ae-glass-card)] p-3"
            >
              <ol className="m-0 flex list-none items-center gap-2.5 p-0" aria-label="Setup steps">
                <li
                  className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-semibold text-ink"
                  data-step-state="active"
                  aria-current="step"
                >
                  <span
                    className="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full bg-[rgb(var(--ae-accent-rgb)/0.22)] text-[10px] font-semibold text-accent tabular-nums"
                    aria-hidden="true"
                  >
                    1
                  </span>
                  <span className="truncate">Install Runtime</span>
                </li>
                <li
                  className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-ink-muted"
                  data-step-state="pending"
                >
                  <span
                    className="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full bg-[rgb(var(--ae-ink-muted-rgb)/0.16)] text-[10px] font-semibold text-ink-muted tabular-nums"
                    aria-hidden="true"
                  >
                    2
                  </span>
                  <span className="truncate">Finish Setup</span>
                </li>
              </ol>
              <p className="m-0 text-xs leading-[1.45] text-ink-muted">
                Downloads the local runtime once (~2–5 min)
              </p>
              <Button
                variant="primary"
                size="sm"
                className="w-full font-semibold"
                disabled={isBusy}
                onClick={() => void runAction('install', () => bridge.start())}
              >
                {busyAction === 'install' ? 'Setting Up...' : 'Set Up Aerial'}
              </Button>
            </Card>
          ) : isRunning ? (
            <>
              {setupComplete ? (
                <>
                  <Toolbar.Root
                    aria-label="Quick actions"
                    className={cn(
                      'grid gap-2 rounded-none border-0 bg-transparent p-0',
                      hasDiscordLink ? 'grid-cols-2' : 'grid-cols-1',
                    )}
                  >
                    <Toolbar.Button
                      focusableWhenDisabled={false}
                      className="flex h-auto min-w-0 flex-col items-stretch justify-start gap-2.5 rounded-[10px] border-[0.5px] border-[rgb(var(--ae-accent-rgb)/0.34)] [background:linear-gradient(180deg,rgb(var(--ae-accent-rgb)/0.14)_0%,rgb(var(--ae-accent-rgb)/0.05)_100%),var(--ae-glass-card)] p-2.5 text-left whitespace-normal text-ink shadow-[var(--ae-glass-highlight)] transition-[background-color,border-color,transform,opacity] duration-130 ease-out hover:not-disabled:border-accent hover:not-disabled:[background:linear-gradient(180deg,rgb(var(--ae-accent-rgb)/0.2)_0%,rgb(var(--ae-accent-rgb)/0.08)_100%),rgb(var(--ae-surface-elevated-rgb)/0.72)] motion-safe:active:not-disabled:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent focus-visible:ring-0 focus-visible:ring-offset-0 data-[disabled]:opacity-55 motion-reduce:transition-none"
                      disabled={isBusy}
                      onClick={() => void openLink('open console', () => bridge.openConsole(), true)}
                    >
                      <div className="flex items-center justify-between gap-1.5">
                        <span
                          className="inline-flex size-6 shrink-0 items-center justify-center rounded-[7px] bg-[rgb(var(--ae-accent-rgb)/0.18)] text-accent"
                          aria-hidden="true"
                        >
                          {CONSOLE_GRID_ICON}
                        </span>
                        <span
                          className="inline-flex shrink-0 items-center justify-center text-ink-muted"
                          aria-hidden="true"
                        >
                          {EXTERNAL_ARROW_ICON}
                        </span>
                      </div>
                      <div className="flex min-w-0 flex-col gap-px">
                        <span className="truncate text-[13px] font-semibold text-ink">Console</span>
                        <span className="truncate text-[11px] font-normal text-ink-muted">
                          Open dashboard
                        </span>
                      </div>
                    </Toolbar.Button>
                    {hasDiscordLink ? (
                      <Toolbar.Button
                        focusableWhenDisabled={false}
                        className="flex h-auto min-w-0 flex-col items-stretch justify-start gap-2.5 rounded-[10px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-2.5 text-left whitespace-normal text-ink shadow-[var(--ae-glass-highlight)] transition-[background-color,border-color,transform,opacity] duration-130 ease-out hover:not-disabled:border-accent hover:not-disabled:bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] motion-safe:active:not-disabled:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent focus-visible:ring-0 focus-visible:ring-offset-0 data-[disabled]:opacity-55 motion-reduce:transition-none"
                        disabled={isBusy}
                        onClick={() =>
                          void openLink('open Discord', () => bridge.openDiscord(), true)
                        }
                      >
                        <div className="flex items-center justify-between gap-1.5">
                          <span
                            className="inline-flex size-6 shrink-0 items-center justify-center rounded-[7px] bg-[rgb(var(--ae-info-rgb)/0.18)] text-info"
                            aria-hidden="true"
                          >
                            {DISCORD_CHAT_ICON}
                          </span>
                          <span
                            className="inline-flex shrink-0 items-center justify-center text-ink-muted"
                            aria-hidden="true"
                          >
                            {EXTERNAL_ARROW_ICON}
                          </span>
                        </div>
                        <div className="flex min-w-0 flex-col gap-px">
                          <span className="truncate text-[13px] font-semibold text-ink">
                            Discord
                          </span>
                          <span className="truncate text-[11px] font-normal text-ink-muted">
                            {discordSubtitle}
                          </span>
                        </div>
                      </Toolbar.Button>
                    ) : null}
                  </Toolbar.Root>
                  <Card
                    variant="glass"
                    size="sm"
                    className="gap-0 overflow-hidden rounded-[10px] border-[0.5px] p-0"
                  >
                    <button
                      type="button"
                      className="flex w-full min-w-0 cursor-pointer items-center justify-between gap-2.5 border-0 bg-transparent px-2.5 py-2 text-left text-[13px] font-medium text-ink transition-[background-color,transform,opacity] duration-120 ease-out hover:not-disabled:bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] motion-safe:active:not-disabled:scale-[0.99] focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent disabled:cursor-not-allowed disabled:opacity-55 motion-reduce:transition-none"
                      disabled={isBusy}
                      onClick={() =>
                        void openLink('manage connections', () => bridge.openConnections(), true)
                      }
                    >
                      <span className="inline-flex min-w-0 items-center gap-2">
                        <span
                          className="inline-flex size-6 shrink-0 items-center justify-center rounded-[7px] bg-[rgb(var(--ae-ok-rgb)/0.18)] text-ok"
                          aria-hidden="true"
                        >
                          {PLUG_ICON}
                        </span>
                        <span className="truncate text-[13px] font-medium text-ink">
                          Connections
                        </span>
                      </span>
                      <span className="shrink-0 text-xs font-medium text-ink-muted" aria-hidden="true">
                        Manage ›
                      </span>
                    </button>
                  </Card>
                </>
              ) : (
                <Card
                  variant="glass"
                  size="sm"
                  className="gap-2.5 rounded-[10px] border-[0.5px] border-[rgb(var(--ae-accent-rgb)/0.34)] [background:linear-gradient(180deg,rgb(var(--ae-accent-rgb)/0.14)_0%,rgb(var(--ae-accent-rgb)/0.05)_100%),var(--ae-glass-card)] p-3"
                >
                  <ol className="m-0 flex list-none items-center gap-2.5 p-0" aria-label="Setup steps">
                    <li
                      className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-ok"
                      data-step-state="done"
                    >
                      <span
                        className="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full bg-[rgb(var(--ae-ok-rgb)/0.2)] text-[10px] font-semibold text-ok tabular-nums"
                        aria-hidden="true"
                      >
                        {CHECK_ICON}
                      </span>
                      <span className="truncate">Install Runtime</span>
                    </li>
                    <li
                      className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-semibold text-ink"
                      data-step-state="active"
                      aria-current="step"
                    >
                      <span
                        className="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full bg-[rgb(var(--ae-accent-rgb)/0.22)] text-[10px] font-semibold text-accent tabular-nums"
                        aria-hidden="true"
                      >
                        2
                      </span>
                      <span className="truncate">Finish Setup</span>
                    </li>
                  </ol>
                  <p className="m-0 text-xs leading-[1.45] text-ink-muted">
                    Connect Discord, AI keys &amp; persona in your browser
                  </p>
                  <Button
                    variant="primary"
                    size="sm"
                    className="w-full font-semibold"
                    disabled={isBusy}
                    onClick={() =>
                      void openLink('open setup', () => bridge.openSetupWizard(), true)
                    }
                  >
                    <span>Open Setup Wizard</span>
                    {EXTERNAL_ARROW_ICON}
                  </Button>
                </Card>
              )}
              <Toolbar.Root
                aria-label="Service controls"
                className="grid grid-cols-2 gap-[3px] rounded-lg border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-segmented-track)] p-[3px]"
              >
                {showStopConfirm ? (
                  <>
                    <Toolbar.Button
                      key="confirm-stop"
                      focusableWhenDisabled={false}
                      className="h-auto rounded-md border-0 bg-danger px-2.5 py-1.5 text-xs font-semibold text-canvas transition-[background-color,color,transform,opacity] duration-120 ease-out hover:bg-danger/90 hover:text-canvas motion-safe:active:not-disabled:scale-[0.98] motion-reduce:transition-none"
                      onClick={() => void runAction('stop', () => bridge.stop())}
                    >
                      Confirm Stop
                    </Toolbar.Button>
                    <Toolbar.Button
                      key="cancel-stop"
                      focusableWhenDisabled={false}
                      autoFocus
                      className="h-auto rounded-md border-0 px-2.5 py-1.5 text-xs font-medium text-ink transition-[background-color,color,transform,opacity] duration-120 ease-out hover:not-disabled:bg-[var(--ae-segmented-active-bg)] hover:not-disabled:text-ink hover:not-disabled:shadow-[var(--ae-segmented-active-shadow)] motion-safe:active:not-disabled:scale-[0.98] motion-reduce:transition-none"
                      onClick={() => setConfirmingStop(false)}
                    >
                      Cancel
                    </Toolbar.Button>
                  </>
                ) : (
                  <>
                    <Toolbar.Button
                      key="restart"
                      focusableWhenDisabled={false}
                      className="h-auto rounded-md border-0 px-2.5 py-1.5 text-xs font-medium text-ink transition-[background-color,color,transform,opacity] duration-120 ease-out hover:not-disabled:bg-[var(--ae-segmented-active-bg)] hover:not-disabled:text-ink hover:not-disabled:shadow-[var(--ae-segmented-active-shadow)] motion-safe:active:not-disabled:scale-[0.98] motion-reduce:transition-none"
                      disabled={isBusy}
                      onClick={() => void runAction('restart', () => bridge.restart())}
                    >
                      {busyAction === 'restart' ? 'Restarting...' : 'Restart'}
                    </Toolbar.Button>
                    <Toolbar.Button
                      key="stop"
                      focusableWhenDisabled={false}
                      className="h-auto rounded-md border-0 px-2.5 py-1.5 text-xs font-medium text-danger transition-[background-color,color,transform,opacity] duration-120 ease-out hover:not-disabled:bg-[rgb(var(--ae-danger-rgb)/0.16)] hover:not-disabled:text-danger motion-safe:active:not-disabled:scale-[0.98] motion-reduce:transition-none"
                      disabled={isBusy}
                      onClick={() => setConfirmingStop(true)}
                    >
                      {busyAction === 'stop' ? 'Stopping...' : 'Stop'}
                    </Toolbar.Button>
                  </>
                )}
              </Toolbar.Root>
            </>
          ) : (
            <Button
              variant="primary"
              size="sm"
              className="w-full font-semibold"
              disabled={isBusy || status.state === 'starting'}
              onClick={() => void runAction('start', () => bridge.start())}
            >
              {busyAction === 'start' || status.state === 'starting' ? 'Starting...' : 'Start Aerial'}
            </Button>
          )}
        </section>
      ) : null}

      <nav
        className="flex flex-col gap-0.5 border-t-[0.5px] border-[var(--ae-glass-hairline)] pt-2"
        aria-label="Application menu"
      >
        <button
          type="button"
          className="group flex w-full cursor-pointer items-center justify-between rounded-md border-0 bg-transparent px-2 py-1.5 text-left text-[13px] font-medium text-ink transition-[background-color,color,transform] duration-120 ease-out hover:not-disabled:bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] motion-safe:active:not-disabled:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none"
          onClick={() => void openLink('open settings', () => bridge.showSettings(), true)}
        >
          <span className="inline-flex min-w-0 items-center gap-2">
            <span
              className="inline-flex shrink-0 items-center justify-center text-ink-muted"
              aria-hidden="true"
            >
              {SETTINGS_GEAR_ICON}
            </span>
            <span>Settings</span>
          </span>
          <span className="text-[11px] text-ink-muted tabular-nums" aria-hidden="true">
            ⌘,
          </span>
        </button>
        <button
          type="button"
          className="group flex w-full cursor-pointer items-center justify-between rounded-md border-0 bg-transparent px-2 py-1.5 text-left text-[13px] font-medium text-ink transition-[background-color,color,transform] duration-120 ease-out hover:not-disabled:bg-[rgb(var(--ae-danger-rgb)/0.14)] hover:not-disabled:text-danger motion-safe:active:not-disabled:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none"
          onClick={() => void openLink('quit Aerial', () => bridge.quit())}
        >
          <span className="inline-flex min-w-0 items-center gap-2">
            <span
              className="inline-flex shrink-0 items-center justify-center text-ink-muted group-hover:text-danger"
              aria-hidden="true"
            >
              {POWER_ICON}
            </span>
            <span>Quit Aerial</span>
          </span>
          <span
            className="text-[11px] text-ink-muted tabular-nums group-hover:text-danger"
            aria-hidden="true"
          >
            ⌘Q
          </span>
        </button>
      </nav>
    </main>
  );
}

export default App;
