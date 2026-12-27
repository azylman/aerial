import { Suspense, lazy, useEffect, useRef, useState } from 'react';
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
import './styles.css';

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
    <header className="header-row">
      <div className="brand-group">
        {LOGO_ICON}
        <h1 className="app-title">Aerial</h1>
      </div>
      <span className="status-badge" data-state={badgeState} role="status">
        <span className="status-dot" aria-hidden="true" />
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
      <Suspense fallback={<main className="settings-shell"><p className="muted-text">Loading settings...</p></main>}>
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
      <Suspense fallback={<main className="onboarding-shell"><p className="muted-text">Loading...</p></main>}>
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
    <main className="popover-shell" ref={popoverRef}>
      <PopoverStatusHeader onRender={onHeaderRender} />

      {showUpdateBanner && allUpdates ? (
        <div className="update-banner" role="status" aria-label="Updates available">
          <div className="update-banner-copy">
            <span className="update-banner-title">Updates available</span>
            <span className="update-banner-text">{updateBannerItems.join(' · ')}</span>
          </div>
          <div className="update-banner-actions">
            {allUpdates.any_cluster ? (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                disabled={isBusy}
                onClick={() => void handleApplyClusterUpdates()}
              >
                {busyAction === 'update' ? 'Updating...' : 'Update'}
              </button>
            ) : null}
            {allUpdates.desktop.update_available ? (
              supportsSelfUpdate ? (
                <button
                  type="button"
                  className={allUpdates.any_cluster ? 'btn btn-sm' : 'btn btn-primary btn-sm'}
                  disabled={isBusy}
                  onClick={() => void handleUpdateDesktopApp()}
                >
                  {busyAction === 'self_update'
                    ? 'Updating...'
                    : activeSelfUpdateError
                      ? 'Retry Update'
                      : 'Update & Relaunch'}
                </button>
              ) : desktopReleaseURL ? (
                <button
                  type="button"
                  className={allUpdates.any_cluster ? 'btn btn-sm' : 'btn btn-primary btn-sm'}
                  onClick={() =>
                    void openLink('open release notes', () => bridge.openURL(desktopReleaseURL))
                  }
                >
                  Download App
                </button>
              ) : null
            ) : null}
            <button
              type="button"
              className="error-dismiss-btn"
              aria-label="Dismiss update"
              onClick={() => setUpdateDismissed(true)}
            >
              ×
            </button>
          </div>
        </div>
      ) : null}

      {activeSelfUpdateError ? (
        <div className="error-banner error-banner--actionable" role="alert">
          <div className="error-banner-top">
            <span className="error-banner-text">{activeSelfUpdateError}</span>
            <button
              type="button"
              className="error-dismiss-btn"
              aria-label="Dismiss update error"
              onClick={handleDismissSelfUpdateError}
            >
              ×
            </button>
          </div>
          <div className="error-banner-actions">
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={isBusy}
              onClick={() => void handleUpdateDesktopApp()}
            >
              {busyAction === 'self_update' ? 'Updating...' : 'Retry Update'}
            </button>
            {desktopReleaseURL ? (
              <button
                type="button"
                className="btn-link-subtle"
                onClick={() =>
                  void openLink('open release notes', () => bridge.openURL(desktopReleaseURL))
                }
              >
                Download manually
              </button>
            ) : null}
          </div>
        </div>
      ) : null}

      {errorMessage ? (
        <div className="error-banner" role="alert">
          <span className="error-banner-text">{errorMessage}</span>
          <button
            type="button"
            className="error-dismiss-btn"
            aria-label="Dismiss error"
            onClick={() => useDesktopStore.getState().setErrorMessage(null)}
          >
            ×
          </button>
        </div>
      ) : null}

      <ProgressBanner
        onCancel={isCancellable ? () => void handleCancelOperation() : undefined}
        cancelling={cancelling}
      />

      {statusLoaded ? (
        <section className="popover-primary" aria-label="Primary actions">
          {isFreshInstall ? (
            <div className="setup-hero-card">
              <ol className="setup-hero-steps" aria-label="Setup steps">
                <li className="setup-hero-step" data-step-state="active">
                  <span className="setup-step-badge" aria-hidden="true">
                    1
                  </span>
                  <span className="setup-step-label">Install Runtime</span>
                </li>
                <li className="setup-hero-step" data-step-state="pending">
                  <span className="setup-step-badge" aria-hidden="true">
                    2
                  </span>
                  <span className="setup-step-label">Finish Setup</span>
                </li>
              </ol>
              <p className="setup-hero-copy">
                Downloads the local runtime once (~2–5 min)
              </p>
              <button
                type="button"
                className="btn btn-primary btn-full"
                disabled={isBusy}
                onClick={() => void runAction('install', () => bridge.start())}
              >
                {busyAction === 'install' ? 'Setting Up...' : 'Set Up Aerial'}
              </button>
            </div>
          ) : isRunning ? (
            <>
              {setupComplete ? (
                <>
                  <div
                    className={hasDiscordLink ? 'bento-grid' : 'bento-grid bento-grid--single'}
                    role="toolbar"
                    aria-label="Quick actions"
                  >
                    <button
                      type="button"
                      className="bento-tile bento-tile--accent"
                      disabled={isBusy}
                      onClick={() => void openLink('open console', () => bridge.openConsole(), true)}
                    >
                      <div className="bento-tile-top">
                        <span className="icon-badge icon-badge--accent" aria-hidden="true">
                          {CONSOLE_GRID_ICON}
                        </span>
                        <span className="bento-tile-arrow" aria-hidden="true">
                          {EXTERNAL_ARROW_ICON}
                        </span>
                      </div>
                      <div className="bento-tile-copy">
                        <span className="bento-tile-title">Console</span>
                        <span className="bento-tile-sub">Open dashboard</span>
                      </div>
                    </button>
                    {hasDiscordLink ? (
                      <button
                        type="button"
                        className="bento-tile"
                        disabled={isBusy}
                        onClick={() =>
                          void openLink('open Discord', () => bridge.openDiscord(), true)
                        }
                      >
                        <div className="bento-tile-top">
                          <span className="icon-badge icon-badge--info" aria-hidden="true">
                            {DISCORD_CHAT_ICON}
                          </span>
                          <span className="bento-tile-arrow" aria-hidden="true">
                            {EXTERNAL_ARROW_ICON}
                          </span>
                        </div>
                        <div className="bento-tile-copy">
                          <span className="bento-tile-title">Discord</span>
                          <span className="bento-tile-sub">{discordSubtitle}</span>
                        </div>
                      </button>
                    ) : null}
                  </div>
                  <div className="tray-group">
                    <button
                      type="button"
                      className="tray-row"
                      disabled={isBusy}
                      onClick={() =>
                        void openLink('manage connections', () => bridge.openConnections(), true)
                      }
                    >
                      <span className="tray-row-lead">
                        <span className="icon-badge icon-badge--ok" aria-hidden="true">
                          {PLUG_ICON}
                        </span>
                        <span className="tray-row-title">Connections</span>
                      </span>
                      <span className="tray-row-tail" aria-hidden="true">
                        Manage ›
                      </span>
                    </button>
                  </div>
                </>
              ) : (
                <div className="setup-hero-card">
                  <ol className="setup-hero-steps" aria-label="Setup steps">
                    <li className="setup-hero-step" data-step-state="done">
                      <span className="setup-step-badge" aria-hidden="true">
                        {CHECK_ICON}
                      </span>
                      <span className="setup-step-label">Install Runtime</span>
                    </li>
                    <li className="setup-hero-step" data-step-state="active">
                      <span className="setup-step-badge" aria-hidden="true">
                        2
                      </span>
                      <span className="setup-step-label">Finish Setup</span>
                    </li>
                  </ol>
                  <p className="setup-hero-copy">
                    Connect Discord, AI keys &amp; persona in your browser
                  </p>
                  <button
                    type="button"
                    className="btn btn-primary btn-full"
                    disabled={isBusy}
                    onClick={() =>
                      void openLink('open setup', () => bridge.openSetupWizard(), true)
                    }
                  >
                    <span>Open Setup Wizard</span>
                    {EXTERNAL_ARROW_ICON}
                  </button>
                </div>
              )}
              <div className="runtime-seg-bar" role="toolbar" aria-label="Service controls">
                {showStopConfirm ? (
                  <>
                    <button
                      key="confirm-stop"
                      type="button"
                      className="runtime-seg-btn runtime-seg-btn--danger-solid"
                      onClick={() => void runAction('stop', () => bridge.stop())}
                    >
                      Confirm Stop
                    </button>
                    <button
                      key="cancel-stop"
                      type="button"
                      className="runtime-seg-btn"
                      autoFocus
                      onClick={() => setConfirmingStop(false)}
                    >
                      Cancel
                    </button>
                  </>
                ) : (
                  <>
                    <button
                      key="restart"
                      type="button"
                      className="runtime-seg-btn"
                      disabled={isBusy}
                      onClick={() => void runAction('restart', () => bridge.restart())}
                    >
                      {busyAction === 'restart' ? 'Restarting...' : 'Restart'}
                    </button>
                    <button
                      key="stop"
                      type="button"
                      className="runtime-seg-btn runtime-seg-btn--danger"
                      disabled={isBusy}
                      onClick={() => setConfirmingStop(true)}
                    >
                      {busyAction === 'stop' ? 'Stopping...' : 'Stop'}
                    </button>
                  </>
                )}
              </div>
            </>
          ) : (
            <button
              type="button"
              className="btn btn-primary btn-full"
              disabled={isBusy || status.state === 'starting'}
              onClick={() => void runAction('start', () => bridge.start())}
            >
              {busyAction === 'start' || status.state === 'starting' ? 'Starting...' : 'Start Aerial'}
            </button>
          )}
        </section>
      ) : null}

      <nav className="popover-menu" aria-label="Application menu">
        <button
          type="button"
          className="popover-menu-item"
          onClick={() => void openLink('open settings', () => bridge.showSettings(), true)}
        >
          <span className="popover-menu-item-lead">
            <span className="popover-menu-icon" aria-hidden="true">
              {SETTINGS_GEAR_ICON}
            </span>
            <span>Settings</span>
          </span>
          <span className="menu-shortcut tabular-nums" aria-hidden="true">
            ⌘,
          </span>
        </button>
        <button
          type="button"
          className="popover-menu-item popover-menu-item--danger"
          onClick={() => void openLink('quit Aerial', () => bridge.quit())}
        >
          <span className="popover-menu-item-lead">
            <span className="popover-menu-icon" aria-hidden="true">
              {POWER_ICON}
            </span>
            <span>Quit Aerial</span>
          </span>
          <span className="menu-shortcut tabular-nums" aria-hidden="true">
            ⌘Q
          </span>
        </button>
      </nav>
    </main>
  );
}

export default App;
