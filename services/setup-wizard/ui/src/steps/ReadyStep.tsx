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
  const status = useWizardStore((s) => s.status);
  const apiClient = useWizardStore((s) => s.apiClient);
  const assistantName = useWizardStore((s) => s.assistantName);
  const timezone = useWizardStore((s) => s.timezone);
  const discordChannelId = useWizardStore((s) => s.discordChannelId);
  const discordChannelName = useWizardStore((s) => s.discordChannelName);
  const setStep = useWizardStore((s) => s.setStep);

  const [testState, setTestState] = useState<ActionState>({ kind: 'idle' });

  const [enableHeartbeat, setEnableHeartbeat] = useState(true);
  const [enableMorningBrief, setEnableMorningBrief] = useState(true);
  const [routinesState, setRoutinesState] = useState<ActionState>({ kind: 'idle' });

  const targetChannel = discordChannelId.trim();
  const normalizedChannelName = discordChannelName.trim().replace(/^#+/, '');
  const channelLabel = normalizedChannelName ? `#${normalizedChannelName}` : '';

  async function handleTestTurn(e: FormEvent): Promise<void> {
    e.preventDefault();
    setTestState({ kind: 'submitting' });
    try {
      const res = await apiClient.runTestTurn(targetChannel);
      setTestState({
        kind: 'success',
        message: res.enqueued
          ? `Onboarding chat started in ${channelLabel || `channel ${res.channel_id}`} (${res.status}).`
          : `Onboarding chat returned status: ${res.status}.`,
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

  const isClusterReady = Boolean(
    status?.cluster?.pods_total &&
      status.cluster.pods_total > 0 &&
      (status.cluster.pods_ready ?? 0) >= status.cluster.pods_total,
  );
  const isFirstBootPending = status?.mode === 'first_boot' && !isClusterReady;
  const hasGitRepo = Boolean(status?.mode_info?.has_git_repository);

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
          {isFirstBootPending ? `${assistantName} setup saved` : `${assistantName} is ready!`}
        </h1>
        <p className="screen-subtitle">
          {isFirstBootPending
            ? 'Finish linking your config repository or wait for core cluster services to finish starting before launching onboarding chat and routines.'
            : 'Start an onboarding chat in Discord or enable starter routines below.'}
        </p>
      </div>

      {isFirstBootPending ? (
        <div className="ready-pending-banner">
          <StatusBanner
            variant="info"
            message={
              hasGitRepo
                ? 'Core cluster services are still starting up. Onboarding chat and routines will activate once services are ready.'
                : 'Your config repository is not linked yet. Link it in Step 3 so core cluster services can start.'
            }
          />
          {!hasGitRepo ? (
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setStep(3)}>
              Link Config Repo in Step 3
            </button>
          ) : null}
        </div>
      ) : null}

      <div className="ready-cards-stack">
        <form className="ready-card" onSubmit={(e) => void handleTestTurn(e)}>
          <div className="ready-card-header">
            <strong>Start Onboarding Chat in Discord</strong>
            <span className="badge badge-info">Onboarding</span>
          </div>
          <p className="ready-card-desc">
            {targetChannel
              ? `${assistantName} will introduce itself in ${channelLabel || 'your default Discord channel'}, walk through routines and apps, and personalize its tone.`
              : 'Set a Default Discord Channel ID in Step 2 to start your onboarding chat or enable starter routines.'}
          </p>
          <div className="ready-channel-row">
            {targetChannel ? (
              <>
                <span className="ready-channel-meta">
                  Channel{' '}
                  {channelLabel ? (
                    <strong className="inline-channel-name" title={targetChannel}>
                      {channelLabel}
                    </strong>
                  ) : (
                    <code className="inline-channel-id">{targetChannel}</code>
                  )}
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
                  {testState.kind === 'submitting' ? 'Starting...' : 'Start Onboarding Chat'}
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
            Toggle the background routines you want delivered to{' '}
            {channelLabel || 'your default Discord channel'}.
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

      <button type="button" className="text-link-btn" onClick={() => setStep(6)}>
        Connect more apps
      </button>
    </section>
  );
}
