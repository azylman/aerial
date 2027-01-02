import { Suspense, lazy, useState } from 'react';
import { AlertDialog, AppHeader, Banner, Button, Card, Heading, Icon, IconBadge, Spinner, Switch, Text } from '@aerial/ui';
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
  launch: <Icon name="log-in" size={13} />,
  autostart: <Icon name="bolt" size={13} />,
  keepAwake: <Icon name="coffee" size={13} />,
  version: <Icon name="info" size={13} />,
  refresh: <Icon name="sync" size={13} />,
  logs: <Icon name="terminal" size={13} />,
  reset: <Icon name="rotate-ccw" size={13} />,
  repo: <Icon name="git-branch" size={13} />,
} as const;

const ROW_CLASSES = 'flex min-w-0 items-center justify-between gap-3 px-3.5 py-2.5';
const DIVIDED_ROW_CLASSES = `${ROW_CLASSES} border-t border-border`;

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
        .join(', ')
    : 'Checking version…';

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
          ? `Aerial Core — Step 1 of ${totalSteps} (migration checkpoint ${nextShort})`
          : `Aerial Core — Step 1 of ${totalSteps} (migration checkpoint)`,
      );
    } else {
      const svcCount = allUpdates.core.changed_services?.length ?? 0;
      const latestShort = allUpdates.core.latest_commit
        ? ` — ${allUpdates.core.latest_commit.slice(0, 7)}`
        : '';
      availableUpdates.push(
        svcCount > 0
          ? `Aerial Core (${svcCount} ${svcCount === 1 ? 'service' : 'services'} + skills${latestShort})`
          : `Aerial Core (services + skills${latestShort})`,
      );
    }
  }

  return (
    <main className="mx-auto flex w-full min-w-0 max-w-[560px] flex-col overscroll-contain safe-pb">
      <div className="sticky top-0 z-[var(--ae-z-header)] safe-pt [-webkit-app-region:drag] [--wails-draggable:drag]">
        <AppHeader sticky={false} maxWidth="full">
          <div className="flex w-full min-w-0 select-none items-center justify-center px-16">
            <Heading level={1} size="sm" truncate>
              Aerial Settings
            </Heading>
          </div>
        </AppHeader>
      </div>
      <div className="flex min-w-0 flex-col gap-4 px-5 pt-4 pb-6">

      {activeSelfUpdateError ? (
        <Banner
          tone="danger"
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
            <Text as="span" size="sm" className="break-words">
              {activeSelfUpdateError}
            </Text>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                size="sm"
                disabled={isBusy}
                onClick={onUpdateDesktopApp}
              >
                {busyAction === 'self_update' ? 'Updating…' : 'Retry Update'}
              </Button>
              {desktopReleaseURL ? (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => onOpenURL(desktopReleaseURL)}
                >
                  Download manually
                </Button>
              ) : null}
            </div>
          </div>
        </Banner>
      ) : null}

      {errorMessage ? (
        <Banner
          tone="danger"
          dismissLabel="Dismiss error"
          onDismiss={() => useDesktopStore.getState().setErrorMessage(null)}
        >
          <Text as="span" size="sm" className="break-words">
            {errorMessage}
          </Text>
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

      <section className="flex min-w-0 flex-col gap-1.5" aria-labelledby="settings-general-heading">
        <div className="px-1">
          <Heading id="settings-general-heading" level={2} size="xs" tone="muted">
            General
          </Heading>
        </div>
        <Card padding="none">
          <div className={ROW_CLASSES}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <IconBadge tone="accent" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.launch}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium" id="pref-launch-label" className="break-words">
                  Launch at Login
                </Text>
                <Text as="span" size="xs" tone="muted" id="pref-launch-desc" className="break-words">
                  Open Aerial in the menu bar when you sign in.
                </Text>
              </div>
            </div>
            <Switch
              size="sm"
              touchTarget
              aria-labelledby="pref-launch-label"
              aria-describedby="pref-launch-desc"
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
              <IconBadge tone="ok" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.autostart}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium" id="pref-autostart-label" className="break-words">
                  Start automatically
                </Text>
                <Text as="span" size="xs" tone="muted" id="pref-autostart-desc" className="break-words">
                  Start Aerial services automatically when the app opens.
                </Text>
              </div>
            </div>
            <Switch
              size="sm"
              touchTarget
              aria-labelledby="pref-autostart-label"
              aria-describedby="pref-autostart-desc"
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
                <IconBadge tone="warn" size="sm" aria-hidden="true">
                  {SETTINGS_ICONS.keepAwake}
                </IconBadge>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <Text as="span" size="sm" weight="medium" id="pref-keep-awake-label" className="break-words">
                    Keep Aerial awake on power
                  </Text>
                  <Text as="span" size="xs" tone="muted" id="pref-keep-awake-desc" className="break-words">
                    Prevents your Mac from sleeping on AC power while Aerial is running. Your display still sleeps normally.
                  </Text>
                </div>
              </div>
              <Switch
                size="sm"
                touchTarget
                aria-labelledby="pref-keep-awake-label"
                aria-describedby="pref-keep-awake-desc"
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
            <div className={`${DIVIDED_ROW_CLASSES} flex-wrap`}>
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <IconBadge tone="info" size="sm" aria-hidden="true">
                  {SETTINGS_ICONS.repo}
                </IconBadge>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <Text as="span" size="sm" weight="medium" className="break-words">
                    Configuration Repository
                  </Text>
                  <Text as="span" size="xs" tone="muted" className="break-words">
                    {formatRepoLabel(configRepoURL)}
                  </Text>
                </div>
              </div>
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                onClick={() => onOpenURL(configRepoURL)}
              >
                Open
              </Button>
            </div>
          ) : null}
        </Card>
      </section>

      <section className="flex min-w-0 flex-col gap-1.5" aria-labelledby="settings-updates-heading">
        <div className="px-1">
          <Heading id="settings-updates-heading" level={2} size="xs" tone="muted">
            Updates &amp; Maintenance
          </Heading>
        </div>
        <Card padding="none">
          <div className="flex min-w-0 flex-wrap items-start justify-between gap-3 px-3.5 py-2.5">
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <IconBadge tone="info" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.version}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium">
                  Updates
                </Text>
                <Text as="span" size="xs" tone="muted" tabular className="break-words">
                  {versionSummary}
                </Text>
                {allUpdates?.any_update ? (
                  <>
                    <ul
                      className="mt-1 mb-0 list-disc pl-4"
                      aria-label="Available updates"
                    >
                      {availableUpdates.map((item) => (
                        <li key={item} className="break-words">
                          <Text as="span" size="xs">
                            {item}
                          </Text>
                        </li>
                      ))}
                    </ul>
                    {hasCoreCheckpoint ? (
                      <Text as="span" size="xs" weight="medium" tone="muted" className="shrink-0 break-words">
                        Run Update again once this rollout finishes to continue to the next step.
                      </Text>
                    ) : null}
                  </>
                ) : (
                  <Text as="span" size="xs" weight="medium" tone="muted" className="shrink-0">
                    {checkingUpdates ? 'Checking for updates…' : 'Up to date'}
                  </Text>
                )}
              </div>
            </div>
            <div className="inline-flex shrink-0 flex-wrap items-center justify-end gap-1.5">
              <Button
                variant="secondary"
                size="sm"
                disabled={isBusy || checkingUpdates}
                onClick={onCheckUpdates}
              >
                {checkingUpdates ? 'Checking…' : 'Check'}
              </Button>
              {allUpdates?.any_cluster ? (
                <Button
                  variant="primary"
                  size="sm"
                  disabled={isBusy}
                  onClick={onApplyClusterUpdates}
                >
                  {busyAction === 'update' ? 'Updating…' : 'Update'}
                </Button>
              ) : null}
              {allUpdates?.desktop.update_available ? (
                supportsSelfUpdate ? (
                  <Button
                    variant={allUpdates.any_cluster ? 'secondary' : 'primary'}
                    size="sm"
                    disabled={isBusy}
                    onClick={onUpdateDesktopApp}
                  >
                    {busyAction === 'self_update'
                      ? 'Updating…'
                      : activeSelfUpdateError
                        ? 'Retry Update'
                        : 'Update & Relaunch'}
                  </Button>
                ) : desktopReleaseURL ? (
                  <Button
                    variant={allUpdates.any_cluster ? 'secondary' : 'primary'}
                    size="sm"
                    onClick={() => onOpenURL(desktopReleaseURL)}
                  >
                    Download App
                  </Button>
                ) : null
              ) : null}
            </div>
          </div>

          <div className={`${DIVIDED_ROW_CLASSES} flex-wrap`}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <IconBadge tone="neutral" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.refresh}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium">
                  Re-download VM Runtime
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  Troubleshooting: re-download the local runtime image without erasing your data.
                </Text>
              </div>
            </div>
            <Button
              variant="secondary"
              size="sm"
              touchTarget
              disabled={isBusy}
              onClick={onRefreshRuntime}
            >
              {busyAction === 'repull' ? 'Re-downloading…' : 'Re-download'}
            </Button>
          </div>

          <div className={`${DIVIDED_ROW_CLASSES} flex-wrap`}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <IconBadge tone="neutral" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.logs}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium">
                  Activity Logs
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  Inspect recent logs or copy diagnostics for troubleshooting.
                </Text>
              </div>
            </div>
            <Button
              variant="secondary"
              size="sm"
              touchTarget
              aria-expanded={logsOpen}
              aria-haspopup="dialog"
              onClick={onToggleLogs}
            >
              {logsOpen ? 'Hide Logs' : 'View Logs'}
            </Button>
          </div>
        </Card>
      </section>

      {logsOpen ? (
        <Suspense fallback={<Spinner size="sm" label="Loading log viewer…" srOnly={false} />}>
          <LogDrawer
            onRefresh={onRefreshLogs}
            onClose={() => useDesktopStore.getState().setLogsOpen(false)}
            onCopyDiagnostics={onCopyDiagnostics}
            onOpenLogFolder={onOpenLogFolder}
          />
        </Suspense>
      ) : null}

      <section className="flex min-w-0 flex-col gap-1.5" aria-labelledby="settings-reset-heading">
        <div className="px-1">
          <Heading id="settings-reset-heading" level={2} size="xs" tone="muted">
            Reset
          </Heading>
        </div>
        <Card padding="none">
          <div className={`${ROW_CLASSES} flex-wrap`}>
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <IconBadge tone="danger" size="sm" aria-hidden="true">
                {SETTINGS_ICONS.reset}
              </IconBadge>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Text as="span" size="sm" weight="medium">
                  Reset Aerial
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  Erase local runtime state and start fresh from onboarding.
                </Text>
              </div>
            </div>
            <AlertDialog.Root open={resetDialogOpen} onOpenChange={setResetDialogOpen}>
              <AlertDialog.Trigger
                render={
                  <Button
                    variant="danger"
                    size="sm"
                    touchTarget
                    disabled={isBusy}
                  >
                    Reset…
                  </Button>
                }
              />
              <AlertDialog.Portal>
                <AlertDialog.Backdrop />
                <AlertDialog.Popup>
                  <AlertDialog.Header>
                    <AlertDialog.Title>Reset Aerial?</AlertDialog.Title>
                    <AlertDialog.Close />
                  </AlertDialog.Header>
                  <AlertDialog.Body>
                    <AlertDialog.Description>
                      Erase local runtime state and start fresh from onboarding. This action cannot
                      be undone.
                    </AlertDialog.Description>
                  </AlertDialog.Body>
                  <AlertDialog.Footer>
                    <AlertDialog.Close
                      render={
                        <Button variant="ghost" size="sm">
                          Cancel
                        </Button>
                      }
                    />
                    <Button
                      variant="danger"
                      size="sm"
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
      </div>
    </main>
  );
}
