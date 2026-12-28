import { Badge, Button, Card, Combobox, Field } from '@aerial/ui';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { BootstrapRequest, GitHubInstallationsResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';

const GITHUB_HERO_ICON = (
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
    <path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4" />
    <path d="M9 18c-4.51 2-5-2-7-2" />
  </svg>
);

const CONNECTED_CHECK_ICON = (
  <svg
    width="20"
    height="20"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
    className="mt-0.5 shrink-0 text-ok"
  >
    <circle cx="12" cy="12" r="9.5" />
    <path d="M8 12.3L10.8 15.1L16.5 9" />
  </svg>
);

const MINI_CHECK_ICON = (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
    className="shrink-0"
  >
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';
const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";
const LINK_BTN_SM_SECONDARY =
  'inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-border bg-surface-elevated px-3.5 text-xs font-semibold text-ink! no-underline! transition-[border-color,background-color] duration-150 ease-out hover:border-accent/60 hover:no-underline! focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none';
const LINK_BTN_SM_OK =
  'inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-ok/45 bg-ok/15 px-3.5 text-xs font-semibold text-ok! no-underline! transition-[background-color] duration-150 ease-out hover:bg-ok/25 hover:no-underline! focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none';
const COMBOBOX_INPUT_CLASS =
  'h-10 w-full min-w-0 rounded-[10px] border border-[var(--ae-hairline)] bg-surface-elevated pr-9 pl-3 text-[0.93rem] text-ink transition-[border-color] duration-150 ease-out hover:border-accent/50 focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/45 data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';
const STEP_SECTION_CLASS =
  'flex flex-col gap-2.5 border-t-[0.5px] border-[var(--ae-hairline)] first:border-t-0 first:pt-0';
const STEP_DONE_ROW_CLASS =
  'flex items-center justify-between gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-3.5 py-2.5';

interface PendingManifestForm {
  actionUrl: string;
  manifestJson: string;
}

type BootstrapState =
  | { kind: 'idle' }
  | { kind: 'running' }
  | { kind: 'done'; actions: string[] };

function formatErr(err: unknown): string {
  return (err as Error).message;
}

function buildAppSlug(assistantName: string): string {
  const slug = assistantName
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return `${slug || 'aerial'}-config-app`;
}

export default function RepoStep() {
  const { status, assistantName, timezone, discordChannelId, apiClient, setStep, refreshStatus } =
    useWizardStore(
      useShallow((s) => ({
        status: s.status,
        assistantName: s.assistantName,
        timezone: s.timezone,
        discordChannelId: s.discordChannelId,
        apiClient: s.apiClient,
        setStep: s.setStep,
        refreshStatus: s.refreshStatus,
      })),
    );

  const isAlreadyConnected = Boolean(
    status?.mode === 'day2' || status?.mode_info?.has_git_repository,
  );

  const [installationsData, setInstallationsData] = useState<GitHubInstallationsResponse | null>(
    null,
  );
  const [loadingInstallations, setLoadingInstallations] = useState(false);
  const [refreshNonce, setRefreshNonce] = useState(0);
  const [creatingManifest, setCreatingManifest] = useState(false);
  const [pendingManifest, setPendingManifest] = useState<PendingManifestForm | null>(null);
  const [repoUrl, setRepoUrl] = useState('');
  const [manualUrlOpen, setManualUrlOpen] = useState(false);
  const [bootstrapState, setBootstrapState] = useState<BootstrapState>({ kind: 'idle' });
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  const manifestFormRef = useRef<HTMLFormElement | null>(null);
  const initialParamsCheckedRef = useRef(false);
  const initialInstallIdRef = useRef<number | undefined>(undefined);
  const loadingInstallationsRef = useRef(false);
  const advanceTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (advanceTimerRef.current !== null) {
        clearTimeout(advanceTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (isAlreadyConnected) return;

    if (!initialParamsCheckedRef.current) {
      initialParamsCheckedRef.current = true;
      const url = new URL(window.location.href);
      const created = url.searchParams.get('github_created') === '1';
      const installed = url.searchParams.get('github_installed') === '1';
      const rawInstallId = url.searchParams.get('installation_id');
      const parsedInstallId = rawInstallId ? Number.parseInt(rawInstallId, 10) : undefined;
      initialInstallIdRef.current =
        parsedInstallId !== undefined && Number.isFinite(parsedInstallId)
          ? parsedInstallId
          : undefined;

      if (created || installed || rawInstallId !== null) {
        url.searchParams.delete('github_created');
        url.searchParams.delete('github_installed');
        url.searchParams.delete('installation_id');
        window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`);
      }
    }

    const installId = refreshNonce === 0 ? initialInstallIdRef.current : undefined;

    async function loadInstallations() {
      loadingInstallationsRef.current = true;
      setLoadingInstallations(true);
      try {
        const res = await apiClient.getGitHubInstallations(installId);
        setInstallationsData(res);
        const firstRepo = res.repos[0];
        if (firstRepo) {
          const firstUrl = firstRepo.clone_url ?? `https://github.com/${firstRepo.full_name}.git`;
          setRepoUrl((prev) => prev || firstUrl);
        }
      } catch (err: unknown) {
        setFeedback({ variant: 'error', message: formatErr(err) });
      } finally {
        loadingInstallationsRef.current = false;
        setLoadingInstallations(false);
      }
    }

    void loadInstallations();
  }, [apiClient, isAlreadyConnected, refreshNonce]);

  useEffect(() => {
    if (isAlreadyConnected || bootstrapState.kind !== 'idle') return;

    function handleWindowFocus() {
      if (loadingInstallationsRef.current) return;
      setRefreshNonce((n) => n + 1);
    }

    window.addEventListener('focus', handleWindowFocus);
    return () => {
      window.removeEventListener('focus', handleWindowFocus);
    };
  }, [isAlreadyConnected, bootstrapState.kind]);

  useEffect(() => {
    if (pendingManifest && manifestFormRef.current) {
      manifestFormRef.current.submit();
    }
  }, [pendingManifest]);

  if (isAlreadyConnected && bootstrapState.kind === 'idle') {
    return (
      <section aria-labelledby="step-repo-heading">
        <Card variant="glass" className={CARD_SHELL_CLASS}>
          <div className="my-2 mb-[22px] text-center">
            <div
              className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-ok/14 text-ok"
              aria-hidden="true"
            >
              {GITHUB_HERO_ICON}
            </div>
            <h1 id="step-repo-heading" className={HERO_TITLE_CLASS}>
              Connect GitHub
            </h1>
            <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
              Your private GitHub repository is already connected and syncing automatically.
            </p>
          </div>

          <div className="flex items-start gap-3 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-4 py-3.5">
            {CONNECTED_CHECK_ICON}
            <div className="flex min-w-0 flex-col gap-1">
              <strong className="text-ink">GitHub Repository Connected</strong>
              {status?.mode_info?.config_repo_url ? (
                <span className="break-all font-mono text-[0.82rem] text-ink">
                  {status.mode_info.config_repo_url}
                </span>
              ) : (
                <span className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]">
                  Automatic sync is active.
                </span>
              )}
            </div>
          </div>

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button variant="ghost" className="rounded-full" onClick={() => setStep(2)}>
              ← Back
            </Button>
            <Button variant="primary" className="rounded-full" onClick={() => setStep(4)}>
              Continue →
            </Button>
          </div>
        </Card>
      </section>
    );
  }

  function handleManualRefresh() {
    setFeedback(null);
    setRefreshNonce((n) => n + 1);
  }

  async function handleCreateGitHubApp() {
    setCreatingManifest(true);
    setFeedback(null);
    try {
      const redirectUrl = new URL('./api/github/callback', window.location.href).toString();
      const setupUrl = new URL('./api/github/setup-callback', window.location.href).toString();
      const res = await apiClient.createGitHubManifest({
        name: buildAppSlug(assistantName),
        url: window.location.origin,
        redirect_url: redirectUrl,
        setup_url: setupUrl,
        public: false,
      });
      const actionUrl = res.state
        ? `https://github.com/settings/apps/new?state=${encodeURIComponent(res.state)}`
        : 'https://github.com/settings/apps/new';
      setPendingManifest({
        actionUrl,
        manifestJson: JSON.stringify(res.manifest),
      });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setCreatingManifest(false);
    }
  }

  const appConfigured = Boolean(installationsData?.configured);

  async function handleBootstrap(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmedUrl = repoUrl.trim();
    if (!trimmedUrl) {
      setFeedback({ variant: 'error', message: 'Please enter or select a repository URL.' });
      return;
    }
    if (!appConfigured) {
      setFeedback({
        variant: 'error',
        message: 'Connect a GitHub App in Step 2 before linking your repository.',
      });
      return;
    }

    setBootstrapState({ kind: 'running' });
    setFeedback(null);
    try {
      const req: BootstrapRequest = {
        config_repo_url: trimmedUrl,
        assistant_name: assistantName,
      };
      if (timezone.trim()) req.timezone = timezone.trim();
      if (discordChannelId.trim()) req.system_channel_id = discordChannelId.trim();
      if (installationsData?.installation_id !== undefined) {
        req.github_installation_id = installationsData.installation_id;
      }

      const res = await apiClient.bootstrap(req);
      const actions: string[] = ['Connected your private repository'];
      if (res.direct_commit) {
        actions.push('Saved initial settings to your repository');
      } else if (res.identity_pr?.html_url || res.identity_pr?.url) {
        actions.push('Created initial settings update');
      } else if (res.overrides_patched) {
        actions.push('Updated your assistant settings');
      }
      if (res.identity_rule_rendered) {
        actions.push(`Configured ${assistantName} identity`);
      }

      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 3: true },
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          mode_info: {
            mode: prev.status?.mode ?? 'first_boot',
            ...prev.status?.mode_info,
            has_git_repository: true,
            config_repo_url: trimmedUrl,
          },
        },
      }));
      void refreshStatus();
      setBootstrapState({ kind: 'done', actions });
      advanceTimerRef.current = setTimeout(() => {
        advanceTimerRef.current = null;
        setStep(4);
      }, 900);
    } catch (err: unknown) {
      setBootstrapState({ kind: 'idle' });
      setFeedback({ variant: 'error', message: formatErr(err) });
    }
  }

  const templateUrl =
    installationsData?.template_create_url ||
    'https://github.com/azylman/aerial-config-example/generate';
  const reposReady = Boolean(installationsData && installationsData.repos.length > 0);
  const step3Expanded = reposReady || manualUrlOpen;

  return (
    <section aria-labelledby="step-repo-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <div
            className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
            aria-hidden="true"
          >
            {GITHUB_HERO_ICON}
          </div>
          <h1 id="step-repo-heading" className={HERO_TITLE_CLASS}>
            Connect GitHub
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            Create a private repository from{' '}
            <a
              href="https://github.com/azylman/aerial-config-example"
              target="_blank"
              rel="noopener noreferrer"
            >
              azylman/aerial-config-example
            </a>
            , connect a GitHub App, and select your repository.
          </p>
        </div>

        {pendingManifest ? (
          <form
            ref={manifestFormRef}
            method="post"
            action={pendingManifest.actionUrl}
            aria-label="GitHub App manifest submission"
          >
            <input type="hidden" name="manifest" value={pendingManifest.manifestJson} />
          </form>
        ) : null}

        <form className="flex flex-col gap-3.5" onSubmit={(e) => void handleBootstrap(e)}>
          {reposReady ? (
            <div className={STEP_DONE_ROW_CLASS}>
              <div className="flex min-w-0 items-center gap-2.5">
                <span
                  className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums"
                  aria-hidden="true"
                >
                  {MINI_CHECK_ICON}
                </span>
                <span className="text-[0.88rem] font-semibold text-ok">
                  Private repository ready
                </span>
              </div>
            </div>
          ) : (
            <div className={`${STEP_SECTION_CLASS} py-4`}>
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <span
                    className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-accent/40 bg-accent/16 text-[0.78rem] font-bold text-accent tabular-nums"
                    aria-hidden="true"
                  >
                    1
                  </span>
                  <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                    Create your private repository
                  </h2>
                </div>
              </div>
              <p className="m-0 text-[0.82rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                Your assistant&apos;s settings, persona, and schedules live here. Already have one?
                Skip to step 2.
              </p>
              <div className="flex flex-wrap items-center gap-2">
                <a
                  href={templateUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={LINK_BTN_SM_SECONDARY}
                >
                  Create Repo from Template ↗
                </a>
              </div>
            </div>
          )}

          {reposReady ? (
            <div className={STEP_DONE_ROW_CLASS}>
              <div className="flex min-w-0 items-center gap-2.5">
                <span
                  className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums"
                  aria-hidden="true"
                >
                  {MINI_CHECK_ICON}
                </span>
                <span className="text-[0.88rem] font-semibold text-ok">GitHub App connected</span>
              </div>
              {installationsData?.install_url ? (
                <a
                  href={installationsData.install_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="whitespace-nowrap text-[0.8rem] font-semibold text-[var(--ae-subtle-ink)]! no-underline! hover:text-ink! hover:underline!"
                >
                  Manage ↗
                </a>
              ) : null}
            </div>
          ) : (
            <div
              className={`${STEP_SECTION_CLASS} py-4${appConfigured ? ' border-t-ok/25' : ''}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <span
                    className={
                      appConfigured
                        ? 'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums'
                        : 'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-accent/40 bg-accent/16 text-[0.78rem] font-bold text-accent tabular-nums'
                    }
                    aria-hidden="true"
                  >
                    2
                  </span>
                  <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                    {appConfigured ? 'Install GitHub App on your repo' : 'Connect GitHub App'}
                  </h2>
                </div>
              </div>
              <p className="m-0 text-[0.82rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                {appConfigured
                  ? 'Choose "Only select repositories" and pick your private repository.'
                  : 'Grants scoped access only to your private repository.'}
              </p>
              <div className="flex flex-wrap items-center gap-2">
                {appConfigured && installationsData?.install_url ? (
                  <a
                    href={installationsData.install_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={LINK_BTN_SM_OK}
                  >
                    Install App on Repo ↗
                  </a>
                ) : (
                  <Button
                    variant="secondary"
                    size="sm"
                    className="rounded-full"
                    disabled={creatingManifest}
                    onClick={() => void handleCreateGitHubApp()}
                  >
                    {creatingManifest ? 'Preparing…' : 'Create GitHub App'}
                  </Button>
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  className="rounded-full"
                  disabled={loadingInstallations}
                  onClick={handleManualRefresh}
                >
                  Refresh
                </Button>
              </div>
            </div>
          )}

          {step3Expanded ? (
            <div
              className={`${STEP_SECTION_CLASS} py-4${bootstrapState.kind === 'done' ? ' border-t-ok/25' : ''}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <span
                    className={
                      bootstrapState.kind === 'done'
                        ? 'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums'
                        : 'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-accent/40 bg-accent/16 text-[0.78rem] font-bold text-accent tabular-nums'
                    }
                    aria-hidden="true"
                  >
                    {bootstrapState.kind === 'done' ? MINI_CHECK_ICON : '3'}
                  </span>
                  <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                    Select your repository
                  </h2>
                  {bootstrapState.kind === 'done' ? (
                    <Badge tone="ok" size="sm">
                      Connected
                    </Badge>
                  ) : null}
                </div>
                {reposReady && bootstrapState.kind === 'idle' ? (
                  <Button
                    variant="secondary"
                    size="sm"
                    className="rounded-full"
                    disabled={loadingInstallations}
                    onClick={handleManualRefresh}
                  >
                    Refresh
                  </Button>
                ) : null}
              </div>

              {loadingInstallations ? (
                <p className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]" role="status">
                  Loading GitHub repositories…
                </p>
              ) : null}

              {reposReady && installationsData ? (
                <div className="flex flex-col gap-1.5">
                  <label htmlFor="repo-select" className="text-[0.85rem] font-semibold text-ink">
                    Select Repository
                  </label>
                  <Combobox.Root
                    items={installationsData.repos.map((repo) => ({
                      value: repo.clone_url ?? `https://github.com/${repo.full_name}.git`,
                      label: repo.full_name,
                    }))}
                    value={(() => {
                      const matched = installationsData.repos.find(
                        (repo) =>
                          (repo.clone_url ?? `https://github.com/${repo.full_name}.git`) ===
                          repoUrl,
                      );
                      return matched
                        ? {
                            value:
                              matched.clone_url ?? `https://github.com/${matched.full_name}.git`,
                            label: matched.full_name,
                          }
                        : null;
                    })()}
                    isItemEqualToValue={(a, b) => a.value === b.value}
                    itemToStringLabel={(item) => item.label}
                    itemToStringValue={(item) => item.value}
                    disabled={bootstrapState.kind !== 'idle'}
                    onValueChange={(next) => {
                      if (next) {
                        setRepoUrl(next.value);
                      }
                    }}
                  >
                    <div className="relative flex w-full min-w-0 items-center">
                      <Combobox.Input
                        id="repo-select"
                        className={COMBOBOX_INPUT_CLASS}
                        placeholder="Search repositories…"
                      />
                      <Combobox.Trigger className="absolute right-1" />
                    </div>
                    <Combobox.Portal>
                      <Combobox.Positioner>
                        <Combobox.Popup>
                          <Combobox.Empty>No matching repositories</Combobox.Empty>
                          <Combobox.List>
                            {(item: { value: string; label: string }) => (
                              <Combobox.Item key={item.value} value={item}>
                                {item.label}
                              </Combobox.Item>
                            )}
                          </Combobox.List>
                        </Combobox.Popup>
                      </Combobox.Positioner>
                    </Combobox.Portal>
                  </Combobox.Root>
                </div>
              ) : (
                <Field.Root className="gap-1.5">
                  <Field.Label
                    htmlFor="repo-url-input"
                    className="text-[0.85rem] font-semibold text-ink"
                  >
                    Repository URL
                  </Field.Label>
                  <Field.Control
                    id="repo-url-input"
                    type="url"
                    className="h-auto rounded-[10px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink"
                    value={repoUrl}
                    disabled={bootstrapState.kind !== 'idle'}
                    onChange={(e) => setRepoUrl(e.target.value)}
                    placeholder="https://github.com/you/aerial-config.git"
                    autoComplete="off"
                  />
                  {manualUrlOpen && !appConfigured ? (
                    <p className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]">
                      Requires connecting a GitHub App in Step 2 to authenticate.
                    </p>
                  ) : null}
                </Field.Root>
              )}

              {bootstrapState.kind === 'running' ? (
                <div className="mt-2 text-[0.84rem] text-[var(--ae-subtle-ink)]" role="status">
                  Connecting your repository and saving initial settings…
                </div>
              ) : bootstrapState.kind === 'done' ? (
                <div className="mt-2 flex flex-col gap-2" role="status">
                  <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
                    {bootstrapState.actions.map((action) => (
                      <li
                        key={action}
                        className="flex items-center gap-2 text-[0.84rem] font-semibold text-ok"
                      >
                        {MINI_CHECK_ICON}
                        <span>{action}</span>
                      </li>
                    ))}
                  </ul>
                  <p className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]">
                    Moving to AI Engines…
                  </p>
                </div>
              ) : null}
            </div>
          ) : (
            <div className={`${STEP_SECTION_CLASS} px-4 py-3 opacity-72`}>
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <span
                    className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-border bg-surface text-[0.78rem] font-bold text-ink-muted tabular-nums"
                    aria-hidden="true"
                  >
                    3
                  </span>
                  <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                    Select your repository
                  </h2>
                </div>
                {loadingInstallations ? (
                  <span className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]" role="status">
                    Loading…
                  </span>
                ) : (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="rounded-full text-[0.78rem] text-[var(--ae-subtle-ink)]"
                    onClick={() => setManualUrlOpen(true)}
                  >
                    Enter URL manually
                  </Button>
                )}
              </div>
            </div>
          )}

          {feedback ? (
            <StatusBanner
              variant={feedback.variant}
              message={feedback.message}
              onDismiss={() => setFeedback(null)}
            />
          ) : null}

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button variant="ghost" className="rounded-full" onClick={() => setStep(2)}>
              ← Back
            </Button>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="submit"
                variant="primary"
                className="rounded-full"
                disabled={bootstrapState.kind !== 'idle'}
              >
                {bootstrapState.kind === 'running'
                  ? 'Connecting…'
                  : bootstrapState.kind === 'done'
                    ? 'Connected ✓'
                    : 'Connect & Continue →'}
              </Button>
            </div>
          </div>
        </form>
      </Card>
    </section>
  );
}
