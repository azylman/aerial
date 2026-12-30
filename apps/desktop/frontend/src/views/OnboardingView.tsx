import { Banner, Button, Card, Stepper, type StepperItem } from '@aerial/ui';
import aerialOnboardingLogo from '../assets/aerial-onboarding-logo.svg';
import { ProgressBanner } from '../components/ProgressBanner';
import { useDesktopStore } from '../store/desktopStore';

const ONBOARDING_LOGO = (
  <img src={aerialOnboardingLogo} alt="" width={56} height={56} aria-hidden="true" />
);

export interface OnboardingViewProps {
  readonly cancelling: boolean;
  readonly onInstall: () => void;
  readonly onCancelOperation: () => void;
  readonly onOpenSetupWizard: () => void;
}

export default function OnboardingView({
  cancelling,
  onInstall,
  onCancelOperation,
  onOpenSetupWizard,
}: OnboardingViewProps) {
  const status = useDesktopStore((s) => s.status);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const errorMessage = useDesktopStore((s) => s.errorMessage);
  const progress = useDesktopStore((s) => s.progress);

  const isRunning = status.state === 'running';
  const isBusy = busyAction !== null || status.state === 'starting';
  const isCancellable = busyAction === 'install' || busyAction === 'start';
  const step1State = isRunning ? 'done' : 'active';
  const step2State = isRunning ? 'active' : 'pending';
  const checklistSteps: readonly StepperItem[] = [
    { id: 'runtime', label: 'Download & start local runtime', status: step1State },
    { id: 'configure', label: 'Configure Aerial in browser', status: step2State },
  ];

  return (
    <main className="relative flex min-h-screen items-center justify-center overscroll-contain px-6 pt-14 pb-6">
      <div
        className="fixed inset-x-0 top-0 z-10 h-[52px] [-webkit-app-region:drag] [--wails-draggable:drag]"
        aria-hidden="true"
      />
      <div className="flex w-full max-w-[400px] flex-col items-center gap-3 text-center">
        <div className="flex items-center justify-center">{ONBOARDING_LOGO}</div>
        <h1 className="m-0 text-xl font-semibold tracking-[-0.025em]">
          {isRunning ? 'Aerial is Ready' : 'Welcome to Aerial'}
        </h1>
        <p className="m-0 max-w-[340px] text-[13px] leading-[1.5] text-ink-muted">
          {isRunning
            ? 'Finish setting up your personal assistant in your browser.'
            : isBusy
              ? 'Downloading and preparing Aerial on your Mac. This only happens once.'
              : 'Aerial runs privately on your Mac. Initial setup downloads the runtime once (~2–5 minutes).'}
        </p>

        <Card
          size="sm"
          className="w-full gap-0 overflow-hidden p-3 text-left"
        >
          <Stepper
            aria-label="Setup checklist"
            orientation="vertical"
            steps={checklistSteps}
          />
        </Card>

        {errorMessage ? (
          <Banner
            tone="danger"
            size="sm"
            dismissLabel="Dismiss error"
            onDismiss={() => useDesktopStore.getState().setErrorMessage(null)}
            className="text-left"
          >
            <span className="break-words">{errorMessage}</span>
          </Banner>
        ) : null}

        {progress ? (
          <ProgressBanner
            onCancel={isCancellable ? onCancelOperation : undefined}
            cancelling={cancelling}
          />
        ) : null}

        <div className="flex w-full flex-col items-center gap-2 pt-1">
          {isRunning ? (
            <>
              <Button
                variant="primary"
                size="md"
                className="min-w-[200px] px-5 font-semibold"
                onClick={onOpenSetupWizard}
              >
                Open Setup in Browser
              </Button>
              <p className="m-0 text-[11px] text-ink-muted">
                Aerial stays accessible anytime from your menu bar.
              </p>
            </>
          ) : (
            <Button
              variant="primary"
              size="md"
              className="min-w-[200px] px-5 font-semibold"
              disabled={isBusy}
              onClick={onInstall}
            >
              {isBusy ? 'Setting Up Aerial...' : 'Get Started'}
            </Button>
          )}
        </div>
      </div>
    </main>
  );
}
