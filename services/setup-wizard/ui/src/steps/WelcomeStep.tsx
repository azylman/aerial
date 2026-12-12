import { useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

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
    <section className="screen-card screen-card-centered" aria-labelledby="step-welcome-heading">
      <div className="hero-badge hero-badge-accent" aria-hidden="true">
        {AERIAL_HERO_MARK}
      </div>

      <h1 id="step-welcome-heading" className="screen-title">
        Hello. Let&apos;s set up your assistant.
      </h1>
      <p className="screen-subtitle">
        Give your assistant a name to personalize its identity across Discord and your apps.
      </p>

      <form onSubmit={(e) => void handleSaveIdentity(e)}>
        <div className="hero-input-wrap">
          <label htmlFor="assistant-name-input" className="sr-only">
            Assistant Name
          </label>
          <input
            id="assistant-name-input"
            type="text"
            className="hero-input"
            value={nameInput}
            onChange={(e) => setNameInput(e.target.value)}
            placeholder="Aerial"
            autoComplete="off"
          />
          <p className="input-hint">You can rename it anytime later.</p>
        </div>

        <div className="welcome-tz-wrap">
          {editingTimezone ? (
            <div className="welcome-tz-editor">
              <label htmlFor="welcome-timezone-input" className="sr-only">
                Timezone
              </label>
              <input
                id="welcome-timezone-input"
                type="text"
                value={timezone}
                onChange={(e) => setTimezone(e.target.value)}
                placeholder="America/Los_Angeles"
                autoComplete="off"
              />
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => setEditingTimezone(false)}
              >
                Done
              </button>
            </div>
          ) : (
            <button
              type="button"
              className="welcome-tz-pill"
              onClick={() => setEditingTimezone(true)}
            >
              <span className="welcome-tz-label">Timezone</span>
              <span className="welcome-tz-value">{timezone}</span>
              <span className="welcome-tz-edit">Edit</span>
            </button>
          )}
        </div>

        {feedback ? (
          <StatusBanner
            variant={feedback.variant}
            message={feedback.message}
            onDismiss={() => setFeedback(null)}
          />
        ) : null}

        <div className="screen-footer screen-footer-centered">
          <button type="submit" className="btn btn-primary btn-lg" disabled={saving}>
            {saving ? 'Saving…' : 'Get Started →'}
          </button>
        </div>
      </form>
    </section>
  );
}
