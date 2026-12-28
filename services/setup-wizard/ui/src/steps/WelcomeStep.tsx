import { Button, Card, Combobox, Field } from '@aerial/ui';
import { useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';

const TIMEZONE_OPTIONS: readonly string[] = Intl.supportedValuesOf('timeZone');

const AERIAL_HERO_MARK = (
  <svg width="36" height="27" viewBox="0 0 128 96" fill="currentColor" aria-hidden="true">
    <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
    <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
    <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
    <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
  </svg>
);

export default function WelcomeStep() {
  const { assistantName, timezone, apiClient, setAssistantName, setTimezone, setStep } = useWizardStore(
    useShallow((s) => ({
      assistantName: s.assistantName,
      timezone: s.timezone,
      apiClient: s.apiClient,
      setAssistantName: s.setAssistantName,
      setTimezone: s.setTimezone,
      setStep: s.setStep,
    })),
  );

  const [nameInput, setNameInput] = useState(assistantName);
  const [editingTimezone, setEditingTimezone] = useState(false);
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  async function handleSaveIdentity(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmed = nameInput.trim();
    if (!trimmed) {
      setFeedback({ variant: 'error', message: 'Please enter an assistant name.' });
      return;
    }

    const step1Done = Boolean(useWizardStore.getState().completedSteps[1]);
    if (trimmed === assistantName && step1Done) {
      setStep(2);
      return;
    }

    setSaving(true);
    setFeedback(null);
    try {
      await apiClient.saveIdentity({ assistant_name: trimmed });
      setAssistantName(trimmed);
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 1: true },
      }));
      setStep(2);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : 'Failed to save assistant name.';
      setFeedback({ variant: 'error', message });
    } finally {
      setSaving(false);
    }
  }

  return (
    <section aria-labelledby="step-welcome-heading">
      <Card
        variant="glass"
        className="w-full gap-[1.125rem] rounded-[20px] px-[18px] py-6 text-center sm:rounded-[26px] sm:px-[38px] sm:pt-[50px] sm:pb-[38px]"
      >
        <div
          className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
          aria-hidden="true"
        >
          {AERIAL_HERO_MARK}
        </div>

        <h1
          id="step-welcome-heading"
          className="m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]"
        >
          Hello. Let&apos;s set up your assistant.
        </h1>
        <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
          Give your assistant a name to personalize its identity across Discord and your apps.
        </p>

        <form onSubmit={(e) => void handleSaveIdentity(e)}>
          <div className="mx-auto mt-6 mb-3.5 w-full max-w-[340px]">
            <Field.Root className="gap-0">
              <Field.Label htmlFor="assistant-name-input" className="sr-only">
                Assistant Name
              </Field.Label>
              <Field.Control
                id="assistant-name-input"
                type="text"
                className="h-auto rounded-[14px] border-[var(--ae-hairline)] bg-surface-elevated px-[18px] py-3.5 text-center text-[1.4rem] font-semibold text-ink focus-visible:border-accent focus-visible:ring-accent/45"
                value={nameInput}
                onChange={(e) => setNameInput(e.target.value)}
                placeholder="Aerial"
                autoComplete="off"
              />
            </Field.Root>
            <p className="mt-2 mb-0 text-[0.82rem] text-[var(--ae-subtle-ink)]">
              You can rename it anytime later.
            </p>
          </div>

          <div className="mt-3 flex justify-center">
            {editingTimezone ? (
              <div className="inline-flex max-w-full items-center gap-2">
                <div className="relative flex w-[220px] max-w-full min-w-0 items-center">
                  <label htmlFor="welcome-timezone-input" className="sr-only">
                    Timezone
                  </label>
                  <Combobox.Root
                    items={TIMEZONE_OPTIONS}
                    inputValue={timezone}
                    value={TIMEZONE_OPTIONS.includes(timezone) ? timezone : null}
                    onInputValueChange={(next, details) => {
                      if (
                        details.reason === 'input-change' ||
                        details.reason === 'item-press' ||
                        details.reason === 'input-clear' ||
                        details.reason === 'clear-press'
                      ) {
                        setTimezone(next);
                      }
                    }}
                    onValueChange={(next) => {
                      if (typeof next === 'string') {
                        setTimezone(next);
                      }
                    }}
                  >
                    <Combobox.Input
                      id="welcome-timezone-input"
                      className="h-9 w-full border-[var(--ae-hairline)] bg-surface-elevated pr-8 text-ink"
                      placeholder="America/Los_Angeles"
                      autoComplete="off"
                    />
                    <Combobox.Trigger className="absolute right-0.5" />
                    <Combobox.Portal>
                      <Combobox.Positioner>
                        <Combobox.Popup>
                          <Combobox.Empty>No matching timezones</Combobox.Empty>
                          <Combobox.List>
                            {(tz: string) => (
                              <Combobox.Item key={tz} value={tz}>
                                {tz}
                              </Combobox.Item>
                            )}
                          </Combobox.List>
                        </Combobox.Popup>
                      </Combobox.Positioner>
                    </Combobox.Portal>
                  </Combobox.Root>
                </div>
                <Button
                  variant="secondary"
                  size="sm"
                  className="rounded-full"
                  onClick={() => setEditingTimezone(false)}
                >
                  Done
                </Button>
              </div>
            ) : (
              <button
                type="button"
                className="inline-flex cursor-pointer appearance-none items-center gap-2 rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3 py-1.5 text-[0.8rem] text-ink shadow-[var(--ae-card-highlight)] transition-[border-color,background-color] duration-150 ease-out hover:border-accent/55 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none"
                onClick={() => setEditingTimezone(true)}
              >
                <span className="font-medium text-[var(--ae-subtle-ink)]">Timezone</span>
                <span className="font-semibold">{timezone}</span>
                <span className="font-semibold text-accent">Edit</span>
              </button>
            )}
          </div>

          {feedback ? (
            <div className="mt-4">
              <StatusBanner
                variant={feedback.variant}
                message={feedback.message}
                onDismiss={() => setFeedback(null)}
              />
            </div>
          ) : null}

          <div className="mt-3 flex flex-wrap items-center justify-center gap-2.5 pt-1.5">
            <Button
              type="submit"
              variant="primary"
              className="h-auto rounded-full px-7 py-[13px] text-[0.96rem] font-semibold shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]"
              disabled={saving}
            >
              {saving ? 'Saving…' : 'Get Started →'}
            </Button>
          </div>
        </form>
      </Card>
    </section>
  );
}
