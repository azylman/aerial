import { useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { DiscordBotIdentity } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

export default function DiscordStep() {
  const { status, assistantName, apiClient, setAvatarUrl, setAssistantName, setStep } =
    useWizardStore(
      useShallow((s) => ({
        status: s.status,
        assistantName: s.assistantName,
        apiClient: s.apiClient,
        setAvatarUrl: s.setAvatarUrl,
        setAssistantName: s.setAssistantName,
        setStep: s.setStep,
      })),
    );

  const [tokenInput, setTokenInput] = useState('');
  const [verifying, setVerifying] = useState(false);
  const [verifiedBot, setVerifiedBot] = useState<DiscordBotIdentity | null>(null);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  const activeBot = verifiedBot ?? status?.discord_bot ?? null;
  const isConfigured = Boolean(status?.configured_keys?.['DISCORD_BOT_TOKEN'] || activeBot);

  async function handleVerify(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmed = tokenInput.trim();
    if (!trimmed) {
      setFeedback({ variant: 'error', message: 'Please paste your Discord bot token.' });
      return;
    }

    setVerifying(true);
    setFeedback(null);
    try {
      const bot = await apiClient.verifyDiscord(trimmed);
      setVerifiedBot(bot);
      setTokenInput('');
      if (bot.avatar_url) {
        setAvatarUrl(bot.avatar_url);
      }
      if (bot.suggested_name && assistantName === 'Aerial') {
        setAssistantName(bot.suggested_name);
      }
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 2: true },
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          discord_bot: bot,
          configured_keys: {
            ...prev.status?.configured_keys,
            DISCORD_BOT_TOKEN: true,
          },
        },
      }));
      setFeedback({
        variant: 'success',
        message: `Verified Discord bot @${bot.username}.`,
      });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: (err as Error).message });
    } finally {
      setVerifying(false);
    }
  }

  return (
    <section className="wizard-card" aria-labelledby="step-discord-heading">
      <h1 id="step-discord-heading" className="wizard-heading">
        Discord Bot
      </h1>
      <p className="wizard-subtitle">
        Connect your Discord bot token so your assistant can receive and reply to messages.
      </p>

      {activeBot ? (
        <div className="step-panel">
          <div className="step-panel-header">
            <h2 className="step-panel-title">Connected Bot</h2>
            <span className="step-badge" data-state="ok">
              Configured
            </span>
          </div>
          <div className="bot-card">
            {activeBot.avatar_url ? (
              <img
                src={activeBot.avatar_url}
                alt={`${activeBot.username} avatar`}
                className="bot-avatar"
                width={48}
                height={48}
              />
            ) : null}
            <div className="bot-meta">
              <span className="bot-name">{activeBot.global_name || activeBot.username}</span>
              <span className="bot-handle">@{activeBot.username}</span>
            </div>
            {activeBot.message_content_intent !== undefined ? (
              <span
                className="step-badge"
                data-state={activeBot.message_content_intent ? 'ok' : 'warn'}
              >
                {activeBot.message_content_intent
                  ? 'Message Content Intent enabled'
                  : 'Message Content Intent disabled'}
              </span>
            ) : null}
          </div>
          {activeBot.invite_url ? (
            <div>
              <a
                href={activeBot.invite_url}
                target="_blank"
                rel="noopener noreferrer"
                className="step-link"
              >
                Invite Bot to Server
              </a>
            </div>
          ) : null}
        </div>
      ) : isConfigured ? (
        <StatusBanner
          variant="info"
          message="A Discord bot token is already stored. Paste a new token below to replace it."
        />
      ) : null}

      <form className="step-section" onSubmit={(e) => void handleVerify(e)}>
        <div className="form-field">
          <label htmlFor="discord-token-input" className="form-label">
            Discord Bot Token
          </label>
          <input
            id="discord-token-input"
            type="password"
            className="form-input"
            value={tokenInput}
            onChange={(e) => setTokenInput(e.target.value)}
            placeholder="Paste write-only bot token"
            autoComplete="off"
          />
          <p className="step-help">
            Tokens are write-only and never displayed again after verification.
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
          <div className="btn-row">
            <button type="button" className="btn-secondary" onClick={() => setStep(1)}>
              ← Back
            </button>
            <button type="submit" className="btn-secondary" disabled={verifying}>
              {verifying ? 'Verifying…' : 'Verify Token'}
            </button>
          </div>
          <button type="button" className="btn-primary" onClick={() => setStep(3)}>
            Continue →
          </button>
        </div>
      </form>
    </section>
  );
}
