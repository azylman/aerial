import { Suspense, lazy, useEffect, useRef, useState } from 'react';
import { defaultDesktopBridge } from './bridge';
import { ProgressBanner } from './components/ProgressBanner';
import { useDesktopStore } from './store/desktopStore';
import type {
  DesktopBridge,
  DesktopPrefs,
  DesktopUpdateInfo,
  DesktopView,
  ResourceProfile,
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
  const wizard = useDesktopStore((s) => s.wizard);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const errorMessage = useDesktopStore((s) => s.errorMessage);

  const [cancelling, setCancelling] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<DesktopUpdateInfo | null>(null);
  const [updateDismissed, setUpdateDismissed] = useState(false);
  const cancelRequestedRef = useRef(false);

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
      .checkForUpdate()
      .then((info) => {
        if (active) {
          setUpdateInfo(info);
        }
      })
      .catch(() => undefined);

    const unsubscribe = bridge.subscribe({
      onStatus: (st) => {
        useDesktopStore.getState().setStatus(st);
      },
      onProgress: (prog) => {
        useDesktopStore.getState().setProgress(prog);
      },
      onProfile: (prof) => {
        useDesktopStore.getState().setProfile(prof);
      },
      onSnapshot: (snap) => {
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
        void bridge.hide().catch(() => undefined);
      }
    }
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [activeView, bridge]);

  async function openLink(label: string, fn: () => Promise<unknown>) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await fn();
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : `Failed to ${label}`);
    }
  }

  async function handleCancelOperation() {
    cancelRequestedRef.current = true;
    setCancelling(true);
    try {
      await bridge.cancelOperation();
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

  async function handleSelectProfile(profile: ResourceProfile) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.setResourceProfile(profile);
      store.setProfile(profile);
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to update profile');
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

  if (activeView === 'settings') {
    return (
      <Suspense fallback={<main className="settings-shell"><p className="muted-text">Loading settings...</p></main>}>
        <SettingsView
          updateInfo={updateInfo}
          cancelling={cancelling}
          onSelectProfile={(p) => void handleSelectProfile(p)}
          onSetVMResources={(cpus, mem) => void handleSetVMResources(cpus, mem)}
          onGetBuildConcurrency={() => bridge.getBuildConcurrency()}
          onSetBuildConcurrency={(n) => bridge.setBuildConcurrency(n)}
          onUpdatePrefs={(p) => void handleUpdatePrefs(p)}
          onRefreshRuntime={() => void runAction('repull', () => bridge.repullVMImage())}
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
    busyAction === 'install' || busyAction === 'start' || busyAction === 'repull';
  const isFreshInstall = statusLoaded && (status.state === 'not_installed' || busyAction === 'install');
  const showUpdateBanner = updateInfo?.update_available === true && !updateDismissed;
  const connectedApps = wizard?.connected_apps ?? [];
  const hasDiscordLink = Boolean(wizard?.discord_channel_url || wizard?.discord_web_url);

  return (
    <main className="popover-shell">
      <PopoverStatusHeader onRender={onHeaderRender} />

      {showUpdateBanner && updateInfo ? (
        <div className="update-banner" role="status" aria-label="Update available">
          <span className="update-banner-text">
            Update available: {updateInfo.latest_version ?? 'New release'}
          </span>
          <div className="update-banner-actions">
            {updateInfo.release_url ? (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() =>
                  void openLink('open release notes', () =>
                    bridge.openURL(updateInfo.release_url ?? ''),
                  )
                }
              >
                Update
              </button>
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
            <button
              type="button"
              className="btn btn-primary btn-full"
              disabled={isBusy}
              onClick={() => void runAction('install', () => bridge.start())}
            >
              {busyAction === 'install' ? 'Setting Up...' : 'Set Up Aerial'}
            </button>
          ) : isRunning ? (
            <>
              {setupComplete && connectedApps.length > 0 ? (
                <div className="connected-pills" aria-label="Connected apps">
                  {connectedApps.map((app) => (
                    <span key={app} className="connected-pill">
                      <span className="connected-pill-dot" aria-hidden="true" />
                      <span>{app}</span>
                    </span>
                  ))}
                </div>
              ) : null}
              <button
                type="button"
                className="btn btn-primary btn-full"
                disabled={isBusy}
                onClick={() =>
                  setupComplete
                    ? void openLink('open console', () => bridge.openConsole())
                    : void openLink('open setup', () => bridge.openSetupWizard())
                }
              >
                {setupComplete ? 'Open Console' : 'Continue Setup'}
              </button>
              {setupComplete ? (
                <div
                  className={hasDiscordLink ? 'popover-quick-actions' : 'popover-quick-actions-single'}
                  role="toolbar"
                  aria-label="Quick actions"
                >
                  {hasDiscordLink ? (
                    <button
                      type="button"
                      className="btn"
                      disabled={isBusy}
                      onClick={() => void openLink('open Discord', () => bridge.openDiscord())}
                    >
                      Open Discord
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="btn"
                    disabled={isBusy}
                    onClick={() =>
                      void openLink('manage connections', () => bridge.openConnections())
                    }
                  >
                    Manage Connections
                  </button>
                </div>
              ) : null}
              <div className="popover-controls" role="toolbar" aria-label="Service controls">
                <button
                  type="button"
                  className="btn"
                  disabled={isBusy}
                  onClick={() => void runAction('stop', () => bridge.stop())}
                >
                  {busyAction === 'stop' ? 'Stopping...' : 'Stop'}
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={isBusy}
                  onClick={() => void runAction('restart', () => bridge.restart())}
                >
                  {busyAction === 'restart' ? 'Restarting...' : 'Restart'}
                </button>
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
          onClick={() => void openLink('open settings', () => bridge.showSettings())}
        >
          <span>Settings</span>
          <span className="menu-shortcut" aria-hidden="true">⌘,</span>
        </button>
        <button
          type="button"
          className="popover-menu-item"
          onClick={() => void openLink('quit Aerial', () => bridge.stopAndQuit())}
        >
          <span>Quit Aerial</span>
          <span className="menu-shortcut" aria-hidden="true">⌘Q</span>
        </button>
      </nav>
    </main>
  );
}

export default App;
