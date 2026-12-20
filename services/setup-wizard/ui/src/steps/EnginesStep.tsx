import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { ApiError } from '../api/client';
import type { CLILoginSession, EngineAuthRequest, EngineInfo } from '../api/schemas';
import { ENGINE_LOGOS } from '../components/AddonIcons';
import { StatusBanner } from '../components/StatusBanner';
import {
  safeLocalStorageGet,
  safeLocalStorageRemove,
  safeLocalStorageSet,
  useWizardStore,
  type BannerState,
} from '../store/wizardStore';
import './core-steps.css';

const ACTIVE_CLI_LOGIN_KEY = 'aerial-setup-active-cli-login';
const SELECTED_ENGINE_KEY = 'aerial-setup-selected-engine';
const SELECTED_MODELS_KEY = 'aerial-setup-selected-models';

function readStoredModels(): Record<string, string> {
  const raw = safeLocalStorageGet(SELECTED_MODELS_KEY);
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === 'string' && v.trim()) {
        out[k] = v;
      }
    }
    return out;
  } catch {
    return {};
  }
}

const BRAIN_HERO_ICON = (
  <svg
    width="30"
    height="30"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <rect x="4" y="4" width="16" height="16" rx="3" />
    <rect x="9" y="9" width="6" height="6" rx="1" />
    <path d="M9 1v3M15 1v3M9 20v3M15 20v3M20 9h3M20 14h3M1 9h3M1 14h3" />
  </svg>
);

const CHECK_CIRCLE_ICON = (
  <svg
    className="cli-login-ok-icon"
    width="18"
    height="18"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
    <polyline points="22 4 12 14.01 9 11.01" />
  </svg>
);

const TERMINAL_LOGIN_STATUSES = new Set(['completed', 'failed', 'cancelled', 'error']);
const AGY_LOGIN_WINDOW_SECONDS = 60;

const SECRET_KEY_LABELS: Readonly<Record<string, string>> = {
  GEMINI_HARNESS_API_KEY: 'Gemini API Key',
  ANTIGRAVITY_OAUTH_TOKEN: 'Antigravity OAuth Token',
  CLAUDE_CODE_OAUTH_TOKEN: 'Claude Sign-In Token',
  CODEX_AUTH_JSON: 'OpenAI Codex Credentials',
  MUSE_AUTH_JSON: 'Muse Credentials',
};

function formatSecretKeyLabel(key: string): string {
  return SECRET_KEY_LABELS[key] ?? key;
}

function formatErr(err: unknown): string {
  return (err as Error).message;
}

function isTerminalLogin(session: CLILoginSession): boolean {
  return session.saved || TERMINAL_LOGIN_STATUSES.has(session.status.toLowerCase());
}

function formatCountdown(seconds: number): string {
  const clamped = Math.max(0, Math.floor(seconds));
  const mins = Math.floor(clamped / 60);
  const secs = clamped % 60;
  return `${mins}:${secs.toString().padStart(2, '0')}`;
}

function isExpiredLoginFailure(session: CLILoginSession, agyExpired: boolean): boolean {
  const err = (session.error ?? '').toLowerCase();
  if (err.includes('timed out') || err.includes('timeout') || err.includes('expired')) {
    return true;
  }
  return session.engine === 'agy' && agyExpired;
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
  const [selectedEngineId, setSelectedEngineId] = useState<string>('');
  const [selectedModels, setSelectedModels] = useState<Record<string, string>>({});
  const [dirtyModels, setDirtyModels] = useState<Record<string, boolean>>({});
  const [secretInputs, setSecretInputs] = useState<Record<string, string>>({});
  const [savingEngineId, setSavingEngineId] = useState<string | null>(null);
  const [startingLoginId, setStartingLoginId] = useState<string | null>(null);
  const [activeLogin, setActiveLogin] = useState<CLILoginSession | null>(null);
  const [signedInEngines, setSignedInEngines] = useState<Record<string, boolean>>({});
  const [loginCode, setLoginCode] = useState('');
  const [submittingCode, setSubmittingCode] = useState(false);
  const [cancellingLogin, setCancellingLogin] = useState(false);
  const [copiedCode, setCopiedCode] = useState(false);
  const [copiedDeviceStep, setCopiedDeviceStep] = useState(false);
  const [openedAuthPage, setOpenedAuthPage] = useState(false);
  const [agySecondsLeft, setAgySecondsLeft] = useState<number | null>(null);
  const [feedback, setFeedback] = useState<BannerState | null>(null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const codeInputRef = useRef<HTMLInputElement | null>(null);
  const agyStartRef = useRef<{ sessionId: string; startedAt: number } | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    async function load() {
      setLoading(true);
      try {
        const res = await apiClient.listEngines();
        setEngines(res.engines);
        const storedModels = readStoredModels();
        const initialModels: Record<string, string> = {};
        for (const eng of res.engines) {
          const persistedModel = storedModels[eng.id];
          const validPersisted =
            persistedModel && eng.models.some((m) => m.id === persistedModel)
              ? persistedModel
              : undefined;
          const fallback = validPersisted ?? eng.default_model ?? eng.models[0]?.id;
          if (fallback) {
            initialModels[eng.id] = fallback;
          }
        }
        setSelectedModels(initialModels);
        const storedEngineId = safeLocalStorageGet(SELECTED_ENGINE_KEY)?.trim() || '';
        const hasStoredEngine =
          storedEngineId !== '' && res.engines.some((e) => e.id === storedEngineId);
        const configuredKeys = useWizardStore.getState().status?.configured_keys ?? {};
        const configuredEngine = res.engines.find((e) =>
          e.secret_keys.some((k) => Boolean(configuredKeys[k])),
        );
        const preferredEngineId = hasStoredEngine
          ? storedEngineId
          : configuredEngine?.id ?? res.engines[0]?.id ?? '';
        if (preferredEngineId) {
          setSelectedEngineId((prev) => prev || preferredEngineId);
        }
      } catch (err: unknown) {
        setFeedback({ variant: 'error', message: formatErr(err) });
      } finally {
        setLoading(false);
      }
    }

    async function resumeStoredLogin() {
      const storedLoginId = safeLocalStorageGet(ACTIVE_CLI_LOGIN_KEY)?.trim();
      if (!storedLoginId) return;
      try {
        const session = await apiClient.getCLILogin(storedLoginId);
        if (isTerminalLogin(session)) {
          safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
          if (session.saved || session.status.toLowerCase() === 'completed') {
            markEngineSignedIn(session.engine, session.secret_key);
          }
        } else {
          setActiveLogin(session);
          setSelectedEngineId(session.engine);
        }
      } catch (err: unknown) {
        if (err instanceof ApiError && err.status === 404) {
          safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
        }
      }
    }

    void load();
    void resumeStoredLogin();
  }, [apiClient]);

  const activeLoginId = activeLogin && !isTerminalLogin(activeLogin) ? activeLogin.id : null;

  function markEngineSignedIn(engine: string, secretKey?: string) {
    useWizardStore.setState((prev) => ({
      completedSteps: { ...prev.completedSteps, 4: true },
      ...(secretKey
        ? {
            status: {
              ...(prev.status ?? { mode: 'first_boot' as const }),
              configured_keys: {
                ...prev.status?.configured_keys,
                [secretKey]: true,
              },
            },
          }
        : {}),
    }));
    setSignedInEngines((prev) => ({ ...prev, [engine]: true }));
    setFeedback(null);
  }

  useEffect(() => {
    if (!activeLoginId) return;
    let timerId: ReturnType<typeof setInterval> | null = null;

    async function poll() {
      if (document.hidden || !activeLoginId) return;
      try {
        const next = await apiClient.getCLILogin(activeLoginId);
        setActiveLogin(next);
        if (isTerminalLogin(next)) {
          safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
        }
        if (next.saved || next.status.toLowerCase() === 'completed') {
          markEngineSignedIn(next.engine, next.secret_key);
        } else if (next.error && next.status.toLowerCase() !== 'failed') {
          setFeedback({ variant: 'error', message: next.error });
        }
      } catch (err: unknown) {
        if (err instanceof ApiError && err.status === 404) {
          safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
          setActiveLogin(null);
          return;
        }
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

  async function handleCopyDeviceCode(code: string) {
    try {
      await navigator.clipboard.writeText(code);
      setCopiedCode(true);
      setCopiedDeviceStep(true);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = setTimeout(() => {
        copyTimerRef.current = null;
        setCopiedCode(false);
      }, 1500);
    } catch {
      // Clipboard write may be rejected in restricted or non-HTTPS contexts.
    }
  }

  async function handleStartCLILogin(engine: EngineInfo) {
    setStartingLoginId(engine.id);
    setFeedback(null);
    setLoginCode('');
    setOpenedAuthPage(false);
    setCopiedDeviceStep(false);
    setAgySecondsLeft(null);
    agyStartRef.current = null;
    try {
      const model = selectedModels[engine.id];
      const session = await apiClient.startCLILogin({
        engine: engine.id,
        ...(model ? { model } : {}),
        set_default: true,
      });
      setDirtyModels((prev) => ({ ...prev, [engine.id]: false }));
      if (isTerminalLogin(session)) {
        safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
      } else {
        safeLocalStorageSet(ACTIVE_CLI_LOGIN_KEY, session.id);
      }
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
      if (isTerminalLogin(next)) {
        safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
      }
      if (next.saved || next.status.toLowerCase() === 'completed') {
        markEngineSignedIn(next.engine, next.secret_key);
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
      safeLocalStorageRemove(ACTIVE_CLI_LOGIN_KEY);
      setActiveLogin(null);
      setOpenedAuthPage(false);
      setCopiedDeviceStep(false);
      setAgySecondsLeft(null);
      agyStartRef.current = null;
      setFeedback({ variant: 'info', message: 'Sign-in cancelled.' });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setCancellingLogin(false);
    }
  }

  async function saveManualCredentials(engine: EngineInfo): Promise<boolean> {
    const secrets: Record<string, string> = {};
    for (const key of engine.secret_keys) {
      const val = secretInputs[key]?.trim();
      if (val) secrets[key] = val;
    }
    if (Object.keys(secrets).length === 0) {
      return false;
    }

    setSavingEngineId(engine.id);
    setFeedback(null);
    try {
      const model = selectedModels[engine.id];
      const req: EngineAuthRequest = {
        engine: engine.id,
        secrets,
        set_default: true,
        ...(model ? { model } : {}),
      };
      await apiClient.saveEngineAuth(req);
      setDirtyModels((prev) => ({ ...prev, [engine.id]: false }));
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
      return true;
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
      return false;
    } finally {
      setSavingEngineId(null);
    }
  }

  const selectedEngine = engines.find((e) => e.id === selectedEngineId) ?? engines[0] ?? null;
  const supportsBrowserLogin = Boolean(
    selectedEngine &&
      (selectedEngine.supports_cli_login ||
        selectedEngine.auth_modes.includes('oauth') ||
        selectedEngine.auth_modes.includes('device_code')),
  );
  const isLoginInProgress = Boolean(
    selectedEngine &&
      activeLogin &&
      activeLogin.engine === selectedEngine.id &&
      !isTerminalLogin(activeLogin),
  );
  const isLoginFailed = Boolean(
    selectedEngine &&
      activeLogin &&
      activeLogin.engine === selectedEngine.id &&
      !activeLogin.saved &&
      activeLogin.status.toLowerCase() === 'failed',
  );
  const isSelectedBrowserSignedIn = Boolean(
    selectedEngine && Boolean(signedInEngines[selectedEngine.id]),
  );
  const isSelectedSignedIn = Boolean(
    selectedEngine &&
      !isLoginInProgress &&
      !isLoginFailed &&
      (isSelectedBrowserSignedIn ||
        selectedEngine.secret_keys.some((k) => Boolean(status?.configured_keys?.[k]))),
  );
  const hasConfiguredEngine = engines.some(
    (engine) =>
      Boolean(signedInEngines[engine.id]) ||
      engine.secret_keys.some((k) => Boolean(status?.configured_keys?.[k])),
  );
  const hasPendingManualSecret = Boolean(
    selectedEngine && selectedEngine.secret_keys.some((k) => Boolean(secretInputs[k]?.trim())),
  );
  const deviceCode = activeLogin?.user_code ?? '';
  const activeLoginStatus = activeLogin?.status.toLowerCase() ?? '';
  const isAgyCountdownActive = Boolean(
    isLoginInProgress &&
      activeLogin &&
      activeLogin.engine === 'agy' &&
      activeLogin.needs_code &&
      activeLogin.auth_url,
  );
  const isCodePasteActive = Boolean(isLoginInProgress && activeLogin?.needs_code);

  useEffect(() => {
    if (!isCodePasteActive || !openedAuthPage) return;
    function handleWindowFocus() {
      codeInputRef.current?.focus();
    }
    window.addEventListener('focus', handleWindowFocus);
    return () => {
      window.removeEventListener('focus', handleWindowFocus);
    };
  }, [isCodePasteActive, openedAuthPage]);

  const activeLoginUpdatedAt = activeLogin?.updated_at;
  const activeLoginSessionId = activeLogin?.id ?? null;

  useEffect(() => {
    if (!isAgyCountdownActive || !activeLoginSessionId) {
      if (!isLoginFailed) {
        setAgySecondsLeft(null);
      }
      return;
    }

    const parsedUpdatedAt = activeLoginUpdatedAt ? Date.parse(activeLoginUpdatedAt) : Number.NaN;
    if (agyStartRef.current?.sessionId !== activeLoginSessionId) {
      agyStartRef.current = {
        sessionId: activeLoginSessionId,
        startedAt: Number.isFinite(parsedUpdatedAt) ? parsedUpdatedAt : Date.now(),
      };
    }

    const startedAt = agyStartRef.current.startedAt;
    const computeRemaining = () =>
      Math.max(0, Math.ceil((startedAt + AGY_LOGIN_WINDOW_SECONDS * 1000 - Date.now()) / 1000));

    setAgySecondsLeft(computeRemaining());
    const intervalId = setInterval(() => {
      setAgySecondsLeft(computeRemaining());
    }, 1000);

    return () => {
      clearInterval(intervalId);
    };
  }, [isAgyCountdownActive, isLoginFailed, activeLoginSessionId, activeLoginUpdatedAt]);

  async function handleContinue() {
    if (savingEngineId !== null) return;
    if (selectedEngine && hasPendingManualSecret) {
      const saved = await saveManualCredentials(selectedEngine);
      if (saved) {
        setStep(5);
      }
      return;
    }
    if (selectedEngine && isSelectedSignedIn && dirtyModels[selectedEngine.id]) {
      const model = selectedModels[selectedEngine.id];
      if (model) {
        setSavingEngineId(selectedEngine.id);
        setFeedback(null);
        try {
          await apiClient.saveEngineModel({
            engine: selectedEngine.id,
            model,
          });
          setDirtyModels((prev) => ({ ...prev, [selectedEngine.id]: false }));
          setStep(5);
        } catch (err: unknown) {
          setFeedback({ variant: 'error', message: formatErr(err) });
        } finally {
          setSavingEngineId(null);
        }
        return;
      }
    }
    if (hasConfiguredEngine) {
      setStep(5);
    }
  }

  function handleManualFormSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    void handleContinue();
  }

  return (
    <section className="screen-card" aria-labelledby="step-engines-heading">
      <div className="screen-hero">
        <div className="hero-badge hero-badge-accent" aria-hidden="true">
          {BRAIN_HERO_ICON}
        </div>
        <h1 id="step-engines-heading" className="screen-title">
          Choose Your AI Brain
        </h1>
        <p className="screen-subtitle">
          Pick your default AI engine and sign in with your browser, or paste a credential manually.
          Your credentials are saved securely and never shown again.
        </p>
      </div>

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
        <>
          <div className="engine-grid" role="radiogroup" aria-label="AI Engine">
            {engines.map((engine) => {
              const configured =
                Boolean(signedInEngines[engine.id]) ||
                engine.secret_keys.some((k) => Boolean(status?.configured_keys?.[k]));
              const isSelected = selectedEngine?.id === engine.id;
              const hasOAuth =
                engine.supports_cli_login ||
                engine.auth_modes.includes('oauth') ||
                engine.auth_modes.includes('device_code');

              return (
                <button
                  key={engine.id}
                  type="button"
                  role="radio"
                  aria-checked={isSelected}
                  className={`engine-radio-card${isSelected ? ' selected' : ''}`}
                  onClick={() => {
                    safeLocalStorageSet(SELECTED_ENGINE_KEY, engine.id);
                    setSelectedEngineId(engine.id);
                  }}
                >
                  <div className="engine-card-main">
                    <span className="engine-icon" aria-hidden="true">
                      {ENGINE_LOGOS[engine.id] ?? engine.display_name.slice(0, 1).toUpperCase()}
                    </span>
                    <div>
                      <div className="engine-name">
                        <span>{engine.display_name}</span>
                        {configured ? <span className="badge badge-ok">Configured</span> : null}
                      </div>
                      <div className="engine-sub">
                        {hasOAuth ? 'Browser sign-in or key' : 'Manual credential'}
                      </div>
                    </div>
                  </div>
                  <span className="radio-dot" aria-hidden="true" />
                </button>
              );
            })}
          </div>

          {selectedEngine ? (
            <div className="form-surface">
              {supportsBrowserLogin ? (
                <div
                  className={`cli-login-panel${isSelectedSignedIn ? ' cli-login-panel-ok' : ''}`}
                >
                  <div className="cli-login-header">
                    <span className="cli-login-title">
                      {isSelectedSignedIn ? CHECK_CIRCLE_ICON : null}
                      {isSelectedSignedIn
                        ? isSelectedBrowserSignedIn
                          ? `Signed in with ${selectedEngine.display_name}`
                          : `Configured for ${selectedEngine.display_name}`
                        : `Sign in with ${selectedEngine.display_name}`}
                    </span>
                    {isSelectedSignedIn ? (
                      <span className="badge badge-ok">
                        {isSelectedBrowserSignedIn ? 'Signed in' : 'Configured'}
                      </span>
                    ) : isLoginInProgress && activeLogin ? (
                      <div className="cli-login-header-actions">
                        {isAgyCountdownActive && agySecondsLeft !== null ? (
                          <span
                            className={`cli-login-timer${agySecondsLeft <= 15 ? ' is-urgent' : ''}`}
                          >
                            Expires in {formatCountdown(agySecondsLeft)}
                          </span>
                        ) : null}
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          disabled={cancellingLogin}
                          onClick={() => void handleCancelLogin(activeLogin.id)}
                        >
                          {cancellingLogin ? 'Cancelling…' : 'Cancel'}
                        </button>
                      </div>
                    ) : null}
                  </div>

                  {isSelectedSignedIn ? (
                    <>
                      <p className="cli-login-desc">
                        {isSelectedBrowserSignedIn
                          ? `Browser sign-in completed for ${selectedEngine.display_name}. Your credentials are saved securely.`
                          : `Credentials are saved securely for ${selectedEngine.display_name}.`}
                      </p>
                      <div className="cli-login-actions">
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          disabled={startingLoginId === selectedEngine.id}
                          onClick={() => void handleStartCLILogin(selectedEngine)}
                        >
                          {startingLoginId === selectedEngine.id
                            ? 'Starting Sign-In…'
                            : 'Sign in again'}
                        </button>
                      </div>
                    </>
                  ) : isLoginFailed && activeLogin ? (
                    (() => {
                      const expired = isExpiredLoginFailure(
                        activeLogin,
                        agySecondsLeft !== null && agySecondsLeft <= 0,
                      );
                      return (
                        <div className="cli-login-expired-box" role="alert">
                          <p className="cli-login-expired-title">
                            {expired ? 'Sign-in link expired' : 'Sign-in could not be completed'}
                          </p>
                          <p className="cli-login-expired-desc">
                            {expired
                              ? selectedEngine.id === 'agy'
                                ? 'Antigravity sign-in links expire after 60 seconds. Start a fresh sign-in link to continue.'
                                : 'This sign-in session expired before it was completed. Start a fresh sign-in link to continue.'
                              : activeLogin.error ||
                                'The sign-in process ended unexpectedly. Please try again.'}
                          </p>
                          <div className="cli-login-actions">
                            <button
                              type="button"
                              className="btn btn-primary btn-sm"
                              disabled={startingLoginId === selectedEngine.id}
                              onClick={() => void handleStartCLILogin(selectedEngine)}
                            >
                              {startingLoginId === selectedEngine.id
                                ? 'Starting Sign-In…'
                                : 'Try Again'}
                            </button>
                          </div>
                        </div>
                      );
                    })()
                  ) : isLoginInProgress && activeLogin ? (
                    activeLoginStatus === 'starting' ||
                    (activeLoginStatus === 'pending' &&
                      !activeLogin.auth_url &&
                      !deviceCode &&
                      !activeLogin.needs_code) ? (
                      <div className="cli-login-live-wait" role="status">
                        <span className="cli-login-spinner" aria-hidden="true" />
                        <span>Preparing sign-in link…</span>
                      </div>
                    ) : activeLoginStatus === 'completing' ||
                      activeLoginStatus === 'verifying' ||
                      (!activeLogin.needs_code && !activeLogin.auth_url && !deviceCode) ? (
                      <div className="cli-login-live-wait" role="status">
                        <span className="cli-login-spinner" aria-hidden="true" />
                        <span>Verifying and saving credentials…</span>
                      </div>
                    ) : activeLogin.needs_code ? (
                      <ol className="cli-login-steps">
                        {activeLogin.auth_url ? (
                          <li className="cli-login-step">
                            <span
                              className={`cli-step-badge${openedAuthPage ? ' is-done' : ' is-active'}`}
                              aria-hidden="true"
                            >
                              {openedAuthPage ? '✓' : '1'}
                            </span>
                            <div className="cli-login-step-body">
                              <p className="cli-login-desc">
                                Open the sign-in page and approve access in the new tab.
                              </p>
                              <div className="cli-login-actions">
                                <a
                                  href={activeLogin.auth_url}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className={
                                    openedAuthPage
                                      ? 'btn btn-secondary btn-sm'
                                      : 'btn btn-primary btn-sm'
                                  }
                                  onClick={() => setOpenedAuthPage(true)}
                                >
                                  Open Sign-In Page ↗
                                </a>
                              </div>
                            </div>
                          </li>
                        ) : null}
                        <li className="cli-login-step">
                          <span
                            className={`cli-step-badge${openedAuthPage || !activeLogin.auth_url ? ' is-active' : ''}`}
                            aria-hidden="true"
                          >
                            {activeLogin.auth_url ? '2' : '1'}
                          </span>
                          <div className="cli-login-step-body">
                            <p className="cli-login-desc">
                              Copy the authorization code shown after signing in and paste it here:
                            </p>
                            <form
                              className="manual-form-stack"
                              onSubmit={(e) => void handleSubmitLoginCode(e, activeLogin.id)}
                            >
                              <div className="field">
                                <label htmlFor={`code-${selectedEngine.id}`}>
                                  Authorization Code
                                </label>
                                <div className="input-action-row">
                                  <input
                                    ref={codeInputRef}
                                    id={`code-${selectedEngine.id}`}
                                    type="text"
                                    value={loginCode}
                                    onChange={(e) => setLoginCode(e.target.value)}
                                    placeholder="Paste the authorization code from the sign-in tab"
                                    autoComplete="off"
                                  />
                                  <button
                                    type="submit"
                                    className={
                                      openedAuthPage || !activeLogin.auth_url
                                        ? 'btn btn-primary'
                                        : 'btn btn-secondary'
                                    }
                                    disabled={submittingCode || !loginCode.trim()}
                                  >
                                    {submittingCode ? 'Submitting…' : 'Submit Code'}
                                  </button>
                                </div>
                              </div>
                            </form>
                          </div>
                        </li>
                      </ol>
                    ) : deviceCode ? (
                      <ol className="cli-login-steps">
                        <li className="cli-login-step">
                          <span
                            className={`cli-step-badge${copiedDeviceStep ? ' is-done' : ' is-active'}`}
                            aria-hidden="true"
                          >
                            {copiedDeviceStep ? '✓' : '1'}
                          </span>
                          <div className="cli-login-step-body">
                            <p className="cli-login-desc">Copy this one-time code:</p>
                            <div className="device-code-box">
                              <span className="device-code-value">{deviceCode}</span>
                              <button
                                type="button"
                                className="btn btn-secondary btn-sm"
                                onClick={() => void handleCopyDeviceCode(deviceCode)}
                              >
                                {copiedCode ? 'Copied' : 'Copy Code'}
                              </button>
                            </div>
                          </div>
                        </li>
                        <li className="cli-login-step">
                          <span
                            className={`cli-step-badge${copiedDeviceStep ? ' is-active' : ''}`}
                            aria-hidden="true"
                          >
                            2
                          </span>
                          <div className="cli-login-step-body">
                            <p className="cli-login-desc">
                              Open the sign-in page and enter the code above.
                            </p>
                            {activeLogin.auth_url ? (
                              <div className="cli-login-actions">
                                <a
                                  href={activeLogin.auth_url}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="btn btn-primary btn-sm"
                                >
                                  Open Sign-In Page ↗
                                </a>
                              </div>
                            ) : null}
                            <div className="cli-login-live-wait" role="status">
                              <span className="cli-login-spinner" aria-hidden="true" />
                              <span>Waiting for browser approval — updates automatically</span>
                            </div>
                          </div>
                        </li>
                      </ol>
                    ) : (
                      <ol className="cli-login-steps">
                        <li className="cli-login-step">
                          <span className="cli-step-badge is-active" aria-hidden="true">
                            1
                          </span>
                          <div className="cli-login-step-body">
                            <p className="cli-login-desc">
                              Open the sign-in page and approve access in the new tab.
                            </p>
                            {activeLogin.auth_url ? (
                              <div className="cli-login-actions">
                                <a
                                  href={activeLogin.auth_url}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="btn btn-primary btn-sm"
                                >
                                  Open Sign-In Page ↗
                                </a>
                              </div>
                            ) : null}
                            <div className="cli-login-live-wait" role="status">
                              <span className="cli-login-spinner" aria-hidden="true" />
                              <span>Waiting for browser approval — updates automatically</span>
                            </div>
                          </div>
                        </li>
                      </ol>
                    )
                  ) : (
                    <>
                      <p className="cli-login-desc">
                        Sign in directly in your browser. Your credentials are saved securely and
                        never shown again.
                      </p>
                      <div className="cli-login-actions">
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={startingLoginId === selectedEngine.id}
                          onClick={() => void handleStartCLILogin(selectedEngine)}
                        >
                          {startingLoginId === selectedEngine.id
                            ? 'Starting Sign-In…'
                            : 'Sign in with Browser'}
                        </button>
                      </div>
                    </>
                  )}
                </div>
              ) : null}

              {selectedEngine.secret_keys.length > 0 ? (
                <details
                  key={selectedEngine.id}
                  className="manual-paste-disclosure"
                  open={!supportsBrowserLogin}
                >
                  <summary>Or paste credential manually</summary>
                  <form className="manual-paste-body" onSubmit={handleManualFormSubmit}>
                    {selectedEngine.secret_keys.map((key) => {
                      const label = formatSecretKeyLabel(key);
                      return (
                        <div key={key} className="field">
                          <div className="field-label-row">
                            <label htmlFor={`secret-${selectedEngine.id}-${key}`}>{label}</label>
                            <span className="hint-chip">Saved securely</span>
                          </div>
                          <input
                            id={`secret-${selectedEngine.id}-${key}`}
                            type="password"
                            value={secretInputs[key] ?? ''}
                            onChange={(e) =>
                              setSecretInputs((prev) => ({ ...prev, [key]: e.target.value }))
                            }
                            placeholder={`Enter ${label}`}
                            autoComplete="off"
                          />
                        </div>
                      );
                    })}
                  </form>
                </details>
              ) : null}

              {selectedEngine.models.length > 0 ? (
                <div className="field">
                  <label htmlFor={`model-${selectedEngine.id}`}>Default Model</label>
                  <select
                    id={`model-${selectedEngine.id}`}
                    value={selectedModels[selectedEngine.id] ?? ''}
                    onChange={(e) => {
                      const nextModel = e.target.value;
                      setSelectedModels((prev) => {
                        const next = {
                          ...prev,
                          [selectedEngine.id]: nextModel,
                        };
                        safeLocalStorageSet(SELECTED_MODELS_KEY, JSON.stringify(next));
                        return next;
                      });
                      setDirtyModels((prev) => ({ ...prev, [selectedEngine.id]: true }));
                    }}
                  >
                    {selectedEngine.models.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.display_name}
                      </option>
                    ))}
                  </select>
                </div>
              ) : null}
            </div>
          ) : null}
        </>
      )}

      <div className="screen-footer">
        <button type="button" className="btn btn-ghost" onClick={() => setStep(3)}>
          ← Back
        </button>
        <div className="footer-right">
          <button
            type="button"
            className="btn btn-primary"
            disabled={savingEngineId !== null || (!hasConfiguredEngine && !hasPendingManualSecret)}
            title={
              !hasConfiguredEngine && !hasPendingManualSecret
                ? 'Configure at least one AI engine to continue'
                : undefined
            }
            onClick={() => void handleContinue()}
          >
            {savingEngineId !== null ? 'Saving…' : 'Continue →'}
          </button>
        </div>
      </div>
    </section>
  );
}
