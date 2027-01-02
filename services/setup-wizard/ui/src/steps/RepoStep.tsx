import { Badge, Banner, Button, Card, Combobox, Field, Heading, Icon, IconBadge, Link, Text } from '@aerial/ui';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { BootstrapRequest, GitHubInstallationsResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';

const GITHUB_HERO_ICON = <Icon name="code" size={18} />;

const CONNECTED_CHECK_ICON = <Icon name="check-circle" size={16} />;

const MINI_CHECK_ICON = <Icon name="check" size={15} />;

const CARD_SHELL_CLASS = 'w-full';
const STEP_SECTION_CLASS =
  'flex flex-col gap-2.5 border-t border-border first:border-t-0 first:pt-0';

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
        <Card className={CARD_SHELL_CLASS}>
          <div className="my-2 mb-5 text-center">
            <IconBadge size="md" tone="ok" className="mx-auto mb-4 flex" aria-hidden="true">
              {GITHUB_HERO_ICON}
            </IconBadge>
            <Heading level={1} id="step-repo-heading" className="mb-3">
              Connect GitHub
            </Heading>
            <Text size="base" tone="muted" className="mx-auto max-w-lg">
              Your private GitHub repository is already connected and syncing automatically.
            </Text>
          </div>

          <Banner
            tone="ok"
            role="status"
            icon={CONNECTED_CHECK_ICON}
            title="GitHub Repository Connected"
          >
            {status?.mode_info?.config_repo_url ? (
              <Text as="span" mono className="break-all">
                {status.mode_info.config_repo_url}
              </Text>
            ) : (
              <Text as="span" tone="muted">
                Automatic sync is active.
              </Text>
            )}
          </Banner>

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button variant="ghost" onClick={() => setStep(2)}>
              <Icon name="arrow-left" size={14} />
              Back
            </Button>
            <Button variant="primary" onClick={() => setStep(4)}>
              Continue
              <Icon name="arrow-right" size={14} />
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
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          <IconBadge size="md" tone="accent" className="mx-auto mb-4 flex" aria-hidden="true">
            {GITHUB_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-repo-heading" className="mb-3">
            Connect GitHub
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            Create a private repository from{' '}
            <Link href="https://github.com/azylman/aerial-config-example" external>
              azylman/aerial-config-example
            </Link>
            , connect a GitHub App, and select your repository.
          </Text>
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
            <Banner tone="ok" role="status" icon={MINI_CHECK_ICON}>
              <Text as="span" weight="semibold" tone="ok">Private repository ready</Text>
            </Banner>
          ) : (
            <div className={`${STEP_SECTION_CLASS} py-4`}>
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <IconBadge size="sm" tone="accent" aria-hidden="true">
                    <Text as="span" size="xs" weight="bold" tone="accent" tabular>1</Text>
                  </IconBadge>
                  <Heading level={2} size="md">
                    Create your private repository
                  </Heading>
                </div>
              </div>
              <Text tone="muted">
                Your assistant&apos;s settings, persona, and schedules live here. Already have one?
                Skip to step 2.
              </Text>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  touchTarget
                  nativeButton={false}
                  role="link"
                  render={
                    <a
                      href={templateUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                    />
                  }
                >
                  Create Repo from Template
                  <Icon name="arrow-up-right" size={14} />
                </Button>
              </div>
            </div>
          )}

          {reposReady ? (
            <Banner
              tone="ok"
              role="status"
              icon={MINI_CHECK_ICON}
              {...(installationsData?.install_url
                ? {
                    action: (
                      <Text as="span" weight="semibold" className="whitespace-nowrap">
                        <Link
                          href={installationsData.install_url}
                          variant="subtle"
                          external
                          className="inline-flex items-center gap-1"
                        >
                          Manage
                          <Icon name="arrow-up-right" size={14} />
                        </Link>
                      </Text>
                    ),
                  }
                : {})}
            >
              <Text as="span" weight="semibold" tone="ok">GitHub App connected</Text>
            </Banner>
          ) : (
            <div
              className={`${STEP_SECTION_CLASS} py-4${appConfigured ? ' border-t-ok-border' : ''}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <IconBadge size="sm" tone={appConfigured ? 'ok' : 'accent'} aria-hidden="true">
                    <Text as="span" size="xs" weight="bold" tone={appConfigured ? 'ok' : 'accent'} tabular>2</Text>
                  </IconBadge>
                  <Heading level={2} size="md">
                    {appConfigured ? 'Install GitHub App on your repo' : 'Connect GitHub App'}
                  </Heading>
                </div>
              </div>
              <Text tone="muted">
                {appConfigured
                  ? 'Choose "Only select repositories" and pick your private repository.'
                  : 'Grants scoped access only to your private repository.'}
              </Text>
              <div className="flex flex-wrap items-center gap-2">
                {appConfigured && installationsData?.install_url ? (
                  <Button
                    variant="secondary"
                    size="sm"
                    touchTarget
                    nativeButton={false}
                    role="link"
                    render={
                      <a
                        href={installationsData.install_url}
                        target="_blank"
                        rel="noopener noreferrer"
                      />
                    }
                  >
                    Install App on Repo
                    <Icon name="arrow-up-right" size={14} />
                  </Button>
                ) : (
                  <Button
                    variant="secondary"
                    size="sm"
                    touchTarget
                    disabled={creatingManifest}
                    onClick={() => void handleCreateGitHubApp()}
                  >
                    {creatingManifest ? 'Preparing…' : 'Create GitHub App'}
                  </Button>
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  touchTarget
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
              className={`${STEP_SECTION_CLASS} py-4${bootstrapState.kind === 'done' ? ' border-t-ok-border' : ''}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <IconBadge
                    size="sm"
                    tone={bootstrapState.kind === 'done' ? 'ok' : 'accent'}
                    aria-hidden="true"
                  >
                    {bootstrapState.kind === 'done' ? (
                      MINI_CHECK_ICON
                    ) : (
                      <Text as="span" size="xs" weight="bold" tone="accent" tabular>3</Text>
                    )}
                  </IconBadge>
                  <Heading level={2} size="md">
                    Select your repository
                  </Heading>
                  {bootstrapState.kind === 'done' ? (
                    <Badge tone="ok">
                      Connected
                    </Badge>
                  ) : null}
                </div>
                {reposReady && bootstrapState.kind === 'idle' ? (
                  <Button
                    variant="secondary"
                    size="sm"
                    touchTarget
                    disabled={loadingInstallations}
                    onClick={handleManualRefresh}
                  >
                    Refresh
                  </Button>
                ) : null}
              </div>

              {loadingInstallations ? (
                <Text tone="muted" role="status" aria-live="polite">
                  Loading GitHub repositories…
                </Text>
              ) : null}

              {reposReady && installationsData ? (
                <div className="flex flex-col gap-1.5">
                  <Field.Root className="gap-0">
                    <Field.Label htmlFor="repo-select">
                      Select Repository
                    </Field.Label>
                  </Field.Root>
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
                        placeholder="Search repositories…"
                      />
                      <div className="absolute right-0.5">
                        <Combobox.Trigger
                          aria-label="Toggle repository list"
                          render={<Button iconOnly variant="ghost" size="sm" touchTarget aria-label="Toggle repository list" />}
                        >
                          <Icon name="chevron-down" size={16} />
                        </Combobox.Trigger>
                      </div>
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
                  <Field.Label htmlFor="repo-url-input">
                    Repository URL
                  </Field.Label>
                  <Field.Control
                    id="repo-url-input"
                    type="url"
                    value={repoUrl}
                    disabled={bootstrapState.kind !== 'idle'}
                    onChange={(e) => setRepoUrl(e.target.value)}
                    placeholder="https://github.com/you/aerial-config.git"
                    autoComplete="off"
                  />
                  {manualUrlOpen && !appConfigured ? (
                    <Field.Description>
                      Requires connecting a GitHub App in Step 2 to authenticate.
                    </Field.Description>
                  ) : null}
                </Field.Root>
              )}

              {bootstrapState.kind === 'running' ? (
                <Text tone="muted" role="status" aria-live="polite" className="mt-2">
                  Connecting your repository and saving initial settings…
                </Text>
              ) : bootstrapState.kind === 'done' ? (
                <div className="mt-2 flex flex-col gap-2" role="status" aria-live="polite">
                  <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
                    {bootstrapState.actions.map((action) => (
                      <li key={action} className="flex min-w-0 items-center gap-2">
                        <Text as="span" tone="ok" className="inline-flex shrink-0" aria-hidden="true">
                          {MINI_CHECK_ICON}
                        </Text>
                        <Text as="span" weight="semibold" tone="ok" className="min-w-0 break-words">
                          {action}
                        </Text>
                      </li>
                    ))}
                  </ul>
                  <Text tone="muted">
                    Moving to AI Engines…
                  </Text>
                </div>
              ) : null}
            </div>
          ) : (
            <div className={`${STEP_SECTION_CLASS} px-4 py-3`}>
              <div className="flex flex-wrap items-center justify-between gap-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                  <IconBadge size="sm" tone="neutral" aria-hidden="true">
                    <Text as="span" size="xs" weight="bold" tone="muted" tabular>3</Text>
                  </IconBadge>
                  <Heading level={2} size="md" tone="muted">
                    Select your repository
                  </Heading>
                </div>
                {loadingInstallations ? (
                  <Text as="span" tone="muted" role="status" aria-live="polite">
                    Loading…
                  </Text>
                ) : (
                  <Button
                    variant="ghost"
                    size="sm"
                    touchTarget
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
            <Button variant="ghost" onClick={() => setStep(2)}>
              <Icon name="arrow-left" size={14} />
              Back
            </Button>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="submit"
                variant="primary"
                disabled={bootstrapState.kind !== 'idle'}
              >
                {bootstrapState.kind === 'running' ? (
                  'Connecting…'
                ) : bootstrapState.kind === 'done' ? (
                  <>
                    Connected
                    <Icon name="check" size={14} />
                  </>
                ) : (
                  <>
                    Connect &amp; Continue
                    <Icon name="arrow-right" size={14} />
                  </>
                )}
              </Button>
            </div>
          </div>
        </form>
      </Card>
    </section>
  );
}
