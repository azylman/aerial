import {
  AppHeader,
  Badge,
  BrandMark,
  Button,
  Icon,
  IconBadge,
  Text,
  ThemeToggle,
} from '@aerial/ui';
import { useState } from 'react';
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
  const [failedAvatarUrl, setFailedAvatarUrl] = useState<string | null>(null);
  const showAvatarImg = Boolean(avatarUrl && failedAvatarUrl !== avatarUrl);

  return (
    <AppHeader
      sticky={false}
      maxWidth="full"
      className="mx-auto mb-4 w-full max-w-2xl sm:mb-6"
    >
      <div className="grid w-full grid-cols-[1fr_auto] items-center gap-x-2 gap-y-2.5 py-1 sm:gap-3 sm:py-1.5">
        <div className="flex min-w-0 items-center gap-2.5">
          {showAvatarImg ? (
            <img
              src={avatarUrl ?? undefined}
              alt={`${assistantName} avatar`}
              className="size-8 shrink-0 rounded-full border border-border object-cover"
              onError={() => setFailedAvatarUrl(avatarUrl)}
            />
          ) : (
            <IconBadge size="sm" tone="accent" aria-hidden="true">
              <BrandMark variant="monochrome" size="sm" />
            </IconBadge>
          )}
          {showOverviewReturn ? (
            <Button variant="secondary" size="sm" touchTarget onClick={openHub}>
              <Icon name="arrow-left" size={14} />
              Overview
            </Button>
          ) : (
            <Text as="span" size="base" weight="bold" truncate className="hidden min-w-0 sm:inline">
              {assistantName}
            </Text>
          )}
        </div>

        <div className="flex shrink-0 items-center justify-end gap-2">
          {isConnected ? (
            <Badge
              tone="ok"
              dot
              className="status-pill"
              data-state="connected"
              aria-live="polite"
            >
              Connected
            </Badge>
          ) : null}
          <ThemeToggle />
        </div>

        {activeView === 'step' ? (
          <div className="col-span-full flex w-full min-w-0 flex-col items-center justify-center gap-1.5">
            <nav aria-label="Setup progress" className="max-w-full min-w-0">
              <ol className="m-0 flex list-none flex-wrap items-center justify-center gap-x-2 gap-y-3 p-0 sm:gap-1.5">
                {TOP_NAV_STEPS.map((step, index) => {
                  const done = step.matchSteps.every((id) => completedSteps[id]);
                  const active = step.matchSteps.includes(currentStep);
                  const reachable =
                    active ||
                    done ||
                    canNavigateToStep(step.targetStep, completedSteps, status?.mode, currentStep);
                  return (
                    <li key={step.targetStep} data-step-id={step.targetStep} className="min-w-0">
                      <Button
                        type="button"
                        variant={active ? 'primary' : done ? 'secondary' : 'ghost'}
                        size="sm"
                        touchTarget
                        disabled={!reachable}
                        aria-current={active ? 'step' : undefined}
                        onClick={() => setStep(step.targetStep)}
                      >
                        <span aria-hidden="true" className="inline-flex shrink-0 items-center font-mono tabular-nums">
                          {done && !active ? <Icon name="check" size={12} /> : index + 1}
                        </span>
                        <span>{step.shortLabel}</span>
                        {done && !active ? <span className="sr-only"> (completed)</span> : null}
                        {!done && !active ? <span className="sr-only"> (pending)</span> : null}
                      </Button>
                    </li>
                  );
                })}
              </ol>
            </nav>
            {activeNav ? (
              <Text
                as="span"
                size="xs"
                weight="semibold"
                tone="muted"
                tabular
                className="max-w-full truncate"
              >
                {activeNav.displayIndex} / {TOP_NAV_STEPS.length} · {activeNav.shortLabel}
              </Text>
            ) : null}
          </div>
        ) : null}
      </div>
    </AppHeader>
  );
}
