import { useEffect, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { CLILoginSession, EngineAuthRequest, EngineInfo } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

const TERMINAL_LOGIN_STATUSES = new Set(['completed', 'failed', 'cancelled', 'error']);

function formatErr(err: unknown): string {
  return (err as Error).message;
}

function isTerminalLogin(session: CLILoginSession): boolean {
  return session.saved || TERMINAL_LOGIN_STATUSES.has(session.status.toLowerCase());
}

export default function EnginesStep() {
  const { status, apiClient, setStep } = useWizardStore(
    useShallow((s) => ({
      status: s.status,
      apiClient: s.apiClient,
      setStep: s.setStep,
    })),
  );

  const [engines, setEngines] = useState<EngineInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedModels, setSelectedModels] = useState<Record<string, string>>({});
  const [defaultEngineId, setDefaultEngineId] = useState<string>('');
  const [secretInputs, setSecretInputs] = useState<Record<string, string>>({});
  const [savingEngineId, setSavingEngineId] = useState<string | null>(null);
  const [startingLoginId, setStartingLoginId] = useState<string | null>(null);
  const [activeLogin, setActiveLogin] = useState<CLILoginSession | null>(null);
  const [loginCode, setLoginCode] = useState('');
  const [submittingCode, setSubmittingCode] = useState(false);
  const [cancellingLogin, setCancellingLogin] = useState(false);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  useEffect(() => {
    async function load() {
      setLoading(true);
      try {
        const res = await apiClient.listEngines();
        setEngines(res.engines);
        const initialModels: Record<string, string> = {};
        for (const eng of res.engines) {
          const fallback = eng.default_model ?? eng.models[0]?.id;
          if (fallback) {
            initialModels[eng.id] = fallback;
          }
        }
        setSelectedModels(initialModels);
        if (res.engines[0]) {
          setDefaultEngineId(res.engines[0].id);
        }
      } catch (err: unknown) {
        setFeedback({ variant: 'error', message: formatErr(err) });
      } finally {
        setLoading(false);
      }
    }

    void load();
  }, [apiClient]);

  const activeLoginId = activeLogin && !isTerminalLogin(activeLogin) ? activeLogin.id : null;

  useEffect(() => {
    if (!activeLoginId) return;
    let timerId: ReturnType<typeof setInterval> | null = null;

    async function poll() {
      if (document.hidden || !activeLoginId) return;
      try {
        const next = await apiClient.getCLILogin(activeLoginId);
        setActiveLogin(next);
        if (next.saved || next.status.toLowerCase() === 'completed') {
          useWizardStore.setState((prev) => ({
            completedSteps: { ...prev.completedSteps, 4: true },
          }));
          setFeedback({
            variant: 'success',
            message: `CLI sign-in completed for ${next.engine}.`,
          });
        } else if (next.error) {
          setFeedback({ variant: 'error', message: next.error });
        }
      } catch (err: unknown) {
        setFeedback({ variant: 'error', message: formatErr(err) });
      }
    }

    function startPolling() {
      if (timerId !== null || document.hidden) return;
      timerId = setInterval(() => {
        void poll();
      }, 2000);
    }

    function stopPolling() {
      if (timerId !== null) {
        clearInterval(timerId);
        timerId = null;
      }
    }

    function handleVisibilityChange() {
      if (document.hidden) {
        stopPolling();
      } else {
        void poll();
        startPolling();
      }
    }

    startPolling();
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      stopPolling();
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [activeLoginId, apiClient]);

  async function handleStartCLILogin(engine: EngineInfo) {
    setStartingLoginId(engine.id);
    setFeedback(null);
    setLoginCode('');
    try {
      const model = selectedModels[engine.id];
      const session = await apiClient.startCLILogin({
        engine: engine.id,
        ...(model ? { model } : {}),
        set_default: defaultEngineId === engine.id,
      });
      setActiveLogin(session);
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setStartingLoginId(null);
    }
  }

  async function handleSubmitLoginCode(e: FormEvent<HTMLFormElement>, sessionId: string) {
    e.preventDefault();
    const trimmed = loginCode.trim();
    if (!trimmed) {
      setFeedback({ variant: 'error', message: 'Please enter the verification code.' });
      return;
    }

    setSubmittingCode(true);
    setFeedback(null);
    try {
      const next = await apiClient.submitCLILoginCode(sessionId, trimmed);
      setActiveLogin(next);
      setLoginCode('');
      if (next.saved || next.status.toLowerCase() === 'completed') {
        useWizardStore.setState((prev) => ({
          completedSteps: { ...prev.completedSteps, 4: true },
        }));
        setFeedback({
          variant: 'success',
          message: `CLI sign-in completed for ${next.engine}.`,
        });
      }
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setSubmittingCode(false);
    }
  }

  async function handleCancelLogin(sessionId: string) {
    setCancellingLogin(true);
    setFeedback(null);
    try {
      await apiClient.cancelCLILogin(sessionId);
      setActiveLogin(null);
      setFeedback({ variant: 'info', message: 'CLI login cancelled.' });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setCancellingLogin(false);
    }
  }

  async function handleSaveAuth(e: FormEvent<HTMLFormElement>, engine: EngineInfo) {
    e.preventDefault();
    const secrets: Record<string, string> = {};
    for (const key of engine.secret_keys) {
      const val = secretInputs[key]?.trim();
      if (val) secrets[key] = val;
    }
    if (Object.keys(secrets).length === 0) {
      setFeedback({
        variant: 'error',
        message: `Enter at least one credential for ${engine.display_name}.`,
      });
      return;
    }

    setSavingEngineId(engine.id);
    setFeedback(null);
    try {
      const model = selectedModels[engine.id];
      const req: EngineAuthRequest = {
        engine: engine.id,
        secrets,
        set_default: defaultEngineId === engine.id,
        ...(model ? { model } : {}),
      };
      await apiClient.saveEngineAuth(req);
      setSecretInputs((prev) => {
        const next = { ...prev };
        for (const key of Object.keys(secrets)) {
          delete next[key];
        }
        return next;
      });
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 4: true },
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          configured_keys: {
            ...prev.status?.configured_keys,
            ...Object.fromEntries(Object.keys(secrets).map((k) => [k, true])),
          },
        },
      }));
      setFeedback({
        variant: 'success',
        message: `Saved credentials for ${engine.display_name}.`,
      });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setSavingEngineId(null);
    }
  }

  return (
    <section className="wizard-card" aria-labelledby="step-engines-heading">
      <h1 id="step-engines-heading" className="wizard-heading">
        AI Engines
      </h1>
      <p className="wizard-subtitle">
        Configure credentials and default models for your AI engines.
      </p>

      {feedback ? (
        <StatusBanner
          variant={feedback.variant}
          message={feedback.message}
          onDismiss={() => setFeedback(null)}
        />
      ) : null}

      {loading ? (
        <div className="loading-state" role="status">
          Loading available engines…
        </div>
      ) : (
        <div className="engine-list">
          {engines.map((engine) => {
            const configured = engine.secret_keys.some((k) =>
              Boolean(status?.configured_keys?.[k]),
            );

            return (
              <div key={engine.id} className="engine-card">
                <div className="step-panel-header">
                  <h2 className="step-panel-title">{engine.display_name}</h2>
                  <span className="step-badge" data-state={configured ? 'ok' : undefined}>
                    {configured ? 'Configured' : 'Not configured'}
                  </span>
                </div>

                {engine.models.length > 0 ? (
                  <div className="form-field">
                    <label htmlFor={`model-${engine.id}`} className="form-label">
                      Model
                    </label>
                    <select
                      id={`model-${engine.id}`}
                      className="form-select"
                      value={selectedModels[engine.id] ?? ''}
                      onChange={(e) =>
                        setSelectedModels((prev) => ({ ...prev, [engine.id]: e.target.value }))
                      }
                    >
                      {engine.models.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.display_name}
                        </option>
                      ))}
                    </select>
                  </div>
                ) : null}

                <label className="checkbox-row">
                  <input
                    type="checkbox"
                    checked={defaultEngineId === engine.id}
                    onChange={(e) => {
                      if (e.target.checked) setDefaultEngineId(engine.id);
                    }}
                  />
                  Set as default engine
                </label>

                {engine.supports_cli_login ? (
                  <div className="step-section">
                    {activeLogin && activeLogin.engine === engine.id ? (
                      <div className="cli-login-box">
                        <div className="step-panel-header">
                          <strong>CLI Sign-In ({activeLogin.status})</strong>
                          <button
                            type="button"
                            className="btn-secondary"
                            disabled={cancellingLogin}
                            onClick={() => void handleCancelLogin(activeLogin.id)}
                          >
                            {cancellingLogin ? 'Cancelling…' : 'Cancel Login'}
                          </button>
                        </div>

                        {activeLogin.auth_url ? (
                          <a
                            href={activeLogin.auth_url}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="step-link"
                          >
                            Open Sign-In Page
                          </a>
                        ) : null}

                        {activeLogin.user_code ? (
                          <div>
                            <span className="user-code-pill">{activeLogin.user_code}</span>
                          </div>
                        ) : null}

                        {activeLogin.needs_code ? (
                          <form
                            className="step-section"
                            onSubmit={(e) => void handleSubmitLoginCode(e, activeLogin.id)}
                          >
                            <div className="form-field">
                              <label htmlFor={`code-${engine.id}`} className="form-label">
                                Verification Code
                              </label>
                              <input
                                id={`code-${engine.id}`}
                                type="text"
                                className="form-input"
                                value={loginCode}
                                onChange={(e) => setLoginCode(e.target.value)}
                                placeholder="Paste callback or device code"
                                autoComplete="off"
                              />
                            </div>
                            <div className="btn-row">
                              <button
                                type="submit"
                                className="btn-primary"
                                disabled={submittingCode}
                              >
                                {submittingCode ? 'Submitting…' : 'Submit Code'}
                              </button>
                            </div>
                          </form>
                        ) : null}
                      </div>
                    ) : (
                      <div className="btn-row">
                        <button
                          type="button"
                          className="btn-secondary"
                          disabled={startingLoginId === engine.id}
                          onClick={() => void handleStartCLILogin(engine)}
                        >
                          {startingLoginId === engine.id
                            ? 'Starting Sign-In…'
                            : `Sign in with ${engine.display_name}`}
                        </button>
                      </div>
                    )}
                  </div>
                ) : null}

                {engine.secret_keys.length > 0 ? (
                  <form
                    className="step-section"
                    onSubmit={(e) => void handleSaveAuth(e, engine)}
                  >
                    {engine.secret_keys.map((key) => (
                      <div key={key} className="form-field">
                        <label htmlFor={`secret-${engine.id}-${key}`} className="form-label">
                          {key}
                        </label>
                        <input
                          id={`secret-${engine.id}-${key}`}
                          type="password"
                          className="form-input"
                          value={secretInputs[key] ?? ''}
                          onChange={(e) =>
                            setSecretInputs((prev) => ({ ...prev, [key]: e.target.value }))
                          }
                          placeholder={`Enter ${key}`}
                          autoComplete="off"
                        />
                      </div>
                    ))}
                    <div className="btn-row">
                      <button
                        type="submit"
                        className="btn-secondary"
                        disabled={savingEngineId === engine.id}
                      >
                        {savingEngineId === engine.id ? 'Saving…' : 'Save Credentials'}
                      </button>
                    </div>
                  </form>
                ) : null}
              </div>
            );
          })}
        </div>
      )}

      <div className="step-nav-footer">
        <button type="button" className="btn-secondary" onClick={() => setStep(3)}>
          ← Back
        </button>
        <button type="button" className="btn-primary" onClick={() => setStep(5)}>
          Continue →
        </button>
      </div>
    </section>
  );
}
