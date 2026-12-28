import { useMemo, useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from './App';
import { useDesktopStore } from './store/desktopStore';
import {
  MOCK_BUILD_CONCURRENCY,
  MOCK_BUILD_CONCURRENCY_UNAVAILABLE,
  MOCK_DIAGNOSTICS_REPORT,
  MOCK_LOG_LINES,
  MOCK_SNAPSHOT_ERROR,
  MOCK_SNAPSHOT_INSTALLING,
  MOCK_SNAPSHOT_ONBOARDING_ERROR,
  MOCK_SNAPSHOT_ONBOARDING_READY,
  MOCK_SNAPSHOT_ONBOARDING_WELCOME,
  MOCK_SNAPSHOT_RUNNING,
  MOCK_SNAPSHOT_SETUP_PENDING,
  MOCK_SNAPSHOT_STOPPED,
  MOCK_UPDATES_AVAILABLE,
  MOCK_UPDATES_CHECKPOINT,
  MOCK_UPDATES_NONE,
  createMockDesktopBridge,
  seedDesktopStore,
  type DesktopStorySeed,
  type MockBridgeOptions,
} from './storybook/mockBridge';
import type { AllUpdatesStatus, BuildConcurrencySettings } from './types';
import OnboardingView from './views/OnboardingView';
import SettingsView from './views/SettingsView';

const meta: Meta = {
  title: 'Desktop/Pages',
  // Stories share the singleton useDesktopStore, so keep them off a shared autodocs canvas.
  tags: ['!autodocs'],
  parameters: {
    layout: 'fullscreen',
    options: {
      showPanel: false,
    },
  },
};

export default meta;
type Story = StoryObj;

function registerStoreSeed(seed: DesktopStorySeed): () => void {
  seedDesktopStore(seed);
  return () => {
    useDesktopStore.getState().resetStore();
  };
}

function PopoverStage({ options }: { readonly options?: MockBridgeOptions }) {
  const bridge = useMemo(() => createMockDesktopBridge(options), [options]);

  return (
    <div className="flex min-h-screen items-start justify-center p-6 sm:p-10">
      <div className="w-full max-w-[340px] rounded-2xl border border-[var(--ae-glass-hairline)] bg-[rgb(var(--ae-canvas-rgb)/0.88)] shadow-2xl backdrop-blur-xl">
        <App bridge={bridge} view="popover" />
      </div>
    </div>
  );
}

interface SettingsStageProps {
  readonly initialUpdates: AllUpdatesStatus;
  readonly initialConcurrency?: BuildConcurrencySettings;
  readonly selfUpdateError?: string | null;
}

function SettingsStage({
  initialUpdates,
  initialConcurrency = MOCK_BUILD_CONCURRENCY,
  selfUpdateError = null,
}: SettingsStageProps) {
  const [updates, setUpdates] = useState<AllUpdatesStatus>(initialUpdates);
  const [concurrency, setConcurrency] = useState<BuildConcurrencySettings>(initialConcurrency);
  const [activeSelfUpdateError, setActiveSelfUpdateError] = useState<string | null>(
    selfUpdateError,
  );
  const [checkingUpdates, setCheckingUpdates] = useState(false);

  return (
    <SettingsView
      allUpdates={updates}
      checkingUpdates={checkingUpdates}
      cancelling={false}
      selfUpdateError={activeSelfUpdateError}
      onSetVMResources={(cpus, memoryGib) => {
        useDesktopStore.getState().setVMResources({ cpus, memory_gib: memoryGib });
      }}
      onGetBuildConcurrency={async () => concurrency}
      onSetBuildConcurrency={async (maxActiveChunks) => {
        const next: BuildConcurrencySettings = {
          ...concurrency,
          max_active_chunks: maxActiveChunks,
          configured: true,
        };
        setConcurrency(next);
        return next;
      }}
      onUpdatePrefs={(prefs) => {
        useDesktopStore.getState().setPrefs(prefs);
      }}
      onCheckUpdates={() => {
        setCheckingUpdates(true);
        window.setTimeout(() => {
          setCheckingUpdates(false);
        }, 250);
      }}
      onApplyClusterUpdates={() => {
        setUpdates(MOCK_UPDATES_NONE);
      }}
      onUpdateDesktopApp={() => {
        setActiveSelfUpdateError(null);
      }}
      onDismissSelfUpdateError={() => {
        setActiveSelfUpdateError(null);
        useDesktopStore.getState().setLastSelfUpdateError(null);
      }}
      onRefreshRuntime={() => undefined}
      onReset={() => {
        useDesktopStore.getState().hydrateSnapshot(MOCK_SNAPSHOT_ONBOARDING_WELCOME);
      }}
      onCancelOperation={() => {
        useDesktopStore.getState().setProgress(null);
        useDesktopStore.getState().setBusyAction(null);
      }}
      onToggleLogs={() => {
        const store = useDesktopStore.getState();
        const nextOpen = !store.logsOpen;
        store.setLogsOpen(nextOpen);
        if (nextOpen) {
          store.setLogsState({ kind: 'ready', lines: MOCK_LOG_LINES });
        }
      }}
      onRefreshLogs={() => {
        useDesktopStore.getState().setLogsState({ kind: 'ready', lines: MOCK_LOG_LINES });
      }}
      onCopyDiagnostics={async () => MOCK_DIAGNOSTICS_REPORT}
      onOpenLogFolder={() => undefined}
      onOpenURL={() => undefined}
    />
  );
}

function OnboardingStage() {
  return (
    <OnboardingView
      cancelling={false}
      onInstall={() => {
        useDesktopStore.getState().hydrateSnapshot(MOCK_SNAPSHOT_INSTALLING);
      }}
      onCancelOperation={() => {
        useDesktopStore.getState().hydrateSnapshot(MOCK_SNAPSHOT_ONBOARDING_WELCOME);
      }}
      onOpenSetupWizard={() => undefined}
    />
  );
}

export const PopoverRunning: Story = {
  name: 'Popover / Running',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_RUNNING,
    }),
  render: () => <PopoverStage />,
};

export const PopoverStopped: Story = {
  name: 'Popover / Stopped',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_STOPPED,
    }),
  render: () => <PopoverStage options={{ snapshot: MOCK_SNAPSHOT_STOPPED }} />,
};

export const PopoverSetupPending: Story = {
  name: 'Popover / Setup Pending',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_SETUP_PENDING,
    }),
  render: () => <PopoverStage options={{ snapshot: MOCK_SNAPSHOT_SETUP_PENDING }} />,
};

export const PopoverUpdateAvailable: Story = {
  name: 'Popover / Update Available',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_RUNNING,
    }),
  render: () => (
    <PopoverStage
      options={{
        snapshot: MOCK_SNAPSHOT_RUNNING,
        updates: MOCK_UPDATES_AVAILABLE,
      }}
    />
  ),
};

export const PopoverInstalling: Story = {
  name: 'Popover / Installing',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_INSTALLING,
    }),
  render: () => <PopoverStage options={{ snapshot: MOCK_SNAPSHOT_INSTALLING }} />,
};

export const PopoverError: Story = {
  name: 'Popover / Error',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_ERROR,
      errorMessage: 'Failed to reach local cluster ingress on http://127.0.0.1:30080.',
    }),
  render: () => (
    <PopoverStage
      options={{
        snapshot: MOCK_SNAPSHOT_ERROR,
        updates: MOCK_UPDATES_AVAILABLE,
      }}
    />
  ),
};

export const OnboardingWelcome: Story = {
  name: 'Onboarding / Welcome',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_ONBOARDING_WELCOME,
    }),
  render: () => <OnboardingStage />,
};

export const OnboardingInstalling: Story = {
  name: 'Onboarding / Installing',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_INSTALLING,
    }),
  render: () => <OnboardingStage />,
};

export const OnboardingReady: Story = {
  name: 'Onboarding / Ready',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_ONBOARDING_READY,
    }),
  render: () => <OnboardingStage />,
};

export const OnboardingError: Story = {
  name: 'Onboarding / Error',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_ONBOARDING_ERROR,
      errorMessage: 'Download interrupted before verification completed. Check network and retry.',
    }),
  render: () => <OnboardingStage />,
};

export const SettingsRunning: Story = {
  name: 'Settings / Running',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_RUNNING,
    }),
  render: () => <SettingsStage initialUpdates={MOCK_UPDATES_NONE} />,
};

export const SettingsUpdateAvailable: Story = {
  name: 'Settings / Update Available',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_RUNNING,
    }),
  render: () => <SettingsStage initialUpdates={MOCK_UPDATES_CHECKPOINT} />,
};

export const SettingsActivityLogs: Story = {
  name: 'Settings / Activity Logs Open',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_RUNNING,
      logsOpen: true,
      logsState: { kind: 'ready', lines: MOCK_LOG_LINES },
    }),
  render: () => <SettingsStage initialUpdates={MOCK_UPDATES_NONE} />,
};

export const SettingsError: Story = {
  name: 'Settings / Error',
  beforeEach: () =>
    registerStoreSeed({
      snapshot: MOCK_SNAPSHOT_ERROR,
      errorMessage: 'Could not apply VM resource change while the runtime is stopped in error state.',
    }),
  render: () => (
    <SettingsStage
      initialUpdates={MOCK_UPDATES_AVAILABLE}
      initialConcurrency={MOCK_BUILD_CONCURRENCY_UNAVAILABLE}
      selfUpdateError={MOCK_SNAPSHOT_ERROR.last_self_update_error ?? null}
    />
  ),
};
