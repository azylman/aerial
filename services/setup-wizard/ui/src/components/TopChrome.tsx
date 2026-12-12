import { useShallow } from 'zustand/react/shallow';
import { canNavigateToStep, TOP_NAV_STEPS, useWizardStore } from '../store/wizardStore';

const BRAND_LOGO = (
  <svg width="20" height="15" viewBox="0 0 128 96" fill="currentColor" aria-hidden="true">
    <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
    <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
    <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
    <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
  </svg>
);

const STEP_CHECK_ICON = (
  <svg
    width="10"
    height="10"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const SUN_ICON = (
  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
  </svg>
);

const MOON_ICON = (
  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
  </svg>
);

export function TopChrome() {
  const {
    assistantName,
    avatarUrl,
    activeView,
    currentStep,
    completedSteps,
    status,
    theme,
    setStep,
    openHub,
    toggleTheme,
  } = useWizardStore(
    useShallow((s) => ({
      assistantName: s.assistantName,
      avatarUrl: s.avatarUrl,
      activeView: s.activeView,
      currentStep: s.currentStep,
      completedSteps: s.completedSteps,
      status: s.status,
      theme: s.theme,
      setStep: s.setStep,
      openHub: s.openHub,
      toggleTheme: s.toggleTheme,
    })),
  );

  const isConnected = status?.mode === 'day2';
  const showOverviewReturn = isConnected && activeView === 'step';

  return (
    <header className="top-chrome">
      <div className="chrome-brand">
        <div className="brand-mark">
          {avatarUrl ? (
            <img src={avatarUrl} alt={`${assistantName} avatar`} className="brand-avatar" />
          ) : (
            BRAND_LOGO
          )}
        </div>
        {showOverviewReturn ? (
          <button
            type="button"
            className="chrome-back-btn"
            onClick={openHub}
          >
            ← Overview
          </button>
        ) : (
          <span className="brand-name">{assistantName}</span>
        )}
      </div>

      <div className="chrome-progress">
        {activeView === 'step' ? (
          <>
            <nav className="step-dots" aria-label="Setup progress">
              {TOP_NAV_STEPS.map((step) => {
                const done = step.matchSteps.every((id) => completedSteps[id]);
                const active = step.matchSteps.includes(currentStep);
                const reachable =
                  active ||
                  done ||
                  canNavigateToStep(step.targetStep, completedSteps, status?.mode, currentStep);
                const blockedReason = !reachable
                  ? !completedSteps[2] && step.targetStep === 3
                    ? 'Complete Discord Bot setup first'
                    : !completedSteps[2]
                      ? 'Complete Discord Bot and Config Repository setup first'
                      : 'Complete Config Repository setup first'
                  : null;
                const label = `Step ${step.displayIndex}: ${step.shortLabel}${done ? ' (completed)' : ''}`;
                return (
                  <button
                    key={step.targetStep}
                    type="button"
                    className="step-dot"
                    aria-label={label}
                    title={blockedReason ?? `Step ${step.displayIndex}: ${step.label}`}
                    aria-current={active ? 'step' : undefined}
                    disabled={!reachable}
                    aria-disabled={!reachable ? 'true' : undefined}
                    data-active={active ? 'true' : 'false'}
                    data-completed={done ? 'true' : 'false'}
                    onClick={() => setStep(step.targetStep)}
                  >
                    {done ? <span className="step-check">{STEP_CHECK_ICON}</span> : null}
                  </button>
                );
              })}
            </nav>
            {TOP_NAV_STEPS.filter((s) => s.matchSteps.includes(currentStep)).map((activeNav) => (
              <span key={activeNav.targetStep} className="step-current-label tabular-nums">
                {activeNav.displayIndex} / {TOP_NAV_STEPS.length} · {activeNav.shortLabel}
              </span>
            ))}
          </>
        ) : null}
      </div>

      <div className="chrome-right" role="toolbar" aria-label="Setup controls">
        {isConnected ? (
          <span className="status-pill" data-state="connected" aria-live="polite">
            <span className="status-dot" aria-hidden="true" />
            <span>Connected</span>
          </span>
        ) : null}
        <button
          type="button"
          className="icon-btn"
          aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
          title="Toggle color theme"
          onClick={toggleTheme}
        >
          {theme === 'dark' ? SUN_ICON : MOON_ICON}
        </button>
      </div>
    </header>
  );
}
