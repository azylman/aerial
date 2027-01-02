import {
  Accordion,
  Badge,
  Banner,
  Button,
  Card,
  CopyButton,
  Field,
  Heading,
  Icon,
  IconBadge,
  InlineCode,
  PasswordField,
  Radio,
  RadioGroup,
  Select,
  Spinner,
  Text,
  Tooltip,
} from '@aerial/ui';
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

const BRAIN_HERO_ICON = <Icon name="brain" size={18} />;

const CHECK_CIRCLE_ICON = (
  <Text as="span" tone="ok" className="inline-flex shrink-0">
    <Icon name="check-circle" size={18} />
  </Text>
);

const CARD_SHELL_CLASS = 'w-full';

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
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          <IconBadge size="md" tone="accent" className="mx-auto mb-4 flex" aria-hidden="true">
            {BRAIN_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-engines-heading" className="mb-3">
            Choose Your AI Brain
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            Pick your default AI engine and sign in with your browser, or paste a credential manually.
            Your credentials are saved securely and never shown again.
          </Text>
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
            className="flex items-center justify-center gap-2.5 px-4 py-12"
            role="status"
            aria-live="polite"
            aria-busy="true"
          >
            <Spinner size="sm" />
            <Text size="base" tone="muted">
              Loading available engines…
            </Text>
          </div>
        ) : (
          <>
            <RadioGroup
              className="mb-3.5 gap-0"
              aria-label="AI Engine"
              value={selectedEngine?.id ?? ''}
              onValueChange={(nextId) => {
                if (typeof nextId === 'string') {
                  safeLocalStorageSet(SELECTED_ENGINE_KEY, nextId);
                  setSelectedEngineId(nextId);
                }
              }}
            >
              <div className="flex flex-col divide-y divide-border border-y border-border">
              {engines.map((engine) => {
                const configured =
                  Boolean(signedInEngines[engine.id]) ||
                  engine.secret_keys.some((k) => Boolean(status?.configured_keys?.[k]));
                const hasOAuth =
                  engine.supports_cli_login ||
                  engine.auth_modes.includes('oauth') ||
                  engine.auth_modes.includes('device_code');
                const isSelected = selectedEngine?.id === engine.id;

                return (
                  <div
                    key={engine.id}
                    className={
                      isSelected
                        ? 'border-l-2 border-accent bg-accent-soft px-3 py-3'
                        : 'border-l-2 border-transparent px-3 py-3 hover:bg-canvas'
                    }
                  >
                    <Field.Root className="gap-0">
                      <Field.Label
                        data-selected={isSelected ? 'true' : undefined}
                        className="flex w-full min-w-0 cursor-pointer flex-row items-center justify-between gap-3"
                      >
                        <div className="flex min-w-0 items-center gap-3">
                          <IconBadge tone="accent" size="md" aria-hidden="true">
                            {ENGINE_LOGOS[engine.id] ?? (
                              <Text as="span" size="sm" weight="semibold" tone="accent">
                                {engine.display_name.slice(0, 1).toUpperCase()}
                              </Text>
                            )}
                          </IconBadge>
                          <div className="min-w-0">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Text as="span" size="base" weight="semibold" className="min-w-0 break-words">
                                {engine.display_name}
                              </Text>
                              {configured ? (
                                <Badge tone="ok">
                                  Configured
                                </Badge>
                              ) : null}
                            </div>
                            <Text as="div" size="xs" tone="muted" className="break-words">
                              {hasOAuth ? 'Browser sign-in or key' : 'Manual credential'}
                            </Text>
                          </div>
                        </div>
                        <Radio.Root value={engine.id} className="shrink-0">
                          <Radio.Indicator />
                        </Radio.Root>
                      </Field.Label>
                    </Field.Root>
                  </div>
                );
              })}
              </div>
            </RadioGroup>

            {selectedEngine ? (
              <div className="flex flex-col gap-3.5">
                {supportsBrowserLogin ? (
                  <div className="flex min-w-0 flex-col gap-3 border-b border-border pb-4">
                    <div className="flex flex-wrap items-center justify-between gap-2.5">
                      <Text as="span" weight="semibold" className="flex items-center gap-2">
                        {isSelectedSignedIn ? CHECK_CIRCLE_ICON : null}
                        {isSelectedSignedIn
                          ? isSelectedBrowserSignedIn
                            ? `Signed in with ${selectedEngine.display_name}`
                            : `Configured for ${selectedEngine.display_name}`
                          : `Sign in with ${selectedEngine.display_name}`}
                      </Text>
                      {isSelectedSignedIn ? (
                        <Badge tone="ok">
                          {isSelectedBrowserSignedIn ? 'Signed in' : 'Configured'}
                        </Badge>
                      ) : isLoginInProgress && activeLogin ? (
                        <div className="flex w-full flex-wrap items-center justify-between gap-2 sm:w-auto sm:justify-end">
                          {isAgyCountdownActive && agySecondsLeft !== null ? (
                            <Text
                              as="span"
                              size="xs"
                              weight="semibold"
                              tone={agySecondsLeft <= 15 ? 'warn' : 'info'}
                              tabular
                              className="inline-flex items-center whitespace-nowrap"
                            >
                              Expires in {formatCountdown(agySecondsLeft)}
                            </Text>
                          ) : null}
                          <Button
                            variant="secondary"
                            size="sm"
                            touchTarget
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
                        <Text tone="muted">
                          {isSelectedBrowserSignedIn
                            ? `Browser sign-in completed for ${selectedEngine.display_name}. Your credentials are saved securely.`
                            : `Credentials are saved securely for ${selectedEngine.display_name}.`}
                        </Text>
                        <div className="flex flex-wrap items-center gap-2.5">
                          <Button
                            variant="secondary"
                            size="sm"
                            touchTarget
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
                          <Banner
                            key="login-failed"
                            tone="warn"
                            title={expired ? 'Sign-in link expired' : 'Sign-in could not be completed'}
                          >
                            <div className="flex flex-col gap-2">
                              <Text tone="muted">
                                {expired
                                  ? selectedEngine.id === 'agy'
                                    ? 'Antigravity sign-in links expire after 60 seconds. Start a fresh sign-in link to continue.'
                                    : 'This sign-in session expired before it was completed. Start a fresh sign-in link to continue.'
                                  : activeLogin.error ||
                                    'The sign-in process ended unexpectedly. Please try again.'}
                              </Text>
                              <div className="flex flex-wrap items-center gap-2.5">
                                <Button
                                  variant="primary"
                                  size="sm"
                                  touchTarget
                                  disabled={startingLoginId === selectedEngine.id}
                                  onClick={() => void handleStartCLILogin(selectedEngine)}
                                >
                                  {startingLoginId === selectedEngine.id
                                    ? 'Starting Sign-In…'
                                    : 'Try Again'}
                                </Button>
                              </div>
                            </div>
                          </Banner>
                        );
                      })()
                    ) : isLoginInProgress && activeLogin ? (
                      activeLoginStatus === 'starting' ||
                      (activeLoginStatus === 'pending' &&
                        !activeLogin.auth_url &&
                        !deviceCode &&
                        !activeLogin.needs_code) ? (
                        <Banner
                          tone="info"
                          role="status"
                          aria-live="polite"
                          icon={<Spinner size="sm" />}
                        >
                          Preparing sign-in link…
                        </Banner>
                      ) : activeLoginStatus === 'completing' ||
                        activeLoginStatus === 'verifying' ||
                        (!activeLogin.needs_code && !activeLogin.auth_url && !deviceCode) ? (
                        <Banner
                          tone="info"
                          role="status"
                          aria-live="polite"
                          icon={<Spinner size="sm" />}
                        >
                          Verifying and saving credentials…
                        </Banner>
                      ) : activeLogin.needs_code ? (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          {activeLogin.auth_url ? (
                            <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                              <IconBadge
                                size="sm"
                                tone={openedAuthPage ? 'ok' : 'accent'}
                                aria-hidden="true"
                              >
                                {openedAuthPage ? (
                                  <Icon name="check" size={14} />
                                ) : (
                                  <Text as="span" size="xs" weight="bold" tone="accent" tabular>1</Text>
                                )}
                              </IconBadge>
                              <div className="flex min-w-0 flex-1 flex-col gap-2">
                                <Text tone="muted">
                                  Open the sign-in page and approve access in the new tab.
                                </Text>
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <Button
                                    size="sm"
                                    touchTarget
                                    variant={openedAuthPage ? 'secondary' : 'primary'}
                                    nativeButton={false}
                                    role="link"
                                    render={
                                      <a
                                        href={activeLogin.auth_url}
                                        target="_blank"
                                        rel="noopener noreferrer"
                                        onClick={() => setOpenedAuthPage(true)}
                                      />
                                    }
                                  >
                                    Open Sign-In Page
                                    <Icon name="arrow-up-right" size={14} />
                                  </Button>
                                </div>
                              </div>
                            </li>
                          ) : null}
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <IconBadge
                              size="sm"
                              tone={openedAuthPage || !activeLogin.auth_url ? 'accent' : 'neutral'}
                              aria-hidden="true"
                            >
                              <Text as="span" size="xs" weight="bold" tone={openedAuthPage || !activeLogin.auth_url ? 'accent' : 'muted'} tabular>
                                {activeLogin.auth_url ? '2' : '1'}
                              </Text>
                            </IconBadge>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <Text tone="muted">
                                Copy the authorization code shown after signing in and paste it here:
                              </Text>
                              <form
                                className="flex flex-col gap-3"
                                onSubmit={(e) => void handleSubmitLoginCode(e, activeLogin.id)}
                              >
                                <Field.Root className="gap-1.5">
                                  <Field.Label htmlFor={`code-${selectedEngine.id}`}>
                                    Authorization Code
                                  </Field.Label>
                                  <div className="flex flex-col gap-2 sm:flex-row sm:items-stretch">
                                    <Field.Control
                                      ref={codeInputRef}
                                      id={`code-${selectedEngine.id}`}
                                      type="text"
                                      className="min-w-0 sm:flex-1"
                                      value={loginCode}
                                      onChange={(e) => setLoginCode(e.target.value)}
                                      placeholder="Paste the authorization code from the sign-in tab"
                                      autoComplete="off"
                                    />
                                    <Button
                                      type="submit"
                                      touchTarget
                                      variant={openedAuthPage || !activeLogin.auth_url ? 'primary' : 'secondary'}
                                      disabled={submittingCode || !loginCode.trim()}
                                    >
                                      {submittingCode ? 'Submitting…' : 'Submit Code'}
                                    </Button>
                                  </div>
                                </Field.Root>
                              </form>
                            </div>
                          </li>
                        </ol>
                      ) : deviceCode ? (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <IconBadge
                              size="sm"
                              tone={copiedDeviceStep ? 'ok' : 'accent'}
                              aria-hidden="true"
                            >
                              {copiedDeviceStep ? (
                                <Icon name="check" size={14} />
                              ) : (
                                <Text as="span" size="xs" weight="bold" tone="accent" tabular>1</Text>
                              )}
                            </IconBadge>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <Text tone="muted">
                                Copy this one-time code:
                              </Text>
                              <div className="flex min-w-0 flex-row flex-wrap items-center justify-between gap-2 border-y border-border py-2.5">
                                <span className="min-w-0 break-all">
                                  <InlineCode>{deviceCode}</InlineCode>
                                </span>
                                <CopyButton
                                  value={deviceCode}
                                  label="Copy Code"
                                  copiedLabel="Copied"
                                  failedLabel="Copy Code"
                                  resetDelay={1500}
                                  touchTarget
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
                            <IconBadge
                              size="sm"
                              tone={copiedDeviceStep ? 'accent' : 'neutral'}
                              aria-hidden="true"
                            >
                              <Text as="span" size="xs" weight="bold" tone={copiedDeviceStep ? 'accent' : 'muted'} tabular>2</Text>
                            </IconBadge>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <Text tone="muted">
                                Open the sign-in page and enter the code above.
                              </Text>
                              {activeLogin.auth_url ? (
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <Button
                                    size="sm"
                                    touchTarget
                                    variant="primary"
                                    nativeButton={false}
                                    role="link"
                                    render={
                                      <a
                                        href={activeLogin.auth_url}
                                        target="_blank"
                                        rel="noopener noreferrer"
                                      />
                                    }
                                  >
                                    Open Sign-In Page
                                    <Icon name="arrow-up-right" size={14} />
                                  </Button>
                                </div>
                              ) : null}
                              <Banner
                                tone="info"
                                role="status"
                                aria-live="polite"
                                icon={<Spinner size="sm" />}
                              >
                                Waiting for browser approval — updates automatically
                              </Banner>
                            </div>
                          </li>
                        </ol>
                      ) : (
                        <ol className="m-0 flex list-none flex-col gap-3.5 p-0">
                          <li className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                            <IconBadge size="sm" tone="accent" aria-hidden="true">
                              <Text as="span" size="xs" weight="bold" tone="accent" tabular>1</Text>
                            </IconBadge>
                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                              <Text tone="muted">
                                Open the sign-in page and approve access in the new tab.
                              </Text>
                              {activeLogin.auth_url ? (
                                <div className="flex flex-wrap items-center gap-2.5">
                                  <Button
                                    size="sm"
                                    touchTarget
                                    variant="primary"
                                    nativeButton={false}
                                    role="link"
                                    render={
                                      <a
                                        href={activeLogin.auth_url}
                                        target="_blank"
                                        rel="noopener noreferrer"
                                      />
                                    }
                                  >
                                    Open Sign-In Page
                                    <Icon name="arrow-up-right" size={14} />
                                  </Button>
                                </div>
                              ) : null}
                              <Banner
                                tone="info"
                                role="status"
                                aria-live="polite"
                                icon={<Spinner size="sm" />}
                              >
                                Waiting for browser approval — updates automatically
                              </Banner>
                            </div>
                          </li>
                        </ol>
                      )
                    ) : (
                      <>
                        <Text tone="muted">
                          Sign in directly in your browser. Your credentials are saved securely and
                          never shown again.
                        </Text>
                        <div className="flex flex-wrap items-center gap-2.5">
                          <Button
                            variant="primary"
                            touchTarget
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
                  <Accordion.Root
                    key={selectedEngine.id}
                    defaultValue={!supportsBrowserLogin ? ['manual-credential'] : []}
                  >
                    <Accordion.Item value="manual-credential">
                      <Accordion.Header>
                        <Accordion.Trigger>Or paste credential manually</Accordion.Trigger>
                      </Accordion.Header>
                      <Accordion.Panel keepMounted>
                        <form className="mt-3 flex flex-col gap-3" onSubmit={handleManualFormSubmit}>
                          {selectedEngine.secret_keys.map((key) => {
                            const label = formatSecretKeyLabel(key);
                            return (
                              <Field.Root key={key} className="gap-1.5">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <Field.Label htmlFor={`secret-${selectedEngine.id}-${key}`}>
                                    {label}
                                  </Field.Label>
                                  <Text as="span" size="xs" tone="muted">
                                    Saved securely
                                  </Text>
                                </div>
                                <PasswordField.Root>
                                  <PasswordField.Group>
                                    <PasswordField.Input
                                      id={`secret-${selectedEngine.id}-${key}`}
                                      value={secretInputs[key] ?? ''}
                                      onChange={(e) =>
                                        setSecretInputs((prev) => ({ ...prev, [key]: e.target.value }))
                                      }
                                      placeholder={`Enter ${label}`}
                                      autoComplete="off"
                                    />
                                    <PasswordField.Toggle />
                                  </PasswordField.Group>
                                </PasswordField.Root>
                              </Field.Root>
                            );
                          })}
                        </form>
                      </Accordion.Panel>
                    </Accordion.Item>
                  </Accordion.Root>
                ) : null}

                {selectedEngine.models.length > 0 ? (
                  <Field.Root className="gap-1.5">
                    <Field.Label htmlFor={`model-${selectedEngine.id}`}>
                      Default Model
                    </Field.Label>
                    <Select.Root
                      items={selectedEngine.models.map((m) => ({
                        value: m.id,
                        label: m.display_name,
                      }))}
                      value={selectedModels[selectedEngine.id] ?? null}
                      onValueChange={(nextModel) => {
                        if (typeof nextModel !== 'string') return;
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
                      <Select.Trigger id={`model-${selectedEngine.id}`}>
                        <Select.Value placeholder="Select a model" />
                      </Select.Trigger>
                      <Select.Portal>
                        <Select.Positioner>
                          <Select.Popup>
                            {selectedEngine.models.map((m) => (
                              <Select.Item key={m.id} value={m.id}>
                                {m.display_name}
                              </Select.Item>
                            ))}
                          </Select.Popup>
                        </Select.Positioner>
                      </Select.Portal>
                    </Select.Root>
                  </Field.Root>
                ) : null}
              </div>
            ) : null}
          </>
        )}

        <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
          <Button variant="ghost" touchTarget onClick={() => setStep(3)}>
            <Icon name="arrow-left" size={14} />
            Back
          </Button>
          <div className="flex flex-wrap items-center gap-2">
            <Tooltip.Root disabled={hasConfiguredEngine || hasPendingManualSecret}>
              <Tooltip.Trigger
                render={
                  <Button
                    variant="primary"
                    touchTarget
                    className="data-[disabled]:pointer-events-auto"
                    disabled={savingEngineId !== null || (!hasConfiguredEngine && !hasPendingManualSecret)}
                    focusableWhenDisabled={!hasConfiguredEngine && !hasPendingManualSecret}
                    onClick={() => void handleContinue()}
                  >
                    {savingEngineId !== null ? (
                      'Saving…'
                    ) : (
                      <>
                        Continue
                        <Icon name="arrow-right" size={14} />
                      </>
                    )}
                  </Button>
                }
              />
              {!hasConfiguredEngine && !hasPendingManualSecret ? (
                <Tooltip.Portal>
                  <Tooltip.Positioner>
                    <Tooltip.Popup>Configure at least one AI engine to continue</Tooltip.Popup>
                  </Tooltip.Positioner>
                </Tooltip.Portal>
              ) : null}
            </Tooltip.Root>
          </div>
        </div>
      </Card>
    </section>
  );
}
