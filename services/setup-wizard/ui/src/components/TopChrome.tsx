import { useShallow } from 'zustand/react/shallow';
import { useWizardStore, WIZARD_STEPS } from '../store/wizardStore';

const BRAND_LOGO = (
  <svg width="32" height="32" viewBox="0 0 128 128" aria-hidden="true" className="brand-avatar">
    <rect width="128" height="128" rx="28" fill="#181825" />
    <g transform="translate(0 16)" fill="#cba6f7">
      <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
      <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
      <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
      <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
    </g>
  </svg>
);

const CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path d="M3 7.3L5.6 9.9L11 4.2" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const SUN_ICON = (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <circle cx="8" cy="8" r="3.2" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 1.5V3M8 13V14.5M1.5 8H3M13 8H14.5M3.4 3.4L4.5 4.5M11.5 11.5L12.6 12.6M12.6 3.4L11.5 4.5M4.5 11.5L3.4 12.6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

const MOON_ICON = (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
    <path d="M13.2 9.8A5.5 5.5 0 0 1 6.2 2.8a5.5 5.5 0 1 0 7 7Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
  </svg>
);

export function TopChrome() {
  const { assistantName, avatarUrl, currentStep, completedSteps, status, theme, setStep, toggleTheme } =
    useWizardStore(
      useShallow((s) => ({
        assistantName: s.assistantName,
        avatarUrl: s.avatarUrl,
        currentStep: s.currentStep,
        completedSteps: s.completedSteps,
        status: s.status,
        theme: s.theme,
        setStep: s.setStep,
        toggleTheme: s.toggleTheme,
      })),
    );

  const isConnected = status?.mode === 'day2';
  const statusLabel = isConnected ? 'Connected' : 'Setup in progress';

  return (
    <header className="top-chrome">
      <div className="top-chrome-row">
        <div className="brand-group">
          {avatarUrl ? (
            <img src={avatarUrl} alt={`${assistantName} avatar`} className="brand-avatar" />
          ) : (
            BRAND_LOGO
          )}
          <span className="brand-name">{assistantName} Setup</span>
        </div>

        <div className="chrome-actions" role="toolbar" aria-label="Setup controls">
          <span className="status-pill" data-state={isConnected ? 'connected' : 'setup'}>
            {statusLabel}
          </span>
          <button
            type="button"
            className="icon-btn"
            aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
            onClick={toggleTheme}
          >
            {theme === 'dark' ? SUN_ICON : MOON_ICON}
          </button>
        </div>
      </div>

      <nav className="step-nav" aria-label="Setup steps">
        {WIZARD_STEPS.map((step) => {
          const done = completedSteps[step.id];
          const active = currentStep === step.id;
          return (
            <button
              key={step.id}
              type="button"
              className="step-dot"
              aria-current={active ? 'step' : undefined}
              data-completed={done ? 'true' : 'false'}
              onClick={() => setStep(step.id)}
            >
              {done ? (
                <span className="step-check" aria-label={`${step.label} completed`}>
                  {CHECK_ICON}
                </span>
              ) : (
                <span>{step.id}</span>
              )}
              <span>{step.shortLabel}</span>
            </button>
          );
        })}
      </nav>
    </header>
  );
}
