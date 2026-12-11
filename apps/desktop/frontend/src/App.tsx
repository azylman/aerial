import { Suspense, lazy, useEffect, useRef, useState } from 'react';
import { defaultDesktopBridge } from './bridge';
import { ProgressBanner } from './components/ProgressBanner';
import { useDesktopStore } from './store/desktopStore';
import type {
  DesktopBridge,
  DesktopPrefs,
  DesktopUpdateInfo,
  ResourceProfile,
  VMState,
} from './types';
import './styles.css';

const LogDrawer = lazy(() => import('./components/LogDrawer'));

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

const HIDE_ICON = (
  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path d="M3 3.25H13" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
    <path
      d="M8 12.75V6.25M8 6.25L4.75 9.5M8 6.25L11.25 9.5"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const PROFILE_SPECS: Readonly<
  Record<ResourceProfile, { readonly cpus: number; readonly memoryGib: number }>
> = {
  standard: { cpus: 4, memoryGib: 10 },
  compact: { cpus: 2, memoryGib: 8 },
};

export interface ProfileToggleProps {
  readonly onSelect: (profile: ResourceProfile) => void;
  readonly onRender?: (() => void) | undefined;
}

export function ProfileToggle({ onSelect, onRender }: ProfileToggleProps) {
  onRender?.();
  const profile = useDesktopStore((s) => s.profile);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const isRunning = useDesktopStore((s) => s.status.state === 'running');
  const runningCpus = useDesktopStore((s) => s.status.cpus);
  const runningMemoryGib = useDesktopStore((s) => s.status.memory_gib);
  const [changedWhileRunning, setChangedWhileRunning] = useState(false);

  const expected = PROFILE_SPECS[profile];
  const hasReportedSpecs = runningCpus !== undefined && runningMemoryGib !== undefined;
  const specMismatch =
    hasReportedSpecs && (runningCpus !== expected.cpus || runningMemoryGib !== expected.memoryGib);
  const showRestartHint = isRunning && (hasReportedSpecs ? specMismatch : changedWhileRunning);

  function handleSelect(next: ResourceProfile) {
    if (isRunning && next !== profile) {
      setChangedWhileRunning(true);
    }
    onSelect(next);
  }

  return (
    <section className="card" aria-label="Resource profile">
      <h2 className="section-title">Resource Profile</h2>
      <div className="profile-grid">
        <button
          type="button"
          className="btn profile-btn"
          aria-pressed={profile === 'standard'}
          disabled={busyAction !== null}
          onClick={() => handleSelect('standard')}
        >
          <span>Standard</span>
          <span className="profile-sub tabular-nums">4 CPUs · 10 GiB</span>
        </button>
        <button
          type="button"
          className="btn profile-btn"
          aria-pressed={profile === 'compact'}
          disabled={busyAction !== null}
          onClick={() => handleSelect('compact')}
        >
          <span>Compact</span>
          <span className="profile-sub tabular-nums">2 CPUs · 8 GiB</span>
        </button>
      </div>
      {showRestartHint ? (
        <p className="profile-hint" role="note">
          Restart cluster to apply new profile
        </p>
      ) : null}
    </section>
  );
}

export interface PreferencesCardProps {
  readonly onUpdate: (prefs: DesktopPrefs) => void;
}

export function PreferencesCard({ onUpdate }: PreferencesCardProps) {
  const prefs = useDesktopStore((s) => s.prefs);
  const busyAction = useDesktopStore((s) => s.busyAction);

  return (
    <section className="card" aria-label="Preferences">
      <h2 className="section-title">Preferences</h2>
      <div className="prefs-list">
        <div className="pref-row">
          <span className="pref-label" id="pref-launch-label">
            Launch at Login
          </span>
          <button
            type="button"
            role="switch"
            className="switch-btn"
            aria-labelledby="pref-launch-label"
            aria-checked={prefs.launch_at_login}
            disabled={busyAction !== null}
            onClick={() =>
              onUpdate({
                ...prefs,
                launch_at_login: !prefs.launch_at_login,
              })
            }
          >
            <span className="switch-thumb" aria-hidden="true" />
          </button>
        </div>
        <div className="pref-row">
          <span className="pref-label" id="pref-autostart-label">
            Auto-start VM
          </span>
          <button
            type="button"
            role="switch"
            className="switch-btn"
            aria-labelledby="pref-autostart-label"
            aria-checked={prefs.auto_start_vm}
            disabled={busyAction !== null}
            onClick={() =>
              onUpdate({
                ...prefs,
                auto_start_vm: !prefs.auto_start_vm,
              })
            }
          >
            <span className="switch-thumb" aria-hidden="true" />
          </button>
        </div>
      </div>
    </section>
  );
}

export interface AppProps {
  readonly bridge?: DesktopBridge;
  readonly onProfileRender?: () => void;
}

export function App({ bridge = defaultDesktopBridge, onProfileRender }: AppProps) {
  const status = useDesktopStore((s) => s.status);
  const statusLoaded = useDesktopStore((s) => s.statusLoaded);
  const supportsResourceProfile = useDesktopStore((s) => s.supportsResourceProfile);
  const versionInfo = useDesktopStore((s) => s.versionInfo);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const errorMessage = useDesktopStore((s) => s.errorMessage);
  const logsOpen = useDesktopStore((s) => s.logsOpen);

  const [confirmReset, setConfirmReset] = useState(false);
  const [confirmQuit, setConfirmQuit] = useState(false);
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
          store.setErrorMessage(err instanceof Error ? err.message : 'Failed to load VM status');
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
    });

    return () => {
      active = false;
      unsubscribe();
    };
  }, [bridge]);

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
          // Non-fatal: the user can still open the Setup Wizard manually from Workspace.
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

  async function handleHide() {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.hide();
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to hide Aerial');
    }
  }

  async function handleQuit() {
    if (status.state === 'running') {
      setConfirmQuit((prev) => !prev);
      return;
    }
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.quit();
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to quit Aerial');
    }
  }

  async function handleQuitTrayOnly() {
    setConfirmQuit(false);
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.quit();
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to quit Aerial');
    }
  }

  async function handleStopAndQuit() {
    setConfirmQuit(false);
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.stopAndQuit();
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to stop and quit Aerial');
    }
  }

  useEffect(() => {
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key !== 'Escape') {
        return;
      }
      if (confirmReset) {
        setConfirmReset(false);
        return;
      }
      if (confirmQuit) {
        setConfirmQuit(false);
        return;
      }
      void handleHide();
    }
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [confirmReset, confirmQuit, bridge]);

  const isRunning = status.state === 'running';
  const isBusy = busyAction !== null;
  const isCancellable =
    busyAction === 'install' || busyAction === 'start' || busyAction === 'repull';
  const isFreshInstall = statusLoaded && (status.state === 'not_installed' || busyAction === 'install');
  const vmSpecParts: string[] = [];
  if (typeof status.cpus === 'number' && status.cpus > 0) {
    vmSpecParts.push(`${status.cpus} CPUs`);
  }
  if (typeof status.memory_gib === 'number' && status.memory_gib > 0) {
    vmSpecParts.push(`${status.memory_gib} GiB RAM`);
  }
  if (typeof status.disk_gib === 'number' && status.disk_gib > 0) {
    vmSpecParts.push(`${status.disk_gib} GiB disk`);
  }
  if (typeof status.arch === 'string' && status.arch.length > 0) {
    vmSpecParts.push(status.arch);
  }
  const showUpdateBanner = updateInfo?.update_available === true && !updateDismissed;
  const badgeState = !statusLoaded
    ? 'checking'
    : busyAction === 'install'
      ? 'starting'
      : status.state;
  const badgeLabel = !statusLoaded
    ? 'Checking...'
    : busyAction === 'install'
      ? 'Installing'
      : STATE_LABELS[status.state];

  return (
    <main className="popover-shell">
      <header className="header-row">
        <div className="brand-group">
          {LOGO_ICON}
          <h1 className="app-title">Aerial</h1>
        </div>
        <div className="header-right">
          <span className="status-badge" data-state={badgeState} role="status">
            <span className="status-dot" aria-hidden="true" />
            <span>{badgeLabel}</span>
          </span>
          <button
            type="button"
            className="btn tray-hide-btn"
            aria-label="Hide to menu bar"
            title="Hide to menu bar (Esc)"
            onClick={() => void handleHide()}
          >
            {HIDE_ICON}
            <span>Hide</span>
          </button>
        </div>
      </header>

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

      {isFreshInstall ? (
        <section className="card card-hero" aria-label="First-time install">
          <div className="section-head">
            <h2 className="section-title">First-Time Install</h2>
            <span className="time-chip">One-time · ~2–5 min</span>
          </div>
          <p className="helper-text">
            Downloads the VM image and initializes your local cluster. Future starts are much faster.
          </p>
          <button
            type="button"
            className="btn btn-primary btn-full"
            disabled={isBusy}
            onClick={() => void runAction('install', () => bridge.start())}
          >
            {busyAction === 'install' ? 'Installing...' : 'Install Aerial'}
          </button>
        </section>
      ) : null}

      {statusLoaded && !isFreshInstall && isRunning ? (
        <section className="card" aria-label="Quick links">
          <h2 className="section-title">Workspace</h2>
          <div className="primary-actions">
            <button
              type="button"
              className="btn btn-primary"
              disabled={isBusy}
              onClick={() => void openLink('open setup wizard', () => bridge.openSetupWizard())}
            >
              Open Setup Wizard
            </button>
            <button
              type="button"
              className="btn"
              disabled={isBusy}
              onClick={() => void openLink('open console', () => bridge.openConsole())}
            >
              Open Console
            </button>
          </div>
        </section>
      ) : null}

      {statusLoaded && !isFreshInstall ? (
        <section className="card" aria-label="Cluster lifecycle">
          <h2 className="section-title">Cluster Controls</h2>
          {vmSpecParts.length > 0 ? (
            <p className="vm-specs-strip tabular-nums" aria-label="VM resources">
              {vmSpecParts.join(' · ')}
            </p>
          ) : null}
          {isRunning ? (
            <div className="lifecycle-toolbar" role="toolbar" aria-label="VM controls">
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
              <button
                type="button"
                className="btn btn-danger"
                disabled={isBusy}
                onClick={() => setConfirmReset(true)}
              >
                Reset
              </button>
            </div>
          ) : (
            <div className="lifecycle-row" role="toolbar" aria-label="VM controls">
              <button
                type="button"
                className="btn btn-primary"
                disabled={isBusy || status.state === 'starting'}
                onClick={() => void runAction('start', () => bridge.start())}
              >
                {busyAction === 'start' ? 'Starting...' : 'Start Cluster'}
              </button>
              <button
                type="button"
                className="btn btn-danger"
                disabled={isBusy}
                onClick={() => setConfirmReset(true)}
              >
                Reset
              </button>
            </div>
          )}

          {confirmReset ? (
            <div className="reset-confirm" role="region" aria-label="Confirm reset">
              <span>Delete local VM state?</span>
              <div className="log-drawer-actions">
                <button
                  type="button"
                  className="btn btn-ghost btn-sm"
                  onClick={() => setConfirmReset(false)}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  className="btn btn-danger btn-sm"
                  onClick={() => {
                    setConfirmReset(false);
                    void runAction('reset', () => bridge.reset());
                  }}
                >
                  Confirm Reset
                </button>
              </div>
            </div>
          ) : null}
        </section>
      ) : null}

      {supportsResourceProfile ? (
        <ProfileToggle onSelect={(p) => void handleSelectProfile(p)} onRender={onProfileRender} />
      ) : null}

      <PreferencesCard onUpdate={(p) => void handleUpdatePrefs(p)} />

      <button type="button" className="btn btn-ghost" onClick={handleToggleLogs}>
        {logsOpen ? 'Hide Logs' : 'Show Logs'}
      </button>

      {logsOpen ? (
        <Suspense fallback={<p className="muted-text">Loading log viewer...</p>}>
          <LogDrawer
            onRefresh={() => void refreshLogs()}
            onClose={() => useDesktopStore.getState().setLogsOpen(false)}
            onCopyDiagnostics={() => bridge.buildDiagnostics()}
            onOpenLogFolder={() => void openLink('open log folder', () => bridge.openLogFolder())}
          />
        </Suspense>
      ) : null}

      {confirmQuit ? (
        <div className="quit-confirm" role="region" aria-label="Confirm quit">
          <span>VM is still running. Stop it before quitting?</span>
          <div className="quit-confirm-actions">
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={() => void handleStopAndQuit()}
            >
              Stop &amp; Quit
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              onClick={() => void handleQuitTrayOnly()}
            >
              Quit Tray Only
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              onClick={() => setConfirmQuit(false)}
            >
              Cancel
            </button>
          </div>
        </div>
      ) : null}

      <footer className="footer-row" aria-label="Version and app controls">
        {versionInfo ? (
          <p className="version-meta tabular-nums">
            <span>Desktop {versionInfo.desktop_version}</span>
            <span>VM {versionInfo.vm_version}</span>
          </p>
        ) : null}
        <div className="footer-actions">
          {statusLoaded && !isFreshInstall ? (
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              disabled={isBusy}
              onClick={() => void runAction('repull', () => bridge.repullVMImage())}
            >
              {busyAction === 'repull' ? 'Re-pulling...' : 'Re-pull VM Image'}
            </button>
          ) : null}
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            onClick={() => void handleQuit()}
          >
            Quit Aerial
          </button>
        </div>
      </footer>
    </main>
  );
}

export default App;
