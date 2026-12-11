import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { BootstrapRequest, GitHubInstallationsResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

const GITHUB_HERO_ICON = (
  <svg
    width="30"
    height="30"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.8"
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
    viewBox="0 0 20 20"
    fill="none"
    aria-hidden="true"
    className="repo-connected-icon"
  >
    <circle cx="10" cy="10" r="8.5" stroke="currentColor" strokeWidth="1.6" />
    <path
      d="M6.2 10.3L8.8 12.9L13.8 7.5"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

interface PendingManifestForm {
  actionUrl: string;
  manifestJson: string;
}

type BootstrapState =
  | { kind: 'idle' }
  | { kind: 'running' }
  | { kind: 'done'; actions: string[] };

const MINI_CHECK_ICON = (
  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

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
  const { status, assistantName, timezone, discordChannelId, setTimezone, apiClient, setStep, refreshStatus } =
    useWizardStore(
      useShallow((s) => ({
        status: s.status,
        assistantName: s.assistantName,
        timezone: s.timezone,
        discordChannelId: s.discordChannelId,
        setTimezone: s.setTimezone,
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
  const advanceTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const initialParamsCheckedRef = useRef(false);
  const initialInstallIdRef = useRef<number | undefined>(undefined);
  const loadingInstallationsRef = useRef(false);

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
      <section className="screen-card" aria-labelledby="step-repo-heading">
        <div className="screen-hero">
          <div className="hero-badge hero-badge-ok" aria-hidden="true">
            {GITHUB_HERO_ICON}
          </div>
          <h1 id="step-repo-heading" className="screen-title">
            Link Config Repo
          </h1>
          <p className="screen-subtitle">
            Your GitHub configuration repository is already connected and synced.
          </p>
        </div>

        <div className="repo-connected-card">
          {CONNECTED_CHECK_ICON}
          <div className="repo-connected-body">
            <strong>Configuration Repository Connected</strong>
            {status?.mode_info?.config_repo_url ? (
              <span className="repo-url-code">{status.mode_info.config_repo_url}</span>
            ) : (
              <span className="step-help">GitOps repository is active.</span>
            )}
          </div>
        </div>

        <div className="screen-footer">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(2)}>
            ← Back
          </button>
          <button type="button" className="btn btn-primary" onClick={() => setStep(4)}>
            Continue →
          </button>
        </div>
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
      const actions: string[] = ['Linked repository to cluster GitOps'];
      if (res.direct_commit) {
        actions.push('Committed initial configuration to main');
      } else if (res.identity_pr?.html_url || res.identity_pr?.url) {
        actions.push('Opened initial configuration pull request');
      } else if (res.overrides_patched) {
        actions.push('Updated cluster configuration');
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
    <section className="screen-card" aria-labelledby="step-repo-heading">
      <div className="screen-hero">
        <div className="hero-badge hero-badge-accent" aria-hidden="true">
          {GITHUB_HERO_ICON}
        </div>
        <h1 id="step-repo-heading" className="screen-title">
          Link Config Repo
        </h1>
        <p className="screen-subtitle">
          Create a private config repo from{' '}
          <a
            href="https://github.com/azylman/aerial-config-example"
            target="_blank"
            rel="noopener noreferrer"
          >
            azylman/aerial-config-example
          </a>
          , connect a GitHub App, and select your repo.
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

      <form className="form-surface" onSubmit={(e) => void handleBootstrap(e)}>
        {reposReady ? (
          <div className="gh-step-row-done">
            <div className="gh-step-row-done-main">
              <span className="gh-step-num done" aria-hidden="true">
                {MINI_CHECK_ICON}
              </span>
              <span className="gh-step-done-label">Private config repo ready</span>
            </div>
          </div>
        ) : (
          <div className="gh-step-card">
            <div className="gh-step-header">
              <div className="gh-step-title-group">
                <span className="gh-step-num" aria-hidden="true">
                  1
                </span>
                <h2 className="gh-step-title">Create your private config repo</h2>
              </div>
            </div>
            <p className="gh-step-sub">
              Your assistant&apos;s settings, persona, and schedules live here. Already have one?
              Skip to step 2.
            </p>
            <div className="gh-step-actions">
              <a
                href={templateUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="btn btn-secondary btn-sm"
              >
                Create Repo from Template ↗
              </a>
            </div>
          </div>
        )}

        {reposReady ? (
          <div className="gh-step-row-done">
            <div className="gh-step-row-done-main">
              <span className="gh-step-num done" aria-hidden="true">
                {MINI_CHECK_ICON}
              </span>
              <span className="gh-step-done-label">GitHub App connected</span>
            </div>
            {installationsData?.install_url ? (
              <a
                href={installationsData.install_url}
                target="_blank"
                rel="noopener noreferrer"
                className="gh-manage-link"
              >
                Manage ↗
              </a>
            ) : null}
          </div>
        ) : (
          <div className={`gh-step-card${appConfigured ? ' done' : ''}`}>
            <div className="gh-step-header">
              <div className="gh-step-title-group">
                <span className={`gh-step-num${appConfigured ? ' done' : ''}`} aria-hidden="true">
                  2
                </span>
                <h2 className="gh-step-title">
                  {appConfigured ? 'Install GitHub App on your repo' : 'Connect GitHub App'}
                </h2>
              </div>
            </div>
            <p className="gh-step-sub">
              {appConfigured
                ? 'Choose "Only select repositories" and pick your private config repo.'
                : 'Grants scoped access only to your config repo.'}
            </p>
            <div className="gh-step-actions">
              {appConfigured && installationsData?.install_url ? (
                <a
                  href={installationsData.install_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="btn btn-ok btn-sm"
                >
                  Install App on Repo ↗
                </a>
              ) : (
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={creatingManifest}
                  onClick={() => void handleCreateGitHubApp()}
                >
                  {creatingManifest ? 'Preparing…' : 'Create GitHub App'}
                </button>
              )}
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={loadingInstallations}
                onClick={handleManualRefresh}
              >
                Refresh
              </button>
            </div>
          </div>
        )}

        {step3Expanded ? (
          <div className={`gh-step-card${bootstrapState.kind === 'done' ? ' done' : ''}`}>
            <div className="gh-step-header">
              <div className="gh-step-title-group">
                <span
                  className={`gh-step-num${bootstrapState.kind === 'done' ? ' done' : ''}`}
                  aria-hidden="true"
                >
                  {bootstrapState.kind === 'done' ? MINI_CHECK_ICON : '3'}
                </span>
                <h2 className="gh-step-title">Select your config repo</h2>
                {bootstrapState.kind === 'done' ? (
                  <span className="badge badge-ok">Connected</span>
                ) : null}
              </div>
              {reposReady && bootstrapState.kind === 'idle' ? (
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={loadingInstallations}
                  onClick={handleManualRefresh}
                >
                  Refresh
                </button>
              ) : null}
            </div>

            {loadingInstallations ? (
              <p className="step-help" role="status">
                Loading GitHub repositories…
              </p>
            ) : null}

            {reposReady && installationsData ? (
              <div className="field">
                <label htmlFor="repo-select">Select Repository</label>
                <select
                  id="repo-select"
                  value={repoUrl}
                  disabled={bootstrapState.kind !== 'idle'}
                  onChange={(e) => setRepoUrl(e.target.value)}
                >
                  {installationsData.repos.map((repo) => {
                    const value = repo.clone_url ?? `https://github.com/${repo.full_name}.git`;
                    return (
                      <option key={repo.full_name} value={value}>
                        {repo.full_name}
                      </option>
                    );
                  })}
                </select>
              </div>
            ) : (
              <div className="field">
                <label htmlFor="repo-url-input">Config Repo URL</label>
                <input
                  id="repo-url-input"
                  type="url"
                  value={repoUrl}
                  disabled={bootstrapState.kind !== 'idle'}
                  onChange={(e) => setRepoUrl(e.target.value)}
                  placeholder="https://github.com/you/aerial-config.git"
                  autoComplete="off"
                />
                {manualUrlOpen && !appConfigured ? (
                  <p className="step-help">
                    Requires connecting a GitHub App in Step 2 to authenticate.
                  </p>
                ) : null}
              </div>
            )}

            {bootstrapState.kind === 'running' ? (
              <div className="repo-bootstrap-status" role="status">
                Linking repository, writing initial configuration, and starting GitOps sync…
              </div>
            ) : bootstrapState.kind === 'done' ? (
              <div className="repo-bootstrap-done" role="status">
                <ul className="repo-actions-list">
                  {bootstrapState.actions.map((action) => (
                    <li key={action} className="repo-action-item">
                      {MINI_CHECK_ICON}
                      <span>{action}</span>
                    </li>
                  ))}
                </ul>
                <p className="step-help">Moving to AI Engines…</p>
              </div>
            ) : null}
          </div>
        ) : (
          <div className="gh-step-card gh-step-collapsed">
            <div className="gh-step-header">
              <div className="gh-step-title-group">
                <span className="gh-step-num gh-step-num-muted" aria-hidden="true">
                  3
                </span>
                <h2 className="gh-step-title">Select your config repo</h2>
              </div>
              {loadingInstallations ? (
                <span className="step-help" role="status">
                  Loading…
                </span>
              ) : (
                <button
                  type="button"
                  className="text-link-btn gh-manual-link"
                  onClick={() => setManualUrlOpen(true)}
                >
                  Enter URL manually
                </button>
              )}
            </div>
          </div>
        )}

        <details className="advanced-disclosure">
          <summary>Advanced · {timezone || 'America/Los_Angeles'}</summary>
          <div className="advanced-body">
            <div className="field">
              <label htmlFor="repo-timezone-input">Timezone</label>
              <input
                id="repo-timezone-input"
                type="text"
                value={timezone}
                onChange={(e) => setTimezone(e.target.value)}
                placeholder="America/Los_Angeles"
              />
            </div>
          </div>
        </details>

        {feedback ? (
          <StatusBanner
            variant={feedback.variant}
            message={feedback.message}
            onDismiss={() => setFeedback(null)}
          />
        ) : null}

        <div className="screen-footer">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(2)}>
            ← Back
          </button>
          <div className="footer-right">
            <button
              type="submit"
              className="btn btn-primary"
              disabled={bootstrapState.kind !== 'idle'}
            >
              {bootstrapState.kind === 'running'
                ? 'Connecting…'
                : bootstrapState.kind === 'done'
                  ? 'Connected ✓'
                  : 'Connect & Continue →'}
            </button>
          </div>
        </div>
      </form>
    </section>
  );
}
