import { Suspense, lazy, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { AppHeader, Badge, Banner, Button, Card, Icon, IconBadge, Kbd, Spinner, StatusDot, cn } from '@aerial/ui';
import aerialLogoTile from './assets/aerial-logo-tile.svg';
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
  <img src={aerialLogoTile} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
);

const CONSOLE_GRID_ICON = <Icon name="grid" size={14} strokeWidth={1.75} />;

const DISCORD_CHAT_ICON = <Icon name="chat" size={14} strokeWidth={1.75} />;

const EXTERNAL_ARROW_ICON = <Icon name="external" size={12} strokeWidth={1.75} />;

const PLUG_ICON = <Icon name="plug" size={14} strokeWidth={1.75} />;

const SETTINGS_GEAR_ICON = <Icon name="settings" size={14} strokeWidth={1.75} />;

const POWER_ICON = <Icon name="power" size={14} strokeWidth={1.75} />;

function handleRovingToolbarKeyDown(
  event: ReactKeyboardEvent<HTMLDivElement>,
  setActiveIndex: (index: number) => void,
) {
  if (
    event.key !== 'ArrowRight' &&
    event.key !== 'ArrowLeft' &&
    event.key !== 'Home' &&
    event.key !== 'End'
  ) {
    return;
  }
  const buttons = Array.from(
    event.currentTarget.querySelectorAll<HTMLButtonElement>('button'),
  ).filter((btn) => !btn.disabled);
  if (buttons.length === 0) {
    return;
  }
  const currentIdx = buttons.findIndex((btn) => btn === document.activeElement);
  const startIdx = currentIdx === -1 ? 0 : currentIdx;
  let nextIdx = startIdx;
  if (event.key === 'ArrowRight') {
    nextIdx = (startIdx + 1) % buttons.length;
  } else if (event.key === 'ArrowLeft') {
    nextIdx = (startIdx - 1 + buttons.length) % buttons.length;
  } else if (event.key === 'Home') {
    nextIdx = 0;
  } else if (event.key === 'End') {
    nextIdx = buttons.length - 1;
  }
  const target = buttons[nextIdx];
  if (target) {
    event.preventDefault();
    setActiveIndex(nextIdx);
    target.focus();
  }
}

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
    <AppHeader
      variant="transparent"
      sticky={false}
      blur={false}
      className="-mx-4 w-auto max-w-none sm:-mx-5"
    >
      <div className="flex w-full items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          {LOGO_ICON}
          <h1 className="m-0 text-sm font-semibold tracking-tight">Aerial</h1>
        </div>
        <span
          className="inline-flex shrink-0 items-center gap-1.5 py-0.5 text-xs font-medium text-ink-muted"
          data-state={badgeState}
          role="status"
        >
          <StatusDot
            tone={
              badgeState === 'running'
                ? 'ok'
                : badgeState === 'starting'
                  ? 'warn'
                  : badgeState === 'error'
                    ? 'danger'
                    : 'neutral'
            }
            size="sm"
          />
          <span>{badgeLabel}</span>
        </span>
      </div>
    </AppHeader>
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
  const [quickFocusIndex, setQuickFocusIndex] = useState(0);
  const [serviceFocusIndex, setServiceFocusIndex] = useState(0);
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
  const effectiveQuickFocusIndex = hasDiscordLink ? Math.min(quickFocusIndex, 1) : 0;

  const freshInstallSteps = [
    { id: 'install', label: 'Install Runtime', status: 'active' as const },
    { id: 'finish', label: 'Finish Setup', status: 'pending' as const },
  ];
  const finishSetupSteps = [
    { id: 'install', label: 'Install Runtime', status: 'done' as const },
    { id: 'finish', label: 'Finish Setup', status: 'active' as const },
  ];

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
        >
          <div className="flex flex-col gap-1.5">
            <span className="text-xs leading-snug text-ink-muted">
              {updateBannerItems.join(' · ')}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {allUpdates.any_cluster ? (
                <Button
                  variant="primary"
                  size="sm"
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
        >
          <div className="flex flex-col gap-2">
            <span className="break-words">{activeSelfUpdateError}</span>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                size="sm"
                disabled={isBusy}
                onClick={() => void handleUpdateDesktopApp()}
              >
                {busyAction === 'self_update' ? 'Updating...' : 'Retry Update'}
              </Button>
              {desktopReleaseURL ? (
                <Button
                  variant="link"
                  size="xs"
                  onClick={() =>
                    void openLink('open release notes', () => bridge.openURL(desktopReleaseURL))
                  }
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
          size="sm"
          dismissLabel="Dismiss error"
          onDismiss={() => useDesktopStore.getState().setErrorMessage(null)}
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
            <Card size="sm" padding="sm" tone="accent">
              <nav aria-label="Setup steps" className="min-w-0">
                <ol className="m-0 flex list-none flex-wrap items-center gap-1.5 p-0">
                  {freshInstallSteps.map((step, index) => (
                    <li key={step.id} data-step-id={step.id} data-status={step.status}>
                      <div aria-current={step.status === 'active' ? 'step' : undefined}>
                        <Badge tone={step.status === 'active' ? 'accent' : 'neutral'} size="sm">
                          <span aria-hidden="true" className="font-mono tabular-nums">
                            {index + 1}
                          </span>
                          <span>{step.label}</span>
                        </Badge>
                      </div>
                    </li>
                  ))}
                </ol>
              </nav>
              <p className="m-0 text-xs leading-normal text-ink-muted">
                Downloads the local runtime once (~2–5 min)
              </p>
              <Button
                variant="primary"
                size="sm"
                className="w-full"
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
                  <div
                    role="toolbar"
                    aria-label="Quick actions"
                    onKeyDown={(event) => handleRovingToolbarKeyDown(event, setQuickFocusIndex)}
                    className={cn(
                      'grid min-w-0 gap-2',
                      hasDiscordLink ? 'grid-cols-2' : 'grid-cols-1',
                    )}
                  >
                    <Card
                      size="sm"
                      padding="xs"
                      tone="accent"
                      surface="soft"
                      interactive
                      render={
                        <button
                          type="button"
                          tabIndex={effectiveQuickFocusIndex === 0 ? 0 : -1}
                          onFocus={() => setQuickFocusIndex(0)}
                          disabled={isBusy}
                          onClick={() =>
                            void openLink('open console', () => bridge.openConsole(), true)
                          }
                        />
                      }
                    >
                      <div className="flex items-center justify-between gap-1.5">
                        <IconBadge tone="accent" size="xs" aria-hidden="true">
                          {CONSOLE_GRID_ICON}
                        </IconBadge>
                        <span
                          className="inline-flex shrink-0 items-center justify-center text-ink-muted"
                          aria-hidden="true"
                        >
                          {EXTERNAL_ARROW_ICON}
                        </span>
                      </div>
                      <div className="flex min-w-0 flex-col gap-px">
                        <span className="truncate text-sm font-semibold text-ink">Console</span>
                        <span className="truncate text-xs font-normal text-ink-muted">
                          Open dashboard
                        </span>
                      </div>
                    </Card>
                    {hasDiscordLink ? (
                      <Card
                        size="sm"
                        padding="xs"
                        interactive
                        render={
                          <button
                            type="button"
                            tabIndex={effectiveQuickFocusIndex === 1 ? 0 : -1}
                            onFocus={() => setQuickFocusIndex(1)}
                            disabled={isBusy}
                            onClick={() =>
                              void openLink('open Discord', () => bridge.openDiscord(), true)
                            }
                          />
                        }
                      >
                        <div className="flex items-center justify-between gap-1.5">
                          <IconBadge tone="info" size="xs" aria-hidden="true">
                            {DISCORD_CHAT_ICON}
                          </IconBadge>
                          <span
                            className="inline-flex shrink-0 items-center justify-center text-ink-muted"
                            aria-hidden="true"
                          >
                            {EXTERNAL_ARROW_ICON}
                          </span>
                        </div>
                        <div className="flex min-w-0 flex-col gap-px">
                          <span className="truncate text-sm font-semibold text-ink">
                            Discord
                          </span>
                          <span className="truncate text-xs font-normal text-ink-muted">
                            {discordSubtitle}
                          </span>
                        </div>
                      </Card>
                    ) : null}
                  </div>
                  <Card
                    size="sm"
                    padding="xs"
                    interactive
                    className="w-full"
                    render={
                      <button
                        type="button"
                        disabled={isBusy}
                        onClick={() =>
                          void openLink('manage connections', () => bridge.openConnections(), true)
                        }
                      />
                    }
                  >
                    <div className="flex w-full min-w-0 items-center justify-between gap-2.5">
                      <span className="inline-flex min-w-0 items-center gap-2">
                        <IconBadge tone="ok" size="xs" aria-hidden="true">
                          {PLUG_ICON}
                        </IconBadge>
                        <span className="truncate text-sm font-medium text-ink">
                          Connections
                        </span>
                      </span>
                      <span className="shrink-0 text-xs font-medium text-ink-muted" aria-hidden="true">
                        Manage ›
                      </span>
                    </div>
                  </Card>
                </>
              ) : (
                <Card size="sm" padding="sm" tone="accent">
                  <nav aria-label="Setup steps" className="min-w-0">
                    <ol className="m-0 flex list-none flex-wrap items-center gap-1.5 p-0">
                      {finishSetupSteps.map((step, index) => (
                        <li key={step.id} data-step-id={step.id} data-status={step.status}>
                          <div aria-current={step.status === 'active' ? 'step' : undefined}>
                            <Badge
                              tone={step.status === 'done' ? 'ok' : step.status === 'active' ? 'accent' : 'neutral'}
                              size="sm"
                            >
                              <span aria-hidden="true" className="inline-flex items-center font-mono tabular-nums">
                                {step.status === 'done' ? <Icon name="check" size={11} strokeWidth={2.25} /> : index + 1}
                              </span>
                              <span>{step.label}</span>
                            </Badge>
                          </div>
                        </li>
                      ))}
                    </ol>
                  </nav>
                  <p className="m-0 text-xs leading-normal text-ink-muted">
                    Connect Discord, AI keys &amp; persona in your browser
                  </p>
                  <Button
                    variant="primary"
                    size="sm"
                    className="w-full"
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
              <Card variant="inset" size="sm" padding="xs">
                <div
                  role="toolbar"
                  aria-label="Service controls"
                  onKeyDown={(event) => handleRovingToolbarKeyDown(event, setServiceFocusIndex)}
                  className="grid min-w-0 grid-cols-2 gap-1.5"
                >
                  {showStopConfirm ? (
                    <>
                      <Button
                        key="confirm-stop"
                        variant="danger"
                        size="xs"
                        className="w-full"
                        tabIndex={serviceFocusIndex === 0 ? 0 : -1}
                        onFocus={() => setServiceFocusIndex(0)}
                        onClick={() => void runAction('stop', () => bridge.stop())}
                      >
                        Confirm Stop
                      </Button>
                      <Button
                        key="cancel-stop"
                        variant="ghost"
                        size="xs"
                        className="w-full"
                        autoFocus
                        tabIndex={serviceFocusIndex === 1 ? 0 : -1}
                        onFocus={() => setServiceFocusIndex(1)}
                        onClick={() => {
                          setConfirmingStop(false);
                          setServiceFocusIndex(0);
                        }}
                      >
                        Cancel
                      </Button>
                    </>
                  ) : (
                    <>
                      <Button
                        key="restart"
                        variant="ghost"
                        size="xs"
                        className="w-full"
                        tabIndex={serviceFocusIndex === 0 ? 0 : -1}
                        onFocus={() => setServiceFocusIndex(0)}
                        disabled={isBusy}
                        onClick={() => void runAction('restart', () => bridge.restart())}
                      >
                        {busyAction === 'restart' ? 'Restarting...' : 'Restart'}
                      </Button>
                      <Button
                        key="stop"
                        variant="secondary"
                        size="xs"
                        className="w-full"
                        tabIndex={serviceFocusIndex === 1 ? 0 : -1}
                        onFocus={() => setServiceFocusIndex(1)}
                        disabled={isBusy}
                        onClick={() => {
                          setServiceFocusIndex(1);
                          setConfirmingStop(true);
                        }}
                      >
                        {busyAction === 'stop' ? 'Stopping...' : 'Stop'}
                      </Button>
                    </>
                  )}
                </div>
              </Card>
            </>
          ) : (
            <Button
              variant="primary"
              size="sm"
              className="w-full"
              disabled={isBusy || status.state === 'starting'}
              onClick={() => void runAction('start', () => bridge.start())}
            >
              {busyAction === 'start' || status.state === 'starting' ? 'Starting...' : 'Start Aerial'}
            </Button>
          )}
        </section>
      ) : null}

      <nav
        className="flex flex-col gap-0.5 border-t border-border pt-2"
        aria-label="Application menu"
      >
        <Button
          variant="ghost"
          size="sm"
          className="w-full justify-between"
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
          <Kbd size="sm" aria-hidden="true">
            ⌘,
          </Kbd>
        </Button>
        <Button
          variant="ghost"
          size="sm"
          className="group w-full justify-between"
          onClick={() => void openLink('quit Aerial', () => bridge.quit())}
        >
          <span className="inline-flex min-w-0 items-center gap-2">
            <span
              className="inline-flex shrink-0 items-center justify-center text-ink-muted group-hover:text-danger"
              aria-hidden="true"
            >
              {POWER_ICON}
            </span>
            <span className="group-hover:text-danger">Quit Aerial</span>
          </span>
          <Kbd size="sm" aria-hidden="true">
            ⌘Q
          </Kbd>
        </Button>
      </nav>
    </main>
  );
}

export default App;
