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
  const { assistantName, apiClient, setAssistantName, setStep } = useWizardStore(
    useShallow((s) => ({
      assistantName: s.assistantName,
      apiClient: s.apiClient,
      setAssistantName: s.setAssistantName,
      setStep: s.setStep,
    })),
  );

  const [nameInput, setNameInput] = useState(assistantName);
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  const isModified = nameInput.trim() !== assistantName;

  async function handleSaveIdentity(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmed = nameInput.trim();
    if (!trimmed) {
      setFeedback({ variant: 'error', message: 'Please enter an assistant name.' });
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
      setFeedback({
        variant: 'success',
        message: `Saved assistant identity as ${trimmed}.`,
      });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: (err as Error).message });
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
        Give your assistant a name to personalize its identity across Discord and your home cluster.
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

        {feedback ? (
          <StatusBanner
            variant={feedback.variant}
            message={feedback.message}
            onDismiss={() => setFeedback(null)}
          />
        ) : null}

        <div className="screen-footer screen-footer-centered">
          {isModified ? (
            <button type="submit" className="btn btn-secondary" disabled={saving}>
              {saving ? 'Saving…' : 'Save Name'}
            </button>
          ) : null}
          <button
            type="button"
            className="btn btn-primary btn-lg"
            onClick={() => {
              const trimmed = nameInput.trim();
              if (trimmed) {
                setAssistantName(trimmed);
              }
              setStep(2);
            }}
          >
            Get Started →
          </button>
        </div>
      </form>
    </section>
  );
}
