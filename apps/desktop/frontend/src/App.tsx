import { Suspense, lazy, useEffect, useState } from 'react';
import { defaultDesktopBridge } from './bridge';
import { ProgressBanner } from './components/ProgressBanner';
import { useDesktopStore } from './store/desktopStore';
import type { DesktopBridge, MemoryProfile, VMState } from './types';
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
  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <path
      d="M12 3L21 19H3L12 3Z"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinejoin="round"
    />
    <circle cx="12" cy="14" r="2" fill="currentColor" />
  </svg>
);

export interface ProfileToggleProps {
  readonly onSelect: (profile: MemoryProfile) => void;
  readonly onRender?: (() => void) | undefined;
}

export function ProfileToggle({ onSelect, onRender }: ProfileToggleProps) {
  onRender?.();
  const profile = useDesktopStore((s) => s.profile);
  const busyAction = useDesktopStore((s) => s.busyAction);

  return (
    <section className="card" aria-label="Memory profile">
      <h2 className="section-title">Memory Profile</h2>
      <div className="profile-grid">
        <button
          type="button"
          className="btn profile-btn"
          aria-pressed={profile === 'standard'}
          disabled={busyAction !== null}
          onClick={() => onSelect('standard')}
        >
          <span>Standard</span>
          <span className="profile-sub tabular-nums">4 CPUs · 10 GiB</span>
        </button>
        <button
          type="button"
          className="btn profile-btn"
          aria-pressed={profile === 'low_memory'}
          disabled={busyAction !== null}
          onClick={() => onSelect('low_memory')}
        >
          <span>Low-Memory</span>
          <span className="profile-sub tabular-nums">2 CPUs · 8 GiB</span>
        </button>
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
  const busyAction = useDesktopStore((s) => s.busyAction);
  const errorMessage = useDesktopStore((s) => s.errorMessage);
  const logsOpen = useDesktopStore((s) => s.logsOpen);

  const [confirmReset, setConfirmReset] = useState(false);

  useEffect(() => {
    let active = true;
    const store = useDesktopStore.getState();

    void bridge
      .getStatus()
      .then((st) => {
        if (active) {
          store.setStatus(st);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          store.setErrorMessage(err instanceof Error ? err.message : 'Failed to load VM status');
        }
      });

    const unsubscribe = bridge.subscribe({
      onStatus: (st) => {
        const s = useDesktopStore.getState();
        s.setStatus(st);
        if (st.state !== 'starting') {
          s.setProgress(null);
        }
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

  async function runAction(name: string, fn: () => Promise<unknown>) {
    const store = useDesktopStore.getState();
    store.setBusyAction(name);
    store.setErrorMessage(null);
    try {
      await fn();
      const nextStatus = await bridge.getStatus();
      store.setStatus(nextStatus);
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : `${name} failed`);
    } finally {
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

  async function handleSelectProfile(profile: MemoryProfile) {
    const store = useDesktopStore.getState();
    store.setErrorMessage(null);
    try {
      await bridge.setMemoryProfile(profile);
      store.setProfile(profile);
    } catch (err: unknown) {
      store.setErrorMessage(err instanceof Error ? err.message : 'Failed to update profile');
    }
  }

  const isRunning = status.state === 'running';
  const isBusy = busyAction !== null;

  return (
    <main className="popover-shell">
      <header className="header-row">
        <div className="brand-group">
          {LOGO_ICON}
          <h1 className="app-title">Aerial</h1>
        </div>
        <span className="status-badge" data-state={status.state} role="status">
          <span className="status-dot" aria-hidden="true" />
          <span>{STATE_LABELS[status.state]}</span>
        </span>
      </header>

      {errorMessage ? (
        <div className="error-banner" role="alert">
          {errorMessage}
        </div>
      ) : null}

      <ProgressBanner />

      <section className="card" aria-label="Quick links">
        <h2 className="section-title">Workspace</h2>
        <div className="primary-actions">
          <button
            type="button"
            className="btn btn-primary"
            disabled={!isRunning || isBusy}
            onClick={() => void runAction('open-wizard', () => bridge.openSetupWizard())}
          >
            Open Setup Wizard
          </button>
          <button
            type="button"
            className="btn"
            disabled={!isRunning || isBusy}
            onClick={() => void runAction('open-console', () => bridge.openConsole())}
          >
            Open Console
          </button>
        </div>
      </section>

      <section className="card" aria-label="Cluster lifecycle">
        <h2 className="section-title">Cluster Controls</h2>
        <div className="lifecycle-toolbar" role="toolbar" aria-label="VM controls">
          <button
            type="button"
            className="btn"
            disabled={isRunning || isBusy}
            onClick={() => void runAction('start', () => bridge.start())}
          >
            {busyAction === 'start' ? 'Starting...' : 'Start'}
          </button>
          <button
            type="button"
            className="btn"
            disabled={!isRunning || isBusy}
            onClick={() => void runAction('stop', () => bridge.stop())}
          >
            {busyAction === 'stop' ? 'Stopping...' : 'Stop'}
          </button>
          <button
            type="button"
            className="btn"
            disabled={!isRunning || isBusy}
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

      <ProfileToggle onSelect={(p) => void handleSelectProfile(p)} onRender={onProfileRender} />

      <button type="button" className="btn btn-ghost" onClick={handleToggleLogs}>
        {logsOpen ? 'Hide Logs' : 'Show Logs'}
      </button>

      {logsOpen ? (
        <Suspense fallback={<p className="muted-text">Loading log viewer...</p>}>
          <LogDrawer
            onRefresh={() => void refreshLogs()}
            onClose={() => useDesktopStore.getState().setLogsOpen(false)}
          />
        </Suspense>
      ) : null}
    </main>
  );
}

export default App;
