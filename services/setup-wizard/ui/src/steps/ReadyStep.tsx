import { useState, type FormEvent } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import './addon-ready-steps.css';

type ActionState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; message: string }
  | { kind: 'error'; message: string };

const READY_HERO_ICON = (
  <svg width="34" height="34" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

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
    <section className="screen-card screen-card-centered" aria-labelledby="step-ready-heading">
      <div className="screen-hero">
        <div className="hero-badge hero-badge-ok" aria-hidden="true">
          {READY_HERO_ICON}
        </div>
        <h1 id="step-ready-heading" className="screen-title">
          {assistantName} is ready!
        </h1>
        <p className="screen-subtitle">
          Verify your live connection in Discord, enable starter routines, or paste the starter prompt below.
        </p>
      </div>

      <div className="ready-cards-stack">
        <form className="ready-card" onSubmit={(e) => void handleTestTurn(e)}>
          <div className="ready-card-header">
            <strong>Send Test Message to Discord</strong>
            <span className="badge badge-info">Live verification</span>
          </div>
          <p className="ready-card-desc">
            Enqueue a quick hello turn to verify your Discord bot and AI engine end-to-end.
          </p>
          <div className="field">
            <label className="form-label" htmlFor="ready-test-channel">
              Discord Channel ID
            </label>
            <div className="input-action-row">
              <input
                id="ready-test-channel"
                type="text"
                className="form-input"
                value={testChannelId}
                onChange={(e) => setTestChannelId(e.target.value)}
                placeholder="123456789012345678"
                required
              />
              <button
                type="submit"
                className="btn btn-primary btn-sm"
                disabled={testState.kind === 'submitting' || !testChannelId.trim()}
              >
                {testState.kind === 'submitting' ? 'Sending...' : 'Send Test Turn'}
              </button>
            </div>
          </div>
          {testState.kind === 'success' ? (
            <StatusBanner variant="success" message={testState.message} />
          ) : null}
          {testState.kind === 'error' ? (
            <StatusBanner variant="error" message={testState.message} />
          ) : null}
        </form>

        <form className="ready-card" onSubmit={(e) => void handleClusterHeartbeat(e)}>
          <div className="ready-card-header">
            <strong>Cluster Telemetry Heartbeat</strong>
            <span className="badge badge-ok">2h alert</span>
          </div>
          <p className="ready-card-desc">
            Monitor cluster health in the background and alert your system channel on issues.
          </p>
          <div className="grid-2">
            <div className="field">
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
            <div className="field">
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
          </div>
          {hbState.kind === 'success' ? (
            <StatusBanner variant="success" message={hbState.message} />
          ) : null}
          {hbState.kind === 'error' ? (
            <StatusBanner variant="error" message={hbState.message} />
          ) : null}
          <div>
            <button
              type="submit"
              className="btn btn-secondary btn-sm"
              disabled={hbState.kind === 'submitting' || !hbChannelId.trim()}
            >
              {hbState.kind === 'submitting' ? 'Enabling...' : 'Enable Cluster Heartbeat'}
            </button>
          </div>
        </form>

        <form className="ready-card" onSubmit={(e) => void handleMorningBrief(e)}>
          <div className="ready-card-header">
            <strong>Morning Brief Routine</strong>
            <span className="badge badge-ok">Daily brief</span>
          </div>
          <p className="ready-card-desc">
            Schedule a daily morning summary delivered directly to your chosen Discord channel.
          </p>
          <div className="grid-2">
            <div className="field">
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
            <div className="field">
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
          </div>
          {briefState.kind === 'success' ? (
            <StatusBanner variant="success" message={briefState.message} />
          ) : null}
          {briefState.kind === 'error' ? (
            <StatusBanner variant="error" message={briefState.message} />
          ) : null}
          <div>
            <button
              type="submit"
              className="btn btn-secondary btn-sm"
              disabled={briefState.kind === 'submitting' || !briefChannelId.trim()}
            >
              {briefState.kind === 'submitting' ? 'Enabling...' : 'Enable Morning Brief'}
            </button>
          </div>
        </form>
      </div>

      <pre className="prompt-box">{starterPrompt}</pre>
      {copyState === 'error' ? (
        <StatusBanner variant="error" message="Unable to copy to clipboard. Please select and copy the prompt manually." />
      ) : null}

      <div className="ready-actions">
        <button type="button" className="btn btn-primary btn-lg" onClick={() => void handleCopyPrompt()}>
          {copyState === 'copied' ? 'Copied!' : 'Copy Starter Message'}
        </button>
      </div>

      <button type="button" className="text-link-btn" onClick={() => setStep(5)}>
        Connect more apps
      </button>
    </section>
  );
}
