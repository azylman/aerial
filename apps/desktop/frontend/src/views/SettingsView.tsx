import { Suspense, lazy, useState } from 'react';
import { ProgressBanner } from '../components/ProgressBanner';
import { useDesktopStore } from '../store/desktopStore';
import type { DesktopPrefs, DesktopUpdateInfo, ResourceProfile } from '../types';

const LogDrawer = lazy(() => import('../components/LogDrawer'));

const PROFILE_SPECS: Readonly<
  Record<ResourceProfile, { readonly cpus: number; readonly memoryGib: number }>
> = {
  standard: { cpus: 4, memoryGib: 10 },
  compact: { cpus: 2, memoryGib: 8 },
};

export interface SettingsViewProps {
  readonly updateInfo: DesktopUpdateInfo | null;
  readonly cancelling: boolean;
  readonly onSelectProfile: (profile: ResourceProfile) => void;
  readonly onUpdatePrefs: (prefs: DesktopPrefs) => void;
  readonly onRefreshRuntime: () => void;
  readonly onReset: () => void;
  readonly onCancelOperation: () => void;
  readonly onToggleLogs: () => void;
  readonly onRefreshLogs: () => void;
  readonly onCopyDiagnostics: () => Promise<string>;
  readonly onOpenLogFolder: () => void;
  readonly onOpenURL: (url: string) => void;
  readonly onProfileRender?: (() => void) | undefined;
}

export default function SettingsView({
  updateInfo,
  cancelling,
  onSelectProfile,
  onUpdatePrefs,
  onRefreshRuntime,
  onReset,
  onCancelOperation,
  onToggleLogs,
  onRefreshLogs,
  onCopyDiagnostics,
  onOpenLogFolder,
  onOpenURL,
  onProfileRender,
}: SettingsViewProps) {
  onProfileRender?.();
  const profile = useDesktopStore((s) => s.profile);
  const supportsResourceProfile = useDesktopStore((s) => s.supportsResourceProfile);
  const prefs = useDesktopStore((s) => s.prefs);
  const versionInfo = useDesktopStore((s) => s.versionInfo);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const isRunning = useDesktopStore((s) => s.status.state === 'running');
  const runningCpus = useDesktopStore((s) => s.status.cpus);
  const runningMemoryGib = useDesktopStore((s) => s.status.memory_gib);
  const logsOpen = useDesktopStore((s) => s.logsOpen);
  const errorMessage = useDesktopStore((s) => s.errorMessage);

  const [changedWhileRunning, setChangedWhileRunning] = useState(false);
  const [confirmReset, setConfirmReset] = useState(false);

  const expected = PROFILE_SPECS[profile];
  const hasReportedSpecs = runningCpus !== undefined && runningMemoryGib !== undefined;
  const specMismatch =
    hasReportedSpecs && (runningCpus !== expected.cpus || runningMemoryGib !== expected.memoryGib);
  const showRestartHint = isRunning && (hasReportedSpecs ? specMismatch : changedWhileRunning);
  const isBusy = busyAction !== null;
  const isCancellable =
    busyAction === 'install' || busyAction === 'start' || busyAction === 'repull';

  function handleSelectProfile(next: ResourceProfile) {
    if (isRunning && next !== profile) {
      setChangedWhileRunning(true);
    }
    onSelectProfile(next);
  }

  return (
    <main className="settings-shell">
      <header className="settings-header">
        <h1 className="settings-title">Aerial Settings</h1>
      </header>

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
        onCancel={isCancellable ? onCancelOperation : undefined}
        cancelling={cancelling}
      />

      {supportsResourceProfile ? (
        <section className="settings-section" aria-label="Resource Profile">
          <h2 className="settings-section-label">Performance</h2>
          <div className="settings-group">
            <div className="settings-row settings-row-stack">
              <div className="settings-row-info">
                <span className="settings-row-title">Resource Profile</span>
                <span className="settings-row-subtitle">
                  Choose how much CPU and memory Aerial uses on this Mac.
                </span>
              </div>
              <div className="profile-grid">
                <button
                  type="button"
                  className="btn profile-btn"
                  aria-pressed={profile === 'standard'}
                  disabled={isBusy}
                  onClick={() => handleSelectProfile('standard')}
                >
                  <span>Standard</span>
                  <span className="profile-sub tabular-nums">4 cores · 10 GB memory</span>
                </button>
                <button
                  type="button"
                  className="btn profile-btn"
                  aria-pressed={profile === 'compact'}
                  disabled={isBusy}
                  onClick={() => handleSelectProfile('compact')}
                >
                  <span>Compact</span>
                  <span className="profile-sub tabular-nums">2 cores · 8 GB memory</span>
                </button>
              </div>
              {showRestartHint ? (
                <p className="profile-hint" role="note">
                  Restart Aerial to apply the new profile.
                </p>
              ) : null}
            </div>
          </div>
        </section>
      ) : null}

      <section className="settings-section" aria-label="Preferences">
        <h2 className="settings-section-label">General</h2>
        <div className="settings-group">
          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title" id="pref-launch-label">
                Launch at Login
              </span>
              <span className="settings-row-subtitle">
                Open Aerial in the menu bar when you sign in.
              </span>
            </div>
            <button
              type="button"
              role="switch"
              className="switch-btn"
              aria-labelledby="pref-launch-label"
              aria-checked={prefs.launch_at_login}
              disabled={isBusy}
              onClick={() =>
                onUpdatePrefs({
                  ...prefs,
                  launch_at_login: !prefs.launch_at_login,
                })
              }
            >
              <span className="switch-thumb" aria-hidden="true" />
            </button>
          </div>
          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title" id="pref-autostart-label">
                Start automatically
              </span>
              <span className="settings-row-subtitle">
                Start Aerial services automatically when the app opens.
              </span>
            </div>
            <button
              type="button"
              role="switch"
              className="switch-btn"
              aria-labelledby="pref-autostart-label"
              aria-checked={prefs.auto_start_vm}
              disabled={isBusy}
              onClick={() =>
                onUpdatePrefs({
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

      <section className="settings-section" aria-label="Updates and maintenance">
        <h2 className="settings-section-label">Updates &amp; Maintenance</h2>
        <div className="settings-group">
          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title">Software Version</span>
              <span className="settings-row-subtitle tabular-nums">
                {versionInfo
                  ? `App ${versionInfo.desktop_version} · Runtime ${versionInfo.vm_version}`
                  : 'Checking version...'}
              </span>
            </div>
            {updateInfo?.update_available && updateInfo.release_url ? (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() => onOpenURL(updateInfo.release_url ?? '')}
              >
                Update to {updateInfo.latest_version ?? 'Latest'}
              </button>
            ) : (
              <span className="settings-status-note">Up to date</span>
            )}
          </div>

          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title">Refresh Runtime</span>
              <span className="settings-row-subtitle">
                Download the latest local runtime image without erasing your data.
              </span>
            </div>
            <button
              type="button"
              className="btn btn-sm"
              disabled={isBusy}
              onClick={onRefreshRuntime}
            >
              {busyAction === 'repull' ? 'Refreshing...' : 'Refresh'}
            </button>
          </div>

          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title">Activity Logs</span>
              <span className="settings-row-subtitle">
                Inspect recent logs or copy diagnostics for troubleshooting.
              </span>
            </div>
            <button type="button" className="btn btn-sm" onClick={onToggleLogs}>
              {logsOpen ? 'Hide Logs' : 'View Logs'}
            </button>
          </div>
        </div>
      </section>

      {logsOpen ? (
        <Suspense fallback={<p className="muted-text">Loading log viewer...</p>}>
          <LogDrawer
            onRefresh={onRefreshLogs}
            onClose={() => useDesktopStore.getState().setLogsOpen(false)}
            onCopyDiagnostics={onCopyDiagnostics}
            onOpenLogFolder={onOpenLogFolder}
          />
        </Suspense>
      ) : null}

      <section className="settings-section" aria-label="Reset">
        <h2 className="settings-section-label">Reset</h2>
        <div className="settings-group">
          <div className="settings-row">
            <div className="settings-row-info">
              <span className="settings-row-title">Reset Aerial</span>
              <span className="settings-row-subtitle">
                Erase local runtime state and start fresh from onboarding.
              </span>
            </div>
            {confirmReset ? (
              <div className="inline-confirm-actions">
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
                  disabled={isBusy}
                  onClick={() => {
                    setConfirmReset(false);
                    onReset();
                  }}
                >
                  Confirm Reset
                </button>
              </div>
            ) : (
              <button
                type="button"
                className="btn btn-danger btn-sm"
                disabled={isBusy}
                onClick={() => setConfirmReset(true)}
              >
                Reset…
              </button>
            )}
          </div>
        </div>
      </section>
    </main>
  );
}
