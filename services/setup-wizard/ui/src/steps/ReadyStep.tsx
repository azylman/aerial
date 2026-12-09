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

export default function ReadyStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const assistantName = useWizardStore((s) => s.assistantName);
  const timezone = useWizardStore((s) => s.timezone);
  const discordChannelId = useWizardStore((s) => s.discordChannelId);
  const setStep = useWizardStore((s) => s.setStep);

  const [testState, setTestState] = useState<ActionState>({ kind: 'idle' });

  const [enableHeartbeat, setEnableHeartbeat] = useState(true);
  const [enableMorningBrief, setEnableMorningBrief] = useState(true);
  const [routinesState, setRoutinesState] = useState<ActionState>({ kind: 'idle' });

  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'error'>('idle');

  const botMentionName = status?.discord_bot?.username?.trim() || assistantName;
  const starterPrompt = `Hey @${botMentionName}! I just finished setting you up. Walk me through what you can help with, ask me a few quick questions to personalize your personality, suggest 2–3 easy daily routines to set up right now, and see what extra apps or tools we should connect.`;

  const targetChannel = discordChannelId.trim();

  async function handleTestTurn(e: FormEvent): Promise<void> {
    e.preventDefault();
    setTestState({ kind: 'submitting' });
    try {
      const res = await apiClient.runTestTurn(targetChannel);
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

  async function handleEnableRoutines(e: FormEvent): Promise<void> {
    e.preventDefault();
    const tz = timezone.trim() || 'America/Los_Angeles';
    setRoutinesState({ kind: 'submitting' });

    const tasks: Array<Promise<{ ok: true; text: string } | { ok: false; text: string }>> = [];
    if (enableHeartbeat) {
      tasks.push(
        apiClient.provisionClusterHeartbeat(targetChannel, tz).then(
          (res) => ({ ok: true as const, text: `System health alerts: ${res.cluster_heartbeat_status}` }),
          (err: unknown) => ({ ok: false as const, text: `System health alerts failed: ${(err as Error).message}` }),
        ),
      );
    }
    if (enableMorningBrief) {
      tasks.push(
        apiClient.provisionMorningBrief(targetChannel, tz, assistantName).then(
          (res) => ({ ok: true as const, text: `Morning brief: ${res.status}` }),
          (err: unknown) => ({ ok: false as const, text: `Morning brief failed: ${(err as Error).message}` }),
        ),
      );
    }

    const results = await Promise.all(tasks);
    const hasError = results.some((r) => !r.ok);
    const message = `${results.map((r) => r.text).join(' · ')}.`;
    setRoutinesState(hasError ? { kind: 'error', message } : { kind: 'success', message });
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

  const canEnableRoutines =
    routinesState.kind !== 'submitting' &&
    Boolean(targetChannel) &&
    (enableHeartbeat || enableMorningBrief);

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
            {targetChannel
              ? 'Send a quick hello turn to your default Discord channel to confirm everything is wired up.'
              : 'Set a Default Discord Channel ID in Step 2 to send a test turn or enable starter routines.'}
          </p>
          <div className="ready-channel-row">
            {targetChannel ? (
              <>
                <span className="ready-channel-meta">
                  Channel <code className="inline-channel-id">{targetChannel}</code>
                  {' · '}
                  <button type="button" className="text-link-btn" onClick={() => setStep(2)}>
                    Change
                  </button>
                </span>
                <button
                  type="submit"
                  className="btn btn-primary btn-sm"
                  disabled={testState.kind === 'submitting'}
                >
                  {testState.kind === 'submitting' ? 'Sending...' : 'Send Test Turn'}
                </button>
              </>
            ) : (
              <button type="button" className="btn btn-secondary btn-sm" onClick={() => setStep(2)}>
                Set Channel ID in Step 2
              </button>
            )}
          </div>
          {testState.kind === 'success' ? (
            <StatusBanner variant="success" message={testState.message} />
          ) : null}
          {testState.kind === 'error' ? (
            <StatusBanner variant="error" message={testState.message} />
          ) : null}
        </form>

        <form className="ready-card" onSubmit={(e) => void handleEnableRoutines(e)}>
          <div className="ready-card-header">
            <strong>Starter Routines</strong>
            <span className="badge badge-ok">Uses your timezone</span>
          </div>
          <p className="ready-card-desc">
            Toggle the background routines you want delivered to your default Discord channel.
          </p>
          <div className="switch-group">
            <label className="switch-row">
              <span className="switch-copy">
                <span className="switch-label">System Health Alerts</span>
                <span className="switch-desc">
                  Checks every 2 hours for firing alerts or service errors — stays silent when healthy.
                </span>
              </span>
              <span className="switch">
                <input
                  type="checkbox"
                  checked={enableHeartbeat}
                  onChange={(e) => setEnableHeartbeat(e.target.checked)}
                />
                <span className="switch-track" aria-hidden="true" />
              </span>
            </label>
            <label className="switch-row">
              <span className="switch-copy">
                <span className="switch-label">Morning Brief (daily at 8:00 AM)</span>
                <span className="switch-desc">
                  Daily summary of today&apos;s calendar, priority unread emails, and open reminders or tasks.
                </span>
              </span>
              <span className="switch">
                <input
                  type="checkbox"
                  checked={enableMorningBrief}
                  onChange={(e) => setEnableMorningBrief(e.target.checked)}
                />
                <span className="switch-track" aria-hidden="true" />
              </span>
            </label>
          </div>
          {routinesState.kind === 'success' ? (
            <StatusBanner variant="success" message={routinesState.message} />
          ) : null}
          {routinesState.kind === 'error' ? (
            <StatusBanner variant="error" message={routinesState.message} />
          ) : null}
          <div>
            <button type="submit" className="btn btn-secondary btn-sm" disabled={!canEnableRoutines}>
              {routinesState.kind === 'submitting' ? 'Enabling...' : 'Enable Selected Routines'}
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

      <button type="button" className="text-link-btn" onClick={() => setStep(6)}>
        Connect more apps
      </button>
    </section>
  );
}
