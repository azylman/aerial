import { BrandMark, Button, Card, Combobox, Field, Heading, Icon, IconBadge, Text } from '@aerial/ui';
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
      <Card className="w-full text-center">
        <IconBadge size="md" tone="accent" className="mx-auto mb-4 flex" aria-hidden="true">
          <BrandMark variant="monochrome" size="lg" />
        </IconBadge>

        <Heading level={1} id="step-welcome-heading" className="mb-3">
          Hello. Let&apos;s set up your assistant.
        </Heading>
        <Text size="base" tone="muted" className="mx-auto max-w-lg">
          Give your assistant a name to personalize its identity across Discord and your apps.
        </Text>

        <form onSubmit={(e) => void handleSaveIdentity(e)}>
          <div className="mx-auto mt-6 mb-3.5 w-full max-w-sm">
            <Field.Root className="gap-0">
              <Field.Label htmlFor="assistant-name-input" className="sr-only">
                Assistant Name
              </Field.Label>
              <Field.Control
                id="assistant-name-input"
                type="text"
                value={nameInput}
                onChange={(e) => setNameInput(e.target.value)}
                placeholder="Aerial"
                autoComplete="off"
              />
              <Field.Description className="mt-2">
                You can rename it anytime later.
              </Field.Description>
            </Field.Root>
          </div>

          <div className="mt-3 flex justify-center">
            {editingTimezone ? (
              <div className="inline-flex max-w-full flex-wrap items-center justify-center gap-2">
                <div className="relative flex w-56 max-w-full min-w-0 items-center">
                  <Field.Root className="gap-0">
                    <Field.Label htmlFor="welcome-timezone-input" className="sr-only">
                      Timezone
                    </Field.Label>
                  </Field.Root>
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
                      placeholder="America/Los_Angeles"
                      autoComplete="off"
                    />
                    <div className="absolute right-0.5">
                      <Combobox.Trigger
                        aria-label="Toggle timezone list"
                        render={<Button iconOnly variant="ghost" size="sm" touchTarget aria-label="Toggle timezone list" />}
                      >
                        <Icon name="chevron-down" size={16} />
                      </Combobox.Trigger>
                    </div>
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
                  touchTarget
                  onClick={() => setEditingTimezone(false)}
                >
                  Done
                </Button>
              </div>
            ) : (
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                className="max-w-full"
                onClick={() => setEditingTimezone(true)}
              >
                <Text as="span" size="xs" weight="medium" tone="muted" className="shrink-0">Timezone</Text>
                <Text as="span" size="xs" weight="semibold" truncate className="min-w-0">{timezone}</Text>
                <Text as="span" size="xs" weight="semibold" tone="accent" className="shrink-0">Edit</Text>
              </Button>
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
              size="md" touchTarget
              disabled={saving}
            >
              {saving ? (
                'Saving…'
              ) : (
                <>
                  Get Started
                  <Icon name="arrow-right" size={14} />
                </>
              )}
            </Button>
          </div>
        </form>
      </Card>
    </section>
  );
}
