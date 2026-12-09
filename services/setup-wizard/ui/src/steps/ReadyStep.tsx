import { useState, type FormEvent } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import './addon-ready-steps.css';

type ActionState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; message: string }
  | { kind: 'error'; message: string };

function detectTimezone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'America/Los_Angeles';
}

export default function ReadyStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const assistantName = useWizardStore((s) => s.assistantName);
  const setStep = useWizardStore((s) => s.setStep);

  const [testChannelId, setTestChannelId] = useState('');
  const [testState, setTestState] = useState<ActionState>({ kind: 'idle' });

  const [hbChannelId, setHbChannelId] = useState('');
  const [hbTimezone, setHbTimezone] = useState(detectTimezone);
  const [hbState, setHbState] = useState<ActionState>({ kind: 'idle' });

  const [briefChannelId, setBriefChannelId] = useState('');
  const [briefTimezone, setBriefTimezone] = useState(detectTimezone);
  const [briefState, setBriefState] = useState<ActionState>({ kind: 'idle' });

  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'error'>('idle');

  const starterPrompt = `@${assistantName} Give me a quick cluster health check and list the integrations currently connected.`;

  async function handleTestTurn(e: FormEvent): Promise<void> {
    e.preventDefault();
    const channelId = testChannelId.trim();
    setTestState({ kind: 'submitting' });
    try {
      const res = await apiClient.runTestTurn(channelId);
      setTestState({
        kind: 'success',
        message: res.enqueued
          ? `Test message queued for channel ${res.channel_id} (${res.status}).`
          : `Test turn returned status: ${res.status}.`,
      });
    } catch (err: unknown) {
      setTestState({ kind: 'error', message: (err as Error).message });
    }
  }

  async function handleClusterHeartbeat(e: FormEvent): Promise<void> {
    e.preventDefault();
    const channelId = hbChannelId.trim();
    setHbState({ kind: 'submitting' });
    try {
      const res = await apiClient.provisionClusterHeartbeat(channelId, hbTimezone.trim());
      setHbState({
        kind: 'success',
        message: `Cluster heartbeat status: ${res.cluster_heartbeat_status}.`,
      });
    } catch (err: unknown) {
      setHbState({ kind: 'error', message: (err as Error).message });
    }
  }

  async function handleMorningBrief(e: FormEvent): Promise<void> {
    e.preventDefault();
    const channelId = briefChannelId.trim();
    setBriefState({ kind: 'submitting' });
    try {
      const res = await apiClient.provisionMorningBrief(
        channelId,
        briefTimezone.trim(),
        assistantName,
      );
      setBriefState({
        kind: 'success',
        message: `Morning brief status: ${res.status}.`,
      });
    } catch (err: unknown) {
      setBriefState({ kind: 'error', message: (err as Error).message });
    }
  }

  async function handleCopyPrompt(): Promise<void> {
    try {
      if (!navigator.clipboard?.writeText) {
        throw new Error('Clipboard unavailable');
      }
      await navigator.clipboard.writeText(starterPrompt);
      setCopyState('copied');
    } catch {
      setCopyState('error');
    }
  }

  return (
    <section className="wizard-card" aria-labelledby="step-ready-heading">
      <div>
        <h1 id="step-ready-heading" className="wizard-heading">
          Ready
        </h1>
        <p className="wizard-subtitle">
          {assistantName} is ready — run a live Discord test turn, enable starter routines, or copy a starter prompt to say hello.
        </p>
      </div>

      <div className="ready-actions-grid">
        <form className="action-card" onSubmit={(e) => void handleTestTurn(e)}>
          <h2 className="action-card-title">Send Live Discord Test</h2>
          <p className="action-card-desc">
            Enqueue a quick hello turn to verify your Discord bot and AI engine end-to-end.
          </p>
          <div className="form-field">
            <label className="form-label" htmlFor="ready-test-channel">
              Discord Channel ID
            </label>
            <input
              id="ready-test-channel"
              type="text"
              className="form-input"
              value={testChannelId}
              onChange={(e) => setTestChannelId(e.target.value)}
              placeholder="123456789012345678"
              required
            />
          </div>
          {testState.kind === 'success' ? (
            <StatusBanner variant="success" message={testState.message} />
          ) : null}
          {testState.kind === 'error' ? (
            <StatusBanner variant="error" message={testState.message} />
          ) : null}
          <button
            type="submit"
            className="btn-primary"
            disabled={testState.kind === 'submitting' || !testChannelId.trim()}
          >
            {testState.kind === 'submitting' ? 'Sending...' : 'Send Test Turn'}
          </button>
        </form>

        <form className="action-card" onSubmit={(e) => void handleClusterHeartbeat(e)}>
          <h2 className="action-card-title">Cluster Telemetry Heartbeat</h2>
          <p className="action-card-desc">
            Monitor cluster health in the background and alert your system channel on issues.
          </p>
          <div className="form-field">
            <label className="form-label" htmlFor="ready-hb-channel">
              System Channel ID
            </label>
            <input
              id="ready-hb-channel"
              type="text"
              className="form-input"
              value={hbChannelId}
              onChange={(e) => setHbChannelId(e.target.value)}
              placeholder="123456789012345678"
              required
            />
          </div>
          <div className="form-field">
            <label className="form-label" htmlFor="ready-hb-tz">
              Timezone
            </label>
            <input
              id="ready-hb-tz"
              type="text"
              className="form-input"
              value={hbTimezone}
              onChange={(e) => setHbTimezone(e.target.value)}
            />
          </div>
          {hbState.kind === 'success' ? (
            <StatusBanner variant="success" message={hbState.message} />
          ) : null}
          {hbState.kind === 'error' ? (
            <StatusBanner variant="error" message={hbState.message} />
          ) : null}
          <button
            type="submit"
            className="btn-secondary"
            disabled={hbState.kind === 'submitting' || !hbChannelId.trim()}
          >
            {hbState.kind === 'submitting' ? 'Enabling...' : 'Enable Cluster Heartbeat'}
          </button>
        </form>

        <form className="action-card" onSubmit={(e) => void handleMorningBrief(e)}>
          <h2 className="action-card-title">Morning Brief Routine</h2>
          <p className="action-card-desc">
            Schedule a daily morning summary delivered directly to your chosen Discord channel.
          </p>
          <div className="form-field">
            <label className="form-label" htmlFor="ready-brief-channel">
              Brief Channel ID
            </label>
            <input
              id="ready-brief-channel"
              type="text"
              className="form-input"
              value={briefChannelId}
              onChange={(e) => setBriefChannelId(e.target.value)}
              placeholder="123456789012345678"
              required
            />
          </div>
          <div className="form-field">
            <label className="form-label" htmlFor="ready-brief-tz">
              Timezone
            </label>
            <input
              id="ready-brief-tz"
              type="text"
              className="form-input"
              value={briefTimezone}
              onChange={(e) => setBriefTimezone(e.target.value)}
            />
          </div>
          {briefState.kind === 'success' ? (
            <StatusBanner variant="success" message={briefState.message} />
          ) : null}
          {briefState.kind === 'error' ? (
            <StatusBanner variant="error" message={briefState.message} />
          ) : null}
          <button
            type="submit"
            className="btn-secondary"
            disabled={briefState.kind === 'submitting' || !briefChannelId.trim()}
          >
            {briefState.kind === 'submitting' ? 'Enabling...' : 'Enable Morning Brief'}
          </button>
        </form>

        <div className="action-card">
          <h2 className="action-card-title">Starter Prompt</h2>
          <p className="action-card-desc">
            Copy this prompt into Discord to kick off your first conversation with {assistantName}.
          </p>
          <pre className="prompt-box">{starterPrompt}</pre>
          {copyState === 'error' ? (
            <StatusBanner variant="error" message="Unable to copy to clipboard. Please select and copy the prompt manually." />
          ) : null}
          <div className="btn-row">
            <button type="button" className="btn-secondary" onClick={() => void handleCopyPrompt()}>
              {copyState === 'copied' ? 'Copied!' : 'Copy Starter Prompt'}
            </button>
          </div>
        </div>
      </div>

      <div className="step-footer">
        <button type="button" className="btn-secondary" onClick={() => setStep(5)}>
          Back to Add-ons
        </button>
      </div>
    </section>
  );
}
