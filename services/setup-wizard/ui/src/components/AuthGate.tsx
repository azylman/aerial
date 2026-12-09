import { useState, type FormEvent } from 'react';
import { StatusBanner } from './StatusBanner';

export interface AuthGateProps {
  message?: string | undefined;
  onSubmitToken: (token: string) => Promise<void>;
}

export function AuthGate({ message, onSubmitToken }: AuthGateProps) {
  const [token, setToken] = useState('');
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmed = token.trim();
    if (!trimmed || submitting) return;
    setSubmitting(true);
    try {
      await onSubmitToken(trimmed);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <section className="wizard-card" aria-labelledby="auth-gate-title">
      <h1 id="auth-gate-title" className="wizard-heading">
        Enter Setup Token
      </h1>
      <p className="wizard-subtitle">
        This setup console is protected by a one-time token. Paste the token from your cluster logs to continue.
      </p>
      {message ? <StatusBanner variant="error" message={message} /> : null}
      <form onSubmit={handleSubmit} className="form-field">
        <label htmlFor="setup-token-input" className="form-label">
          Setup token
        </label>
        <input
          id="setup-token-input"
          type="password"
          className="form-input"
          autoComplete="off"
          placeholder="Paste setup token"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          disabled={submitting}
          required
        />
        <div className="btn-row">
          <button
            type="submit"
            className="btn-primary"
            disabled={submitting || token.trim() === ''}
          >
            {submitting ? 'Verifying…' : 'Unlock Setup'}
          </button>
        </div>
      </form>
    </section>
  );
}
