import { Banner, Button, Card, Stepper, type StepperItem } from '@aerial/ui';
import { ProgressBanner } from '../components/ProgressBanner';
import { useDesktopStore } from '../store/desktopStore';

const ONBOARDING_LOGO = (
  <svg width="56" height="56" viewBox="0 0 128 128" fill="none" aria-hidden="true">
    <defs>
      <clipPath id="aerial-ob-clip">
        <rect x="2" y="2" width="124" height="124" rx="28" />
      </clipPath>
      <linearGradient id="aerial-ob-bg" x1="64" y1="2" x2="64" y2="126" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#252438" />
        <stop offset="48%" stopColor="#181826" />
        <stop offset="100%" stopColor="#0f0f19" />
      </linearGradient>
      <radialGradient id="aerial-ob-glow" cx="64" cy="66" r="56" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#8b5cf6" stopOpacity="0.52" />
        <stop offset="45%" stopColor="#6346e8" stopOpacity="0.22" />
        <stop offset="100%" stopColor="#181826" stopOpacity="0" />
      </radialGradient>
      <linearGradient id="aerial-ob-rim" x1="64" y1="2" x2="64" y2="126" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#9e7ce8" stopOpacity="0.82" />
        <stop offset="48%" stopColor="#584688" stopOpacity="0.62" />
        <stop offset="100%" stopColor="#2c2446" stopOpacity="0.9" />
      </linearGradient>
      <linearGradient id="aerial-ob-accent" x1="8" y1="0" x2="120" y2="0" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stopColor="#b85cff" />
        <stop offset="48%" stopColor="#7466ff" />
        <stop offset="100%" stopColor="#369eff" />
      </linearGradient>
    </defs>
    <g clipPath="url(#aerial-ob-clip)">
      <rect x="2" y="2" width="124" height="124" rx="28" fill="url(#aerial-ob-bg)" />
      <rect x="2" y="2" width="124" height="124" rx="28" fill="url(#aerial-ob-glow)" />
    </g>
    <rect x="2" y="2" width="124" height="124" rx="28" stroke="url(#aerial-ob-rim)" strokeWidth="2" />
    <g transform="translate(6, 22) scale(0.90625)" fill="url(#aerial-ob-accent)">
      <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
      <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
      <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
      <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
    </g>
  </svg>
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
