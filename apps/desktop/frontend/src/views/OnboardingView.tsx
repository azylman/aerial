import { Banner, BrandMark, Button, Card, Heading, Icon, IconBadge, Text } from '@aerial/ui';
import { ProgressBanner } from '../components/ProgressBanner';
import { useDesktopStore } from '../store/desktopStore';

const ONBOARDING_LOGO = <BrandMark size="lg" />;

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
  const checklistSteps = [
    { id: 'runtime', label: 'Download & start local runtime', status: step1State },
    { id: 'configure', label: 'Configure Aerial in browser', status: step2State },
  ] as const;

  return (
    <main className="relative flex min-h-dvh items-center justify-center overscroll-contain px-6 pt-14 pb-6">
      <div
        className="safe-pt fixed inset-x-0 top-0 z-[var(--ae-z-header)] min-h-14 [-webkit-app-region:drag] [--wails-draggable:drag]"
        aria-hidden="true"
      />
      <div className="flex w-full min-w-0 max-w-[400px] flex-col items-center gap-3 text-center">
        <div className="flex items-center justify-center">{ONBOARDING_LOGO}</div>
        <Heading level={1} size="xl">
          {isRunning ? 'Aerial is Ready' : 'Welcome to Aerial'}
        </Heading>
        <Text size="sm" tone="muted" className="max-w-[340px]">
          {isRunning
            ? 'Finish setting up your personal assistant in your browser.'
            : isBusy
              ? 'Downloading and preparing Aerial on your Mac. This only happens once.'
              : 'Aerial runs privately on your Mac. Initial setup downloads the runtime once (~2–5 minutes).'}
        </Text>

        <Card className="w-full text-left">
          <nav aria-label="Setup checklist" className="min-w-0">
            <ol className="m-0 flex list-none flex-col gap-2.5 p-0">
              {checklistSteps.map((step, index) => {
                const isDone = step.status === 'done';
                const isActive = step.status === 'active';
                return (
                  <li key={step.id} data-step-id={step.id} data-status={step.status}>
                    <div
                      aria-current={isActive ? 'step' : undefined}
                      className="flex min-w-0 items-center gap-2.5"
                    >
                      <IconBadge
                        tone={isDone ? 'ok' : isActive ? 'accent' : 'neutral'}
                        size="sm"
                        aria-hidden="true"
                      >
                        {isDone ? (
                          <Icon name="check" size={12} />
                        ) : (
                          <Text
                            as="span"
                            size="xs"
                            weight="semibold"
                            tone={isActive ? 'accent' : 'muted'}
                            mono
                            tabular
                          >
                            {index + 1}
                          </Text>
                        )}
                      </IconBadge>
                      <Text
                        as="span"
                        size="sm"
                        weight={isActive ? 'semibold' : 'normal'}
                        tone={isActive ? 'default' : 'muted'}
                        className="min-w-0 break-words"
                      >
                        {step.label}
                        {isDone ? (
                          <span className="sr-only"> (completed)</span>
                        ) : !isActive ? (
                          <span className="sr-only"> (pending)</span>
                        ) : null}
                      </Text>
                    </div>
                  </li>
                );
              })}
            </ol>
          </nav>
        </Card>

        {errorMessage ? (
          <Banner
            tone="danger"
            dismissLabel="Dismiss error"
            onDismiss={() => useDesktopStore.getState().setErrorMessage(null)}
            className="text-left"
          >
            <Text as="span" size="sm" className="break-words">
              {errorMessage}
            </Text>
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
                className="min-w-[200px] max-w-full"
                onClick={onOpenSetupWizard}
              >
                Open Setup in Browser
              </Button>
              <Text size="xs" tone="muted">
                Aerial stays accessible anytime from your menu bar.
              </Text>
            </>
          ) : (
            <Button
              variant="primary"
              size="md"
              className="min-w-[200px] max-w-full"
              disabled={isBusy}
              onClick={onInstall}
            >
              {isBusy ? 'Setting Up Aerial…' : 'Get Started'}
            </Button>
          )}
        </div>
      </div>
    </main>
  );
}
