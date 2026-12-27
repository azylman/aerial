import { Badge, Button, IconButton } from '@aerial/ui';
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

const SUN_ICON = (
  <svg
    width="18"
    height="18"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
  </svg>
);

const MOON_ICON = (
  <svg
    width="18"
    height="18"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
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
    <header className="top-chrome mx-auto mb-[18px] grid w-full max-w-[760px] grid-cols-[1fr_auto] items-center gap-x-2 gap-y-2.5 bg-transparent px-0 py-1 sm:mb-6 sm:grid-cols-[1fr_auto_1fr] sm:gap-3 sm:px-0.5 sm:py-1.5">
      <div className="chrome-brand flex min-w-0 items-center gap-2.5">
        <div className="grid size-[30px] shrink-0 place-items-center overflow-hidden rounded-[9px] bg-transparent text-accent">
          {avatarUrl ? (
            <img
              src={avatarUrl}
              alt={`${assistantName} avatar`}
              className="block size-full rounded-[inherit] object-cover"
            />
          ) : (
            BRAND_LOGO
          )}
        </div>
        {showOverviewReturn ? (
          <Button
            variant="secondary"
            size="sm"
            className="rounded-full border-[var(--ae-hairline)] bg-[var(--ae-card-bg)] px-3.5 text-[0.84rem] font-semibold text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-xl hover:border-accent/60 hover:bg-accent/12"
            onClick={openHub}
          >
            ← Overview
          </Button>
        ) : (
          <span className="hidden min-w-0 truncate text-[0.95rem] font-bold tracking-[-0.01em] text-ink sm:inline">
            {assistantName}
          </span>
        )}
      </div>

      <div className="chrome-progress col-span-full flex w-full min-w-0 flex-col items-center justify-center gap-[5px] empty:hidden sm:col-span-1 sm:w-auto">
        {activeView === 'step' ? (
          <>
            <nav className="step-dots flex items-center justify-center gap-1 sm:gap-[5px]" aria-label="Setup progress">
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
                const dotStateClass = active
                  ? 'w-[26px] before:w-[26px] before:bg-accent sm:w-[34px] sm:before:w-[34px]'
                  : done
                    ? 'w-[18px] before:w-[18px] before:bg-accent/50 sm:w-6 sm:before:w-6'
                    : 'w-[18px] before:w-[18px] before:bg-ink-muted/28 sm:w-6 sm:before:w-6';
                return (
                  <button
                    key={step.targetStep}
                    type="button"
                    className={`step-dot relative inline-flex h-[18px] shrink-0 cursor-pointer appearance-none items-center justify-center rounded-full border-0 bg-transparent p-0 transition-[width,opacity,transform] duration-[220ms] ease-[cubic-bezier(0.22,1,0.36,1)] before:block before:h-[3.5px] before:rounded-full before:content-[''] before:transition-[width,background-color,transform,opacity] before:duration-[220ms] before:ease-[cubic-bezier(0.22,1,0.36,1)] hover:not-disabled:before:bg-accent/65 disabled:cursor-not-allowed disabled:opacity-55 focus-visible:outline-2 focus-visible:outline-offset-[3px] focus-visible:outline-accent motion-reduce:transition-none motion-reduce:before:transition-none ${dotStateClass}`}
                    aria-label={label}
                    title={blockedReason ?? `Step ${step.displayIndex}: ${step.label}`}
                    aria-current={active ? 'step' : undefined}
                    disabled={!reachable}
                    aria-disabled={!reachable ? 'true' : undefined}
                    data-active={active ? 'true' : 'false'}
                    data-completed={done ? 'true' : 'false'}
                    onClick={() => setStep(step.targetStep)}
                  />
                );
              })}
            </nav>
            {TOP_NAV_STEPS.filter((s) => s.matchSteps.includes(currentStep)).map((activeNav) => (
              <span
                key={activeNav.targetStep}
                className="whitespace-nowrap text-[0.72rem] font-semibold text-ink-muted tabular-nums sm:text-[0.76rem]"
              >
                {activeNav.displayIndex} / {TOP_NAV_STEPS.length} · {activeNav.shortLabel}
              </span>
            ))}
          </>
        ) : null}
      </div>

      <div
        className="chrome-right flex shrink-0 items-center justify-end gap-2 sm:col-start-3"
        role="toolbar"
        aria-label="Setup controls"
      >
        {isConnected ? (
          <Badge
            tone="ok"
            size="sm"
            className="status-pill gap-1.5 border-ok/35 bg-ok/10 px-2.5 py-1 text-[0.76rem] font-semibold text-ok"
            data-state="connected"
            aria-live="polite"
          >
            <span className="size-[7px] shrink-0 rounded-full bg-ok" aria-hidden="true" />
            <span>Connected</span>
          </Badge>
        ) : null}
        <IconButton
          variant="secondary"
          size="sm"
          className="size-[34px] rounded-full border-[var(--ae-hairline)] bg-[var(--ae-card-bg)] text-ink-muted shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-xl hover:border-accent/55 hover:text-ink"
          aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
          title="Toggle color theme"
          onClick={toggleTheme}
        >
          {theme === 'dark' ? SUN_ICON : MOON_ICON}
        </IconButton>
      </div>
    </header>
  );
}
