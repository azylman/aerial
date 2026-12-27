import { Badge, Button, Card, CopyButton, Field } from '@aerial/ui';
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
    className="shrink-0 text-ok"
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

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';
const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";
const STEP_INPUT_CLASS =
  'h-auto flex-1 min-w-0 rounded-[10px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink';
const NATIVE_SELECT_CLASS =
  'h-10 w-full min-w-0 rounded-[10px] border border-[var(--ae-hairline)] bg-surface-elevated px-3 text-[0.93rem] text-ink transition-[border-color] duration-150 ease-out hover:border-accent/50 focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/45 disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-none';
const STEP_BADGE_BASE =
  'mt-px inline-flex size-6 shrink-0 items-center justify-center rounded-full border text-[0.78rem] font-bold tabular-nums';
const STEP_BADGE_IDLE = `${STEP_BADGE_BASE} border-border bg-surface text-ink-muted`;
const STEP_BADGE_ACTIVE = `${STEP_BADGE_BASE} border-accent/65 bg-accent/18 text-accent`;
const STEP_BADGE_DONE = `${STEP_BADGE_BASE} border-ok/55 bg-ok/16 text-ok`;
const LIVE_WAIT_CLASS =
  'inline-flex items-center gap-2 text-[0.82rem] leading-[1.4] text-[var(--ae-subtle-ink)]';
const SPINNER_CLASS =
  'size-3.5 shrink-0 animate-spin rounded-full border-2 border-accent/25 border-t-accent motion-reduce:animate-none';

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
  const [copiedDeviceStep, setCopiedDeviceStep] = useState(false);
  const [openedAuthPage, setOpenedAuthPage] = useState(false);
  const [agySecondsLeft, setAgySecondsLeft] = useState<number | null>(null);
  const [feedback, setFeedback] = useState<BannerState | null>(null);
  const codeInputRef = useRef<HTMLInputElement | null>(null);
  const agyStartRef = useRef<{ sessionId: string; startedAt: number } | null>(null);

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
    <section aria-labelledby="step-engines-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <div
            className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
            aria-hidden="true"
          >
            {BRAIN_HERO_ICON}
          </div>
          <h1 id="step-engines-heading" className={HERO_TITLE_CLASS}>
            Choose Your AI Brain
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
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
          <div
            className="flex items-center justify-center px-4 py-12 text-[0.9375rem] text-ink-muted"
            role="status"
          >
            Loading available engines…
          </div>
        ) : (
          <>
            <div
              className="mb-3.5 grid grid-cols-1 gap-2.5 sm:grid-cols-2"
              role="radiogroup"
              aria-label="AI Engine"
            >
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
                    className={`flex w-full cursor-pointer appearance-none items-start justify-between gap-2.5 rounded-2xl border-[0.5px] px-4 py-3.5 text-left text-ink shadow-[var(--ae-card-highlight)] transition-[border-color,background-color,transform] duration-180 ease-out hover:border-accent/55 active:scale-[0.97] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none motion-reduce:active:scale-100 ${
                      isSelected
                        ? 'border-accent bg-accent/10'
                        : 'border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)]'
                    }`}
                    onClick={() => {
                      safeLocalStorageSet(SELECTED_ENGINE_KEY, engine.id);
                      setSelectedEngineId(engine.id);
                    }}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <span
                        className="grid size-9 shrink-0 place-items-center rounded-[10px] bg-transparent text-[0.9rem] font-semibold text-accent"
                        aria-hidden="true"
                      >
                        {ENGINE_LOGOS[engine.id] ?? engine.display_name.slice(0, 1).toUpperCase()}
                      </span>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5 text-[0.94rem] font-semibold tracking-[-0.015em]">
                          <span>{engine.display_name}</span>
                          {configured ? (
                            <Badge tone="ok" size="sm">
                              Configured
                            </Badge>
                          ) : null}
                        </div>
                        <div className="text-[0.78rem] text-[var(--ae-subtle-ink)]">
                          {hasOAuth ? 'Browser sign-in or key' : 'Manual credential'}
                        </div>
                      </div>
                    </div>
                    <span
                      className={`mt-0.5 grid size-[18px] shrink-0 place-items-center rounded-full border-2 ${
                        isSelected ? 'border-accent' : 'border-border'
                      }`}
                      aria-hidden="true"
                    >
                      {isSelected ? <span className="size-2 rounded-full bg-accent" /> : null}
                    </span>
                  </button>
                );
              })}
            </div>

            {selectedEngine ? (
              <div className="flex flex-col gap-3.5">
                {supportsBrowserLogin ? (
                  <div
                    className={`flex flex-col gap-3 rounded-xl border-0 border-l-[3.5px] p-4 ${
                      isSelectedSignedIn
                        ? 'border-l-ok bg-ok/10'
                        : 'border-l-accent bg-accent/8'
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2.5">
                      <span className="flex items-center gap-2 text-[0.92rem] font-semibold tracking-[-0.015em] text-ink">
                        {isSelectedSignedIn ? CHECK_CIRCLE_ICON : null}
                        {isSelectedSignedIn
                          ? isSelectedBrowserSignedIn
                            ? `Signed in with ${selectedEngine.display_name}`
                            : `Configured for ${selectedEngine.display_name}`
                          : `Sign in with ${selectedEngine.display_name}`}
                      </span>
                      {isSelectedSignedIn ? (
                        <Badge tone="ok" size="sm">
                          {isSelectedBrowserSignedIn ? 'Signed in' : 'Configured'}
                        </Badge>
                      ) : isLoginInProgress && activeLogin ? (
                        <div className="flex w-full flex-wrap items-center justify-between gap-2 sm:w-auto sm:justify-end">
                          {isAgyCountdownActive && agySecondsLeft !== null ? (
                            <span
                              className={`inline-flex items-center whitespace-nowrap text-[0.78rem] font-semibold tabular-nums ${
                                agySecondsLeft <= 15 ? 'text-warn' : 'text-info'
                              }`}
                            >
                              Expires in {formatCountdown(agySecondsLeft)}
                            </span>
                          ) : null}
                          <Button
                            variant="secondary"
                            size="sm"
                            className="rounded-full"
                            disabled={cancellingLogin}
                            onClick={() => void handleCancelLogin(activeLogin.id)}
                          >
                            {cancellingLogin ? 'Cancelling…' : 'Cancel'}
                          </Button>
                        </div>
                      ) : null}
                    </div>

                    {isSelectedSignedIn ? (
                      <>
                        <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                          {isSelectedBrowserSignedIn
                            ? `Browser sign-in completed for ${selectedEngine.display_name}. Your credentials are saved securely.`
                            : `Credentials are saved securely for ${selectedEngine.display_name}.`}
                        </p>
                        <div className="flex flex-wrap items-center gap-2.5">
                          <Button
                            variant="secondary"
                            size="sm"
                            className="rounded-full"
                            disabled={startingLoginId === selectedEngine.id}
                            onClick={() => void handleStartCLILogin(selectedEngine)}
                          >
                            {startingLoginId === selectedEngine.id
                              ? 'Starting Sign-In…'
                              : 'Sign in again'}
                          </Button>
                        </div>
                      </>
                    ) : isLoginFailed && activeLogin ? (
                      (() => {
                        const expired = isExpiredLoginFailure(
                          activeLogin,
                          agySecondsLeft !== null && agySecondsLeft <= 0,
                        );
                        return (
                          <div
                            className="flex flex-col gap-2 rounded-xl border-0 border-l-[3.5px] border-l-warn bg-warn/10 px-3.5 py-3"
                            role="alert"
                          >
                            <p className="m-0 text-[0.88rem] leading-[1.35] font-bold text-ink">
                              {expired ? 'Sign-in link expired' : 'Sign-in could not be completed'}
                            </p>
                            <p className="m-0 text-[0.82rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                              {expired
                                ? selectedEngine.id === 'agy'
                                  ? 'Antigravity sign-in links expire after 60 seconds. Start a fresh sign-in link to continue.'
                                  : 'This sign-in session expired before it was completed. Start a fresh sign-in link to continue.'
                                : activeLogin.error ||
                                  'The sign-in process ended unexpectedly. Please try again.'}
                            </p>
                            <div className="flex flex-wrap items-center gap-2.5">
                              <Button
                                variant="primary"
                                size="sm"
                                className="rounded-full"
                                disabled={startingLoginId === selectedEngine.id}
                                onClick={() => void handleStartCLILogin(selectedEngine)}
                              >
                                {startingLoginId === selectedEngine.id
                                  ? 'Starting Sign-In…'
                                  : 'Try Again'}
                              </Button>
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
                        <div className={LIVE_WAIT_CLASS} role="status">
                          <span className={SPINNER_CLASS} aria-hidden="true" />
                          <span>Preparing sign-in link…</span>
                        </div>
                      ) : activeLoginStatus === 'completing' ||
                        activeLoginStatus === 'verifying' ||
                        (!activeLogin.needs_code && !activeLogin.auth_url && !deviceCode) ? (
                        <div className={LIVE_WAIT_CLASS} role="status">
                          <span className={SPINNER_CLASS} aria-hidden="true" />
                          <span>Verifying and saving credentials…</span>
                        </div>
                      ) : activeLogin.needs_code ? (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          {activeLogin.auth_url ? (
                            <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                              <span
                                className={openedAuthPage ? STEP_BADGE_DONE : STEP_BADGE_ACTIVE}
                                aria-hidden="true"
                              >
                                {openedAuthPage ? '✓' : '1'}
                              </span>
                              <div className="flex min-w-0 flex-1 flex-col gap-2">
                                <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                                  Open the sign-in page and approve access in the new tab.
                                </p>
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <a
                                    href={activeLogin.auth_url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className={
                                      openedAuthPage
                                        ? 'btn-secondary inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-[var(--ae-hairline)] bg-surface-elevated px-3.5 text-xs font-semibold text-ink! no-underline! transition-[border-color,opacity,transform] duration-150 ease-out hover:border-accent/60 hover:no-underline! active:scale-[0.97] motion-reduce:transition-none motion-reduce:active:scale-100'
                                        : 'btn-primary inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-accent/85 bg-accent px-3.5 text-xs font-semibold text-canvas! no-underline! shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] transition-[opacity,box-shadow,transform] duration-150 ease-out hover:opacity-95 hover:no-underline! active:scale-[0.97] motion-reduce:transition-none motion-reduce:active:scale-100'
                                    }
                                    onClick={() => setOpenedAuthPage(true)}
                                  >
                                    Open Sign-In Page ↗
                                  </a>
                                </div>
                              </div>
                            </li>
                          ) : null}
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <span
                              className={
                                openedAuthPage || !activeLogin.auth_url
                                  ? STEP_BADGE_ACTIVE
                                  : STEP_BADGE_IDLE
                              }
                              aria-hidden="true"
                            >
                              {activeLogin.auth_url ? '2' : '1'}
                            </span>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                                Copy the authorization code shown after signing in and paste it here:
                              </p>
                              <form
                                className="flex flex-col gap-3"
                                onSubmit={(e) => void handleSubmitLoginCode(e, activeLogin.id)}
                              >
                                <Field.Root className="gap-1.5">
                                  <Field.Label
                                    htmlFor={`code-${selectedEngine.id}`}
                                    className="text-[0.85rem] font-semibold text-ink"
                                  >
                                    Authorization Code
                                  </Field.Label>
                                  <div className="flex items-stretch gap-2">
                                    <Field.Control
                                      ref={codeInputRef}
                                      id={`code-${selectedEngine.id}`}
                                      type="text"
                                      className={STEP_INPUT_CLASS}
                                      value={loginCode}
                                      onChange={(e) => setLoginCode(e.target.value)}
                                      placeholder="Paste the authorization code from the sign-in tab"
                                      autoComplete="off"
                                    />
                                    <button
                                      type="submit"
                                      className={
                                        openedAuthPage || !activeLogin.auth_url
                                          ? 'btn-primary inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-full border border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] transition-[opacity,box-shadow,transform] duration-150 ease-out hover:opacity-95 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-55 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100'
                                          : 'btn-secondary inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-full border border-[var(--ae-hairline)] bg-surface-elevated px-5 py-2.5 text-[0.9rem] font-semibold text-ink transition-[border-color,opacity,transform] duration-150 ease-out hover:border-accent/60 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-55 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100'
                                      }
                                      disabled={submittingCode || !loginCode.trim()}
                                    >
                                      {submittingCode ? 'Submitting…' : 'Submit Code'}
                                    </button>
                                  </div>
                                </Field.Root>
                              </form>
                            </div>
                          </li>
                        </ol>
                      ) : deviceCode ? (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <span
                              className={copiedDeviceStep ? STEP_BADGE_DONE : STEP_BADGE_ACTIVE}
                              aria-hidden="true"
                            >
                              {copiedDeviceStep ? '✓' : '1'}
                            </span>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                                Copy this one-time code:
                              </p>
                              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-device-code-bg)] px-3.5 py-3">
                                <span className="font-mono text-[1.25rem] font-bold tracking-[0.14em] text-ink">
                                  {deviceCode}
                                </span>
                                <CopyButton
                                  value={deviceCode}
                                  variant="secondary"
                                  size="sm"
                                  className="rounded-full"
                                  label="Copy Code"
                                  copiedLabel="Copied"
                                  failedLabel="Copy Code"
                                  resetDelay={1500}
                                  onCopy={(ok) => {
                                    if (ok) {
                                      setCopiedDeviceStep(true);
                                    }
                                  }}
                                />
                              </div>
                            </div>
                          </li>
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <span
                              className={copiedDeviceStep ? STEP_BADGE_ACTIVE : STEP_BADGE_IDLE}
                              aria-hidden="true"
                            >
                              2
                            </span>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                                Open the sign-in page and enter the code above.
                              </p>
                              {activeLogin.auth_url ? (
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <a
                                    href={activeLogin.auth_url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-accent/85 bg-accent px-3.5 text-xs font-semibold text-canvas! no-underline! shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-95 hover:no-underline!"
                                  >
                                    Open Sign-In Page ↗
                                  </a>
                                </div>
                              ) : null}
                              <div className={LIVE_WAIT_CLASS} role="status">
                                <span className={SPINNER_CLASS} aria-hidden="true" />
                                <span>Waiting for browser approval — updates automatically</span>
                              </div>
                            </div>
                          </li>
                        </ol>
                      ) : (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <span className={STEP_BADGE_ACTIVE} aria-hidden="true">
                              1
                            </span>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                                Open the sign-in page and approve access in the new tab.
                              </p>
                              {activeLogin.auth_url ? (
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <a
                                    href={activeLogin.auth_url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-accent/85 bg-accent px-3.5 text-xs font-semibold text-canvas! no-underline! shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-95 hover:no-underline!"
                                  >
                                    Open Sign-In Page ↗
                                  </a>
                                </div>
                              ) : null}
                              <div className={LIVE_WAIT_CLASS} role="status">
                                <span className={SPINNER_CLASS} aria-hidden="true" />
                                <span>Waiting for browser approval — updates automatically</span>
                              </div>
                            </div>
                          </li>
                        </ol>
                      )
                    ) : (
                      <>
                        <p className="m-0 text-[0.84rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                          Sign in directly in your browser. Your credentials are saved securely and
                          never shown again.
                        </p>
                        <div className="flex flex-wrap items-center gap-2.5">
                          <Button
                            variant="primary"
                            className="rounded-full"
                            disabled={startingLoginId === selectedEngine.id}
                            onClick={() => void handleStartCLILogin(selectedEngine)}
                          >
                            {startingLoginId === selectedEngine.id
                              ? 'Starting Sign-In…'
                              : 'Sign in with Browser'}
                          </Button>
                        </div>
                      </>
                    )}
                  </div>
                ) : null}

                {selectedEngine.secret_keys.length > 0 ? (
                  <details
                    key={selectedEngine.id}
                    className="rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none"
                    open={!supportsBrowserLogin}
                  >
                    <summary>Or paste credential manually</summary>
                    <form className="mt-3 flex flex-col gap-3" onSubmit={handleManualFormSubmit}>
                      {selectedEngine.secret_keys.map((key) => {
                        const label = formatSecretKeyLabel(key);
                        return (
                          <Field.Root key={key} className="gap-1.5">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <Field.Label
                                htmlFor={`secret-${selectedEngine.id}-${key}`}
                                className="text-[0.85rem] font-semibold text-ink"
                              >
                                {label}
                              </Field.Label>
                              <span className="text-[0.74rem] text-[var(--ae-subtle-ink)]">
                                Saved securely
                              </span>
                            </div>
                            <Field.Control
                              id={`secret-${selectedEngine.id}-${key}`}
                              type="password"
                              className="h-auto rounded-[10px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink"
                              value={secretInputs[key] ?? ''}
                              onChange={(e) =>
                                setSecretInputs((prev) => ({ ...prev, [key]: e.target.value }))
                              }
                              placeholder={`Enter ${label}`}
                              autoComplete="off"
                            />
                          </Field.Root>
                        );
                      })}
                    </form>
                  </details>
                ) : null}

                {selectedEngine.models.length > 0 ? (
                  <div className="flex flex-col gap-1.5">
                    <label
                      htmlFor={`model-${selectedEngine.id}`}
                      className="text-[0.85rem] font-semibold text-ink"
                    >
                      Default Model
                    </label>
                    <select
                      id={`model-${selectedEngine.id}`}
                      className={NATIVE_SELECT_CLASS}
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

        <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
          <Button variant="ghost" className="rounded-full" onClick={() => setStep(3)}>
            ← Back
          </Button>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="primary"
              className="rounded-full"
              disabled={savingEngineId !== null || (!hasConfiguredEngine && !hasPendingManualSecret)}
              title={
                !hasConfiguredEngine && !hasPendingManualSecret
                  ? 'Configure at least one AI engine to continue'
                  : undefined
              }
              onClick={() => void handleContinue()}
            >
              {savingEngineId !== null ? 'Saving…' : 'Continue →'}
            </Button>
          </div>
        </div>
      </Card>
    </section>
  );
}
