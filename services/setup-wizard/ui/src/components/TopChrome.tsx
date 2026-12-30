import {
  Badge,
  BrandMark,
  Button,
  StatusDot,
  Stepper,
  ThemeToggle,
  type StepperItem,
} from '@aerial/ui';
import { useShallow } from 'zustand/react/shallow';
import { canNavigateToStep, TOP_NAV_STEPS, useWizardStore } from '../store/wizardStore';

export function TopChrome() {
  const {
    assistantName,
    avatarUrl,
    activeView,
    currentStep,
    completedSteps,
    status,
    setStep,
    openHub,
  } = useWizardStore(
    useShallow((s) => ({
      assistantName: s.assistantName,
      avatarUrl: s.avatarUrl,
      activeView: s.activeView,
      currentStep: s.currentStep,
      completedSteps: s.completedSteps,
      status: s.status,
      setStep: s.setStep,
      openHub: s.openHub,
    })),
  );

  const isConnected = status?.mode === 'day2';
  const showOverviewReturn = isConnected && activeView === 'step';
  const activeNav = TOP_NAV_STEPS.find((s) => s.matchSteps.includes(currentStep));
  const stepperItems: StepperItem[] = TOP_NAV_STEPS.map((step) => {
    const done = step.matchSteps.every((id) => completedSteps[id]);
    const active = step.matchSteps.includes(currentStep);
    const reachable =
      active ||
      done ||
      canNavigateToStep(step.targetStep, completedSteps, status?.mode, currentStep);
    return {
      id: String(step.targetStep),
      label: step.shortLabel,
      status: active ? 'active' : done ? 'done' : 'pending',
      reachable,
    };
  });

  return (
    <header className="top-chrome mx-auto mb-[18px] grid w-full max-w-[680px] grid-cols-[1fr_auto] items-center gap-x-2 gap-y-2.5 bg-transparent px-0 py-1 sm:mb-6 sm:gap-3 sm:px-0 sm:py-1.5">
      <div className="chrome-brand flex min-w-0 items-center gap-2.5">
        <div className="grid size-[30px] shrink-0 place-items-center overflow-hidden rounded-[9px] bg-transparent text-accent">
          {avatarUrl ? (
            <img
              src={avatarUrl}
              alt={`${assistantName} avatar`}
              className="block size-full rounded-[inherit] object-cover"
            />
          ) : (
            <BrandMark variant="monochrome" size="sm" />
          )}
        </div>
        {showOverviewReturn ? (
          <Button variant="secondary" size="sm" onClick={openHub}>
            ← Overview
          </Button>
        ) : (
          <span className="hidden min-w-0 truncate text-[0.95rem] font-bold tracking-[-0.01em] text-ink sm:inline">
            {assistantName}
          </span>
        )}
      </div>

      <div className="chrome-right flex shrink-0 items-center justify-end gap-2">
        {isConnected ? (
          <Badge
            tone="ok"
            size="sm"
            className="status-pill"
            data-state="connected"
            aria-live="polite"
          >
            <StatusDot tone="ok" size="xs" />
            <span>Connected</span>
          </Badge>
        ) : null}
        <ThemeToggle variant="icon" size="sm" />
      </div>

      {activeView === 'step' ? (
        <div className="chrome-progress col-span-full flex w-full min-w-0 flex-col items-center justify-center gap-1.5">
          <Stepper
            variant="pills"
            orientation="horizontal"
            aria-label="Setup progress"
            className="w-full [&>ol]:justify-center [&>ol]:gap-1.5"
            steps={stepperItems}
            onStepSelect={(stepId) => {
              const target = TOP_NAV_STEPS.find((s) => String(s.targetStep) === stepId);
              if (target) {
                setStep(target.targetStep);
              }
            }}
          />
          {activeNav ? (
            <span className="whitespace-nowrap text-[0.72rem] font-semibold text-ink-muted tabular-nums sm:text-[0.76rem]">
              {activeNav.displayIndex} / {TOP_NAV_STEPS.length} · {activeNav.shortLabel}
            </span>
          ) : null}
        </div>
      ) : null}
    </header>
  );
}
