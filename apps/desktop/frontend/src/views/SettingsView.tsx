import { Suspense, lazy, useState } from 'react';
import { ProgressBanner } from '../components/ProgressBanner';
import { ResourceSettingsSection } from '../components/ResourceSettingsSection';
import { useDesktopStore } from '../store/desktopStore';
import type {
  AllUpdatesStatus,
  BuildConcurrencySettings,
  DesktopPrefs,
} from '../types';

const LogDrawer = lazy(() => import('../components/LogDrawer'));

const SETTINGS_ICONS = {
  performance: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M12 14L16 10M4.93 19.07A10 10 0 1 1 19.07 19.07"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  launch: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M15 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H15M10 17L15 12L10 7M15 12H3"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  autostart: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M13 2L4 14H12L11 22L20 10H12L13 2Z"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  keepAwake: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M18 8H19A3 3 0 0 1 19 14H18M2 8H18V15A4 4 0 0 1 14 19H6A4 4 0 0 1 2 15V8ZM6 2V5M10 2V5M14 2V5"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  version: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle
        cx="12"
        cy="12"
        r="9"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M12 16V12M12 8H12.01"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  refresh: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M21 12A9 9 0 0 0 6 5.3L3 8M3 3V8H8M3 12A9 9 0 0 0 18 18.7L21 16M21 21V16H16"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  logs: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M4 17L10 11L4 5M12 19H20"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  reset: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M3 12A9 9 0 1 0 6 5.3L3 8M3 3V8H8"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
  repo: (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M6 3V15M18 9A3 3 0 1 0 18 3A3 3 0 0 0 18 9ZM6 21A3 3 0 1 0 6 15A3 3 0 0 0 6 21ZM18 9A9 9 0 0 1 9 18"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  ),
} as const;

function formatRepoLabel(rawURL: string): string {
  try {
    const parsed = new URL(rawURL);
    const path = parsed.pathname.replace(/^\/+|\/+$/g, '');
    if (path.length === 0) {
      return rawURL;
    }
    return parsed.hostname.toLowerCase() === 'github.com' ? path : `${parsed.hostname}/${path}`;
  } catch {
    return rawURL;
  }
}

export interface SettingsViewProps {
  readonly allUpdates: AllUpdatesStatus | null;
  readonly checkingUpdates: boolean;
  readonly cancelling: boolean;
  readonly selfUpdateError?: string | null | undefined;
  readonly onSetVMResources: (cpus: number, memoryGib: number) => void;
  readonly onGetBuildConcurrency: () => Promise<BuildConcurrencySettings>;
  readonly onSetBuildConcurrency: (maxActiveChunks: number) => Promise<BuildConcurrencySettings>;
  readonly onUpdatePrefs: (prefs: DesktopPrefs) => void;
  readonly onCheckUpdates: () => void;
  readonly onApplyClusterUpdates: () => void;
  readonly onUpdateDesktopApp: () => void;
  readonly onDismissSelfUpdateError?: (() => void) | undefined;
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
  allUpdates,
  checkingUpdates,
  cancelling,
  selfUpdateError,
  onSetVMResources,
  onGetBuildConcurrency,
  onSetBuildConcurrency,
  onUpdatePrefs,
  onCheckUpdates,
  onApplyClusterUpdates,
  onUpdateDesktopApp,
  onDismissSelfUpdateError,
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
  const prefs = useDesktopStore((s) => s.prefs);
  const supportsKeepAwake = useDesktopStore((s) => s.supportsKeepAwake);
  const supportsSelfUpdate = useDesktopStore((s) => s.supportsSelfUpdate);
  const lastSelfUpdateError = useDesktopStore((s) => s.lastSelfUpdateError);
  const configRepoURL = useDesktopStore((s) => s.configRepoURL);
  const versionInfo = useDesktopStore((s) => s.versionInfo);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const progress = useDesktopStore((s) => s.progress);
  const logsOpen = useDesktopStore((s) => s.logsOpen);
  const errorMessage = useDesktopStore((s) => s.errorMessage);

  const [confirmReset, setConfirmReset] = useState(false);

  const activeSelfUpdateError = selfUpdateError ?? lastSelfUpdateError;
  const desktopReleaseURL = allUpdates?.desktop.release_url;

  const isBusy = busyAction !== null;
  const isCancellable =
    (busyAction === 'install' || busyAction === 'start' || busyAction === 'repull') &&
    progress?.non_cancellable !== true &&
    progress?.stage !== 'refreshing';

  const shortCoreCommit =
    allUpdates?.core.pinned && allUpdates.core.current_commit
      ? allUpdates.core.current_commit.slice(0, 7)
      : null;
  const versionSummary = versionInfo
    ? [
        `App ${versionInfo.desktop_version}`,
        `Runtime ${versionInfo.vm_version}`,
        shortCoreCommit ? `Core ${shortCoreCommit}` : null,
      ]
        .filter((part): part is string => part !== null)
        .join(' · ')
    : 'Checking version...';

  const availableUpdates: string[] = [];
  if (allUpdates?.desktop.update_available) {
    availableUpdates.push(
      allUpdates.desktop.latest_version
        ? `Desktop App ${allUpdates.desktop.latest_version}`
        : 'Desktop App',
    );
  }
  if (allUpdates?.runtime.update_available) {
    availableUpdates.push(
      allUpdates.runtime.latest_version
        ? `VM Runtime ${allUpdates.runtime.latest_version}`
        : 'VM Runtime',
    );
  }
  const pendingCheckpoints = allUpdates?.core.pending_checkpoints ?? 0;
  const hasCoreCheckpoint = Boolean(allUpdates?.core.update_available && pendingCheckpoints > 0);
  if (allUpdates?.core.update_available) {
    if (pendingCheckpoints > 0) {
      const totalSteps = pendingCheckpoints + 1;
      const nextShort = allUpdates.core.next_commit?.trim().slice(0, 7) ?? '';
      availableUpdates.push(
        nextShort
          ? `Aerial Core · Step 1 of ${totalSteps} (migration checkpoint ${nextShort})`
          : `Aerial Core · Step 1 of ${totalSteps} (migration checkpoint)`,
      );
    } else {
      const svcCount = allUpdates.core.changed_services?.length ?? 0;
      const latestShort = allUpdates.core.latest_commit
        ? ` · ${allUpdates.core.latest_commit.slice(0, 7)}`
        : '';
      availableUpdates.push(
        svcCount > 0
          ? `Aerial Core (${svcCount} ${svcCount === 1 ? 'service' : 'services'} + skills${latestShort})`
          : `Aerial Core (services + skills${latestShort})`,
      );
    }
  }

  return (
    <main className="settings-shell">
      <header className="settings-header">
        <h1 className="settings-title">Aerial Settings</h1>
      </header>

      {activeSelfUpdateError ? (
        <div className="error-banner error-banner--actionable" role="alert">
          <div className="error-banner-top">
            <span className="error-banner-text">{activeSelfUpdateError}</span>
            <button
              type="button"
              className="error-dismiss-btn"
              aria-label="Dismiss update error"
              onClick={() => {
                if (onDismissSelfUpdateError) {
                  onDismissSelfUpdateError();
                } else {
                  useDesktopStore.getState().setLastSelfUpdateError(null);
                }
              }}
            >
              ×
            </button>
          </div>
          <div className="error-banner-actions">
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={isBusy}
              onClick={onUpdateDesktopApp}
            >
              {busyAction === 'self_update' ? 'Updating...' : 'Retry Update'}
            </button>
            {desktopReleaseURL ? (
              <button
                type="button"
                className="btn-link-subtle"
                onClick={() => onOpenURL(desktopReleaseURL)}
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
        onCancel={isCancellable ? onCancelOperation : undefined}
        cancelling={cancelling}
      />

      <ResourceSettingsSection
        onSetVMResources={onSetVMResources}
        onGetBuildConcurrency={onGetBuildConcurrency}
        onSetBuildConcurrency={onSetBuildConcurrency}
      />

      <section className="settings-section" aria-label="Preferences">
        <h2 className="settings-section-label">General</h2>
        <div className="settings-group">
          <div className="settings-row">
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--accent" aria-hidden="true">
                {SETTINGS_ICONS.launch}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title" id="pref-launch-label">
                  Launch at Login
                </span>
                <span className="settings-row-subtitle">
                  Open Aerial in the menu bar when you sign in.
                </span>
              </div>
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
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--ok" aria-hidden="true">
                {SETTINGS_ICONS.autostart}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title" id="pref-autostart-label">
                  Start automatically
                </span>
                <span className="settings-row-subtitle">
                  Start Aerial services automatically when the app opens.
                </span>
              </div>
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
          {supportsKeepAwake ? (
            <div className="settings-row">
              <div className="settings-row-lead">
                <span className="settings-icon-badge settings-icon-badge--warn" aria-hidden="true">
                  {SETTINGS_ICONS.keepAwake}
                </span>
                <div className="settings-row-info">
                  <span className="settings-row-title" id="pref-keep-awake-label">
                    Keep Aerial awake on power
                  </span>
                  <span className="settings-row-subtitle">
                    Prevents your Mac from sleeping on AC power while Aerial is running. Your display still sleeps normally.
                  </span>
                </div>
              </div>
              <button
                type="button"
                role="switch"
                className="switch-btn"
                aria-labelledby="pref-keep-awake-label"
                aria-checked={prefs.keep_awake_on_power}
                disabled={isBusy}
                onClick={() =>
                  onUpdatePrefs({
                    ...prefs,
                    keep_awake_on_power: !prefs.keep_awake_on_power,
                  })
                }
              >
                <span className="switch-thumb" aria-hidden="true" />
              </button>
            </div>
          ) : null}
          {configRepoURL ? (
            <div className="settings-row">
              <div className="settings-row-lead">
                <span className="settings-icon-badge settings-icon-badge--info" aria-hidden="true">
                  {SETTINGS_ICONS.repo}
                </span>
                <div className="settings-row-info">
                  <span className="settings-row-title">Configuration Repository</span>
                  <span className="settings-row-subtitle">{formatRepoLabel(configRepoURL)}</span>
                </div>
              </div>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => onOpenURL(configRepoURL)}
              >
                Open
              </button>
            </div>
          ) : null}
        </div>
      </section>

      <section className="settings-section" aria-label="Updates and maintenance">
        <h2 className="settings-section-label">Updates &amp; Maintenance</h2>
        <div className="settings-group">
          <div className="settings-row settings-row--updates">
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--info" aria-hidden="true">
                {SETTINGS_ICONS.version}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title">Updates</span>
                <span className="settings-row-subtitle tabular-nums">{versionSummary}</span>
                {allUpdates?.any_update ? (
                  <>
                    <ul className="update-checklist" aria-label="Available updates">
                      {availableUpdates.map((item) => (
                        <li key={item}>{item}</li>
                      ))}
                    </ul>
                    {hasCoreCheckpoint ? (
                      <span className="settings-status-note">
                        Run Update again once this rollout finishes to continue to the next step.
                      </span>
                    ) : null}
                  </>
                ) : (
                  <span className="settings-status-note">
                    {checkingUpdates ? 'Checking for updates...' : 'Up to date'}
                  </span>
                )}
              </div>
            </div>
            <div className="settings-update-actions">
              <button
                type="button"
                className="btn btn-sm"
                disabled={isBusy || checkingUpdates}
                onClick={onCheckUpdates}
              >
                {checkingUpdates ? 'Checking...' : 'Check'}
              </button>
              {allUpdates?.any_cluster ? (
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  disabled={isBusy}
                  onClick={onApplyClusterUpdates}
                >
                  {busyAction === 'update' ? 'Updating...' : 'Update'}
                </button>
              ) : null}
              {allUpdates?.desktop.update_available ? (
                supportsSelfUpdate ? (
                  <button
                    type="button"
                    className={allUpdates.any_cluster ? 'btn btn-sm' : 'btn btn-primary btn-sm'}
                    disabled={isBusy}
                    onClick={onUpdateDesktopApp}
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
                    onClick={() => onOpenURL(desktopReleaseURL)}
                  >
                    Download App
                  </button>
                ) : null
              ) : null}
            </div>
          </div>

          <div className="settings-row">
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--neutral" aria-hidden="true">
                {SETTINGS_ICONS.refresh}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title">Re-download VM Runtime</span>
                <span className="settings-row-subtitle">
                  Troubleshooting: re-download the local runtime image without erasing your data.
                </span>
              </div>
            </div>
            <button
              type="button"
              className="btn btn-sm"
              disabled={isBusy}
              onClick={onRefreshRuntime}
            >
              {busyAction === 'repull' ? 'Re-downloading...' : 'Re-download'}
            </button>
          </div>

          <div className="settings-row">
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--neutral" aria-hidden="true">
                {SETTINGS_ICONS.logs}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title">Activity Logs</span>
                <span className="settings-row-subtitle">
                  Inspect recent logs or copy diagnostics for troubleshooting.
                </span>
              </div>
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
            <div className="settings-row-lead">
              <span className="settings-icon-badge settings-icon-badge--danger" aria-hidden="true">
                {SETTINGS_ICONS.reset}
              </span>
              <div className="settings-row-info">
                <span className="settings-row-title">Reset Aerial</span>
                <span className="settings-row-subtitle">
                  Erase local runtime state and start fresh from onboarding.
                </span>
              </div>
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
