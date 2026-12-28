import { Suspense, lazy, useState } from 'react';
import { AlertDialog, Banner, Button, Card, Spinner, Switch } from '@aerial/ui';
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

const ROW_CLASSES = 'flex min-w-0 items-center justify-between gap-3 px-3.5 py-2.5';
const DIVIDED_ROW_CLASSES = `${ROW_CLASSES} border-t-[0.5px] border-[var(--ae-glass-hairline)]`;
const COMPACT_BTN_CLASSES = 'h-7 px-2.5';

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

  const [resetDialogOpen, setResetDialogOpen] = useState(false);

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
    <main className="mx-auto flex max-w-[560px] flex-col gap-4 overscroll-contain px-5 pb-6">
      <header className="sticky top-0 z-10 -mx-5 flex min-h-[52px] select-none items-center justify-center border-b-[0.5px] border-[var(--ae-glass-hairline)] bg-[rgb(var(--ae-canvas-rgb)/0.84)] px-[88px] [-webkit-app-region:drag] [--wails-draggable:drag]">
        <h1 className="m-0 truncate text-sm font-semibold leading-[1.2] tracking-[-0.015em]">
          Aerial Settings
        </h1>
      </header>

      {activeSelfUpdateError ? (
        <Banner
          tone="danger"
          size="sm"
          dismissLabel="Dismiss update error"
          onDismiss={() => {
            if (onDismissSelfUpdateError) {
              onDismissSelfUpdateError();
            } else {
              useDesktopStore.getState().setLastSelfUpdateError(null);
            }
          }}
        >
          <div className="flex flex-col gap-2">
            <span className="break-words">{activeSelfUpdateError}</span>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                size="sm"
                className={COMPACT_BTN_CLASSES}
                disabled={isBusy}
                onClick={onUpdateDesktopApp}
              >
                {busyAction === 'self_update' ? 'Updating...' : 'Retry Update'}
              </Button>
              {desktopReleaseURL ? (
                <button
                  type="button"
                  className="cursor-pointer border-0 bg-transparent p-0 text-[11px] font-medium text-ink-muted underline underline-offset-2 transition-[color,opacity] duration-120 ease-out hover:not-disabled:text-ink focus-visible:rounded-[3px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:cursor-not-allowed disabled:opacity-55 motion-reduce:transition-none"
                  onClick={() => onOpenURL(desktopReleaseURL)}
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
        >
          <span className="break-words">{errorMessage}</span>
        </Banner>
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

      <section className="flex flex-col gap-1.5" aria-label="Preferences">
        <h2 className="m-0 px-1 text-xs font-semibold text-ink-muted">General</h2>
        <Card
          variant="glass"
          size="sm"
          className="gap-0 overflow-hidden rounded-[10px] border-[0.5px] p-0"
        >
          <div className={ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-accent-rgb)/0.18)] text-accent"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.launch}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink" id="pref-launch-label">
                  Launch at Login
                </span>
                <span className="text-[11px] leading-[1.4] text-ink-muted">
                  Open Aerial in the menu bar when you sign in.
                </span>
              </div>
            </div>
            <Switch
              size="sm"
              aria-labelledby="pref-launch-label"
              checked={prefs.launch_at_login}
              disabled={isBusy}
              onCheckedChange={(checked) =>
                onUpdatePrefs({
                  ...prefs,
                  launch_at_login: checked,
                })
              }
            />
          </div>

          <div className={DIVIDED_ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-ok-rgb)/0.18)] text-ok"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.autostart}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink" id="pref-autostart-label">
                  Start automatically
                </span>
                <span className="text-[11px] leading-[1.4] text-ink-muted">
                  Start Aerial services automatically when the app opens.
                </span>
              </div>
            </div>
            <Switch
              size="sm"
              aria-labelledby="pref-autostart-label"
              checked={prefs.auto_start_vm}
              disabled={isBusy}
              onCheckedChange={(checked) =>
                onUpdatePrefs({
                  ...prefs,
                  auto_start_vm: checked,
                })
              }
            />
          </div>

          {supportsKeepAwake ? (
            <div className={DIVIDED_ROW_CLASSES}>
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span
                  className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-warn-rgb)/0.18)] text-warn"
                  aria-hidden="true"
                >
                  {SETTINGS_ICONS.keepAwake}
                </span>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="text-[13px] font-medium text-ink" id="pref-keep-awake-label">
                    Keep Aerial awake on power
                  </span>
                  <span className="text-[11px] leading-[1.4] text-ink-muted">
                    Prevents your Mac from sleeping on AC power while Aerial is running. Your display still sleeps normally.
                  </span>
                </div>
              </div>
              <Switch
                size="sm"
                aria-labelledby="pref-keep-awake-label"
                checked={prefs.keep_awake_on_power}
                disabled={isBusy}
                onCheckedChange={(checked) =>
                  onUpdatePrefs({
                    ...prefs,
                    keep_awake_on_power: checked,
                  })
                }
              />
            </div>
          ) : null}

          {configRepoURL ? (
            <div className={DIVIDED_ROW_CLASSES}>
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span
                  className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-info-rgb)/0.18)] text-info"
                  aria-hidden="true"
                >
                  {SETTINGS_ICONS.repo}
                </span>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="text-[13px] font-medium text-ink">Configuration Repository</span>
                  <span className="text-[11px] leading-[1.4] text-ink-muted">
                    {formatRepoLabel(configRepoURL)}
                  </span>
                </div>
              </div>
              <Button
                variant="secondary"
                size="sm"
                className={COMPACT_BTN_CLASSES}
                onClick={() => onOpenURL(configRepoURL)}
              >
                Open
              </Button>
            </div>
          ) : null}
        </Card>
      </section>

      <section className="flex flex-col gap-1.5" aria-label="Updates and maintenance">
        <h2 className="m-0 px-1 text-xs font-semibold text-ink-muted">Updates &amp; Maintenance</h2>
        <Card
          variant="glass"
          size="sm"
          className="gap-0 overflow-hidden rounded-[10px] border-[0.5px] p-0"
        >
          <div className="flex min-w-0 items-start justify-between gap-3 px-3.5 py-2.5">
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-info-rgb)/0.18)] text-info"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.version}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink">Updates</span>
                <span className="text-[11px] leading-[1.4] text-ink-muted tabular-nums">
                  {versionSummary}
                </span>
                {allUpdates?.any_update ? (
                  <>
                    <ul
                      className="mt-1 mb-0 list-disc pl-4 text-[11px] leading-[1.45] text-ink"
                      aria-label="Available updates"
                    >
                      {availableUpdates.map((item) => (
                        <li key={item}>{item}</li>
                      ))}
                    </ul>
                    {hasCoreCheckpoint ? (
                      <span className="shrink-0 text-[11px] font-medium text-ink-muted">
                        Run Update again once this rollout finishes to continue to the next step.
                      </span>
                    ) : null}
                  </>
                ) : (
                  <span className="shrink-0 text-[11px] font-medium text-ink-muted">
                    {checkingUpdates ? 'Checking for updates...' : 'Up to date'}
                  </span>
                )}
              </div>
            </div>
            <div className="inline-flex shrink-0 flex-wrap items-center justify-end gap-1.5">
              <Button
                variant="secondary"
                size="sm"
                className={COMPACT_BTN_CLASSES}
                disabled={isBusy || checkingUpdates}
                onClick={onCheckUpdates}
              >
                {checkingUpdates ? 'Checking...' : 'Check'}
              </Button>
              {allUpdates?.any_cluster ? (
                <Button
                  variant="primary"
                  size="sm"
                  className={COMPACT_BTN_CLASSES}
                  disabled={isBusy}
                  onClick={onApplyClusterUpdates}
                >
                  {busyAction === 'update' ? 'Updating...' : 'Update'}
                </Button>
              ) : null}
              {allUpdates?.desktop.update_available ? (
                supportsSelfUpdate ? (
                  <Button
                    variant={allUpdates.any_cluster ? 'secondary' : 'primary'}
                    size="sm"
                    className={COMPACT_BTN_CLASSES}
                    disabled={isBusy}
                    onClick={onUpdateDesktopApp}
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
                    className={COMPACT_BTN_CLASSES}
                    onClick={() => onOpenURL(desktopReleaseURL)}
                  >
                    Download App
                  </Button>
                ) : null
              ) : null}
            </div>
          </div>

          <div className={DIVIDED_ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-ink-muted-rgb)/0.16)] text-ink-muted"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.refresh}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink">Re-download VM Runtime</span>
                <span className="text-[11px] leading-[1.4] text-ink-muted">
                  Troubleshooting: re-download the local runtime image without erasing your data.
                </span>
              </div>
            </div>
            <Button
              variant="secondary"
              size="sm"
              className={COMPACT_BTN_CLASSES}
              disabled={isBusy}
              onClick={onRefreshRuntime}
            >
              {busyAction === 'repull' ? 'Re-downloading...' : 'Re-download'}
            </Button>
          </div>

          <div className={DIVIDED_ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-ink-muted-rgb)/0.16)] text-ink-muted"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.logs}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink">Activity Logs</span>
                <span className="text-[11px] leading-[1.4] text-ink-muted">
                  Inspect recent logs or copy diagnostics for troubleshooting.
                </span>
              </div>
            </div>
            <Button
              variant="secondary"
              size="sm"
              className={COMPACT_BTN_CLASSES}
              onClick={onToggleLogs}
            >
              {logsOpen ? 'Hide Logs' : 'View Logs'}
            </Button>
          </div>
        </Card>
      </section>

      {logsOpen ? (
        <Suspense fallback={<Spinner size="sm" label="Loading log viewer..." srOnly={false} />}>
          <LogDrawer
            onRefresh={onRefreshLogs}
            onClose={() => useDesktopStore.getState().setLogsOpen(false)}
            onCopyDiagnostics={onCopyDiagnostics}
            onOpenLogFolder={onOpenLogFolder}
          />
        </Suspense>
      ) : null}

      <section className="flex flex-col gap-1.5" aria-label="Reset">
        <h2 className="m-0 px-1 text-xs font-semibold text-ink-muted">Reset</h2>
        <Card
          variant="glass"
          size="sm"
          className="gap-0 overflow-hidden rounded-[10px] border-[0.5px] p-0"
        >
          <div className={ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-danger-rgb)/0.18)] text-danger"
                aria-hidden="true"
              >
                {SETTINGS_ICONS.reset}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[13px] font-medium text-ink">Reset Aerial</span>
                <span className="text-[11px] leading-[1.4] text-ink-muted">
                  Erase local runtime state and start fresh from onboarding.
                </span>
              </div>
            </div>
            <AlertDialog.Root open={resetDialogOpen} onOpenChange={setResetDialogOpen}>
              <AlertDialog.Trigger
                render={
                  <Button
                    variant="secondary"
                    size="sm"
                    className="h-7 border-danger bg-transparent px-2.5 text-danger hover:border-danger hover:bg-[rgb(var(--ae-danger-rgb)/0.14)]"
                    disabled={isBusy}
                  >
                    Reset…
                  </Button>
                }
              />
              <AlertDialog.Portal>
                <AlertDialog.Backdrop />
                <AlertDialog.Popup className="w-[min(380px,calc(100vw-2rem))]">
                  <AlertDialog.Header className="px-4 py-3">
                    <AlertDialog.Title className="text-sm leading-5">
                      Reset Aerial?
                    </AlertDialog.Title>
                    <AlertDialog.Close />
                  </AlertDialog.Header>
                  <AlertDialog.Body className="px-4 py-3 text-xs leading-5">
                    <AlertDialog.Description className="text-xs leading-5">
                      Erase local runtime state and start fresh from onboarding. This action cannot
                      be undone.
                    </AlertDialog.Description>
                  </AlertDialog.Body>
                  <AlertDialog.Footer className="px-4 py-3">
                    <AlertDialog.Close
                      render={
                        <Button variant="ghost" size="sm" className={COMPACT_BTN_CLASSES}>
                          Cancel
                        </Button>
                      }
                    />
                    <Button
                      variant="danger"
                      size="sm"
                      className={COMPACT_BTN_CLASSES}
                      disabled={isBusy}
                      onClick={() => {
                        setResetDialogOpen(false);
                        onReset();
                      }}
                    >
                      Confirm Reset
                    </Button>
                  </AlertDialog.Footer>
                </AlertDialog.Popup>
              </AlertDialog.Portal>
            </AlertDialog.Root>
          </div>
        </Card>
      </section>
    </main>
  );
}
