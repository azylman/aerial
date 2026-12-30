import { BrandMark, Button, Card, Combobox, Field } from '@aerial/ui';
import { useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';

const TIMEZONE_OPTIONS: readonly string[] = Intl.supportedValuesOf('timeZone');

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
        className="w-full gap-[1.125rem] rounded-[20px] px-[18px] py-6 text-center sm:rounded-[26px] sm:px-[38px] sm:pt-[50px] sm:pb-[38px]"
      >
        <div
          className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
          aria-hidden="true"
        >
          <BrandMark variant="monochrome" size="lg" />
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
                className="h-auto px-[18px] py-3.5 text-center text-[1.4rem] font-semibold"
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
                    value={timezone || null}
                    onInputValueChange={(next, details) => {
                      if (
                        details.reason === 'input-change' ||
                        details.reason === 'item-press' ||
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
                      className="pr-8"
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
                  onClick={() => setEditingTimezone(false)}
                >
                  Done
                </Button>
              </div>
            ) : (
              <button
                type="button"
                className="inline-flex cursor-pointer appearance-none items-center gap-2 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-inset-fill)] px-3 py-1.5 text-[0.8rem] text-ink shadow-[var(--ae-glass-highlight)] transition-[border-color,background-color] duration-150 ease-out hover:border-accent/55 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none"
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
              size="touch"
              className="px-7"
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
