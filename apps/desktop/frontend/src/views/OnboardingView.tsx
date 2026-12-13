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

const CHECK_ICON = (
  <svg width="11" height="11" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path
      d="M3.5 8.5 6.5 11.5 12.5 4.5"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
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

  return (
    <main className="onboarding-shell">
      <div className="window-drag-region" aria-hidden="true" />
      <div className="onboarding-content">
        <div className="onboarding-brand">{ONBOARDING_LOGO}</div>
        <h1 className="onboarding-title">
          {isRunning ? 'Aerial is Ready' : 'Welcome to Aerial'}
        </h1>
        <p className="onboarding-subtitle">
          {isRunning
            ? 'Finish setting up your personal assistant in your browser.'
            : isBusy
              ? 'Downloading and preparing Aerial on your Mac. This only happens once.'
              : 'Aerial runs privately on your Mac. Initial setup downloads the runtime once (~2–5 minutes).'}
        </p>

        <ol className="onboarding-checklist" aria-label="Setup checklist">
          <li className="onboarding-checklist-item" data-step-state={step1State}>
            <span className="setup-step-badge" aria-hidden="true">
              {step1State === 'done' ? CHECK_ICON : '1'}
            </span>
            <span className="onboarding-checklist-label">
              Download &amp; start local runtime
            </span>
          </li>
          <li className="onboarding-checklist-item" data-step-state={step2State}>
            <span className="setup-step-badge" aria-hidden="true">
              2
            </span>
            <span className="onboarding-checklist-label">
              Configure Aerial in browser
            </span>
          </li>
        </ol>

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

        {progress ? (
          <ProgressBanner
            onCancel={isCancellable ? onCancelOperation : undefined}
            cancelling={cancelling}
          />
        ) : null}

        <div className="onboarding-actions">
          {isRunning ? (
            <>
              <button
                type="button"
                className="btn btn-primary btn-lg"
                onClick={onOpenSetupWizard}
              >
                Open Setup in Browser
              </button>
              <p className="onboarding-hint">
                Aerial stays accessible anytime from your menu bar.
              </p>
            </>
          ) : (
            <button
              type="button"
              className="btn btn-primary btn-lg"
              disabled={isBusy}
              onClick={onInstall}
            >
              {isBusy ? 'Setting Up Aerial...' : 'Get Started'}
            </button>
          )}
        </div>
      </div>
    </main>
  );
}
