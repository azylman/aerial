import { useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

export default function WelcomeStep() {
  const { assistantName, status, apiClient, setAssistantName, setStep } = useWizardStore(
    useShallow((s) => ({
      assistantName: s.assistantName,
      status: s.status,
      apiClient: s.apiClient,
      setAssistantName: s.setAssistantName,
      setStep: s.setStep,
    })),
  );

  const [nameInput, setNameInput] = useState(assistantName);
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  const cluster = status?.cluster;
  const clusterHealthy =
    cluster !== undefined &&
    cluster.pods_total !== undefined &&
    cluster.pods_total > 0 &&
    cluster.pods_ready !== undefined &&
    cluster.pods_ready >= cluster.pods_total;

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
    <section className="wizard-card" aria-labelledby="step-welcome-heading">
      <h1 id="step-welcome-heading" className="wizard-heading">
        Welcome
      </h1>
      <p className="wizard-subtitle">
        Name your assistant and confirm your cluster is ready before connecting integrations.
      </p>

      {cluster !== undefined ? (
        <div className="step-panel">
          <div className="step-panel-header">
            <h2 className="step-panel-title">Cluster Health</h2>
            <span className="step-badge" data-state={clusterHealthy ? 'ok' : 'warn'}>
              {clusterHealthy ? 'All services ready' : 'Services starting'}
            </span>
          </div>
          <p className="step-help">
            {cluster.namespace
              ? `Running in namespace ${cluster.namespace}.`
              : 'Cluster connection verified.'}
          </p>
        </div>
      ) : null}

      <form className="step-section" onSubmit={(e) => void handleSaveIdentity(e)}>
        <div className="form-field">
          <label htmlFor="assistant-name-input" className="form-label">
            Assistant Name
          </label>
          <input
            id="assistant-name-input"
            type="text"
            className="form-input"
            value={nameInput}
            onChange={(e) => setNameInput(e.target.value)}
            placeholder="Aerial"
            autoComplete="off"
          />
          <p className="step-help">
            This name is used in your assistant identity rule and Discord branding.
          </p>
        </div>

        {feedback ? (
          <StatusBanner
            variant={feedback.variant}
            message={feedback.message}
            onDismiss={() => setFeedback(null)}
          />
        ) : null}

        <div className="step-nav-footer">
          <button type="submit" className="btn-secondary" disabled={saving}>
            {saving ? 'Saving…' : 'Save Name'}
          </button>
          <button type="button" className="btn-primary" onClick={() => setStep(2)}>
            Get Started →
          </button>
        </div>
      </form>
    </section>
  );
}
