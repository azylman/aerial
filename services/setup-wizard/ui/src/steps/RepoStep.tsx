import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { BootstrapRequest, GitHubInstallationsResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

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
  const { status, assistantName, apiClient, setStep } = useWizardStore(
    useShallow((s) => ({
      status: s.status,
      assistantName: s.assistantName,
      apiClient: s.apiClient,
      setStep: s.setStep,
    })),
  );

  const isAlreadyConnected = Boolean(
    status?.mode === 'day2' || status?.mode_info?.has_git_repository,
  );

  const [installationsData, setInstallationsData] = useState<GitHubInstallationsResponse | null>(
    null,
  );
  const [loadingInstallations, setLoadingInstallations] = useState(false);
  const [creatingManifest, setCreatingManifest] = useState(false);
  const [pendingManifest, setPendingManifest] = useState<PendingManifestForm | null>(null);
  const [repoUrl, setRepoUrl] = useState('');
  const [timezone, setTimezone] = useState('America/Los_Angeles');
  const [systemChannelId, setSystemChannelId] = useState('');
  const [bootstrapping, setBootstrapping] = useState(false);
  const [feedback, setFeedback] = useState<BannerState | null>(null);

  const manifestFormRef = useRef<HTMLFormElement | null>(null);

  useEffect(() => {
    if (isAlreadyConnected) return;

    const url = new URL(window.location.href);
    const created = url.searchParams.get('github_created') === '1';
    const installed = url.searchParams.get('github_installed') === '1';
    const rawInstallId = url.searchParams.get('installation_id');
    const parsedInstallId = rawInstallId ? Number.parseInt(rawInstallId, 10) : undefined;
    const validInstallId =
      parsedInstallId !== undefined && Number.isFinite(parsedInstallId)
        ? parsedInstallId
        : undefined;

    if (created || installed || rawInstallId !== null) {
      url.searchParams.delete('github_created');
      url.searchParams.delete('github_installed');
      url.searchParams.delete('installation_id');
      window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`);
      setFeedback({
        variant: 'success',
        message: installed
          ? 'GitHub App installed. Select your configuration repository below.'
          : 'GitHub App created. Install it on your repository or select a repo below.',
      });
    }

    async function loadInstallations() {
      setLoadingInstallations(true);
      try {
        const res = await apiClient.getGitHubInstallations(validInstallId);
        setInstallationsData(res);
        const firstRepo = res.repos[0];
        if (firstRepo?.clone_url) {
          setRepoUrl((prev) => prev || firstRepo.clone_url || '');
        }
      } catch (err: unknown) {
        setFeedback({ variant: 'error', message: formatErr(err) });
      } finally {
        setLoadingInstallations(false);
      }
    }

    void loadInstallations();
  }, [apiClient, isAlreadyConnected]);

  useEffect(() => {
    if (pendingManifest && manifestFormRef.current) {
      manifestFormRef.current.submit();
    }
  }, [pendingManifest]);

  if (isAlreadyConnected) {
    return (
      <section className="wizard-card" aria-labelledby="step-repo-heading">
        <h1 id="step-repo-heading" className="wizard-heading">
          Config Repository
        </h1>
        <p className="wizard-subtitle">
          Your GitHub configuration repository is already connected and synced.
        </p>

        <div className="repo-connected-card">
          {CONNECTED_CHECK_ICON}
          <div className="step-section">
            <strong>Configuration Repository Connected</strong>
            {status?.mode_info?.config_repo_url ? (
              <span className="repo-url-code">{status.mode_info.config_repo_url}</span>
            ) : (
              <span className="step-help">GitOps repository is active.</span>
            )}
          </div>
        </div>

        <div className="step-nav-footer">
          <button type="button" className="btn-secondary" onClick={() => setStep(2)}>
            ← Back
          </button>
          <button type="button" className="btn-primary" onClick={() => setStep(4)}>
            Continue →
          </button>
        </div>
      </section>
    );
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

  async function handleBootstrap(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmedUrl = repoUrl.trim();
    if (!trimmedUrl) {
      setFeedback({ variant: 'error', message: 'Please enter or select a repository URL.' });
      return;
    }

    setBootstrapping(true);
    setFeedback(null);
    try {
      const req: BootstrapRequest = {
        config_repo_url: trimmedUrl,
        assistant_name: assistantName,
      };
      if (timezone.trim()) req.timezone = timezone.trim();
      if (systemChannelId.trim()) req.system_channel_id = systemChannelId.trim();
      if (installationsData?.installation_id !== undefined) {
        req.github_installation_id = installationsData.installation_id;
      }

      await apiClient.bootstrap(req);
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 3: true },
      }));
      setFeedback({
        variant: 'success',
        message: 'Configuration repository linked and bootstrapped.',
      });
    } catch (err: unknown) {
      setFeedback({ variant: 'error', message: formatErr(err) });
    } finally {
      setBootstrapping(false);
    }
  }

  return (
    <section className="wizard-card" aria-labelledby="step-repo-heading">
      <h1 id="step-repo-heading" className="wizard-heading">
        Config Repository
      </h1>
      <p className="wizard-subtitle">
        Create a GitHub App and connect your private configuration repository.
      </p>

      {feedback ? (
        <StatusBanner
          variant={feedback.variant}
          message={feedback.message}
          onDismiss={() => setFeedback(null)}
        />
      ) : null}

      <div className="step-panel">
        <div className="step-panel-header">
          <h2 className="step-panel-title">1. GitHub App</h2>
          {installationsData?.configured ? (
            <span className="step-badge" data-state="ok">
              App Configured
            </span>
          ) : null}
        </div>
        <p className="step-help">
          Register a private GitHub App so your assistant can open configuration pull requests.
        </p>
        <div className="btn-row">
          <button
            type="button"
            className="btn-secondary"
            disabled={creatingManifest}
            onClick={() => void handleCreateGitHubApp()}
          >
            {creatingManifest ? 'Preparing Manifest…' : 'Create GitHub App'}
          </button>
          {installationsData?.install_url ? (
            <a
              href={installationsData.install_url}
              target="_blank"
              rel="noopener noreferrer"
              className="step-link"
            >
              Install GitHub App
            </a>
          ) : null}
          {installationsData?.template_create_url ? (
            <a
              href={installationsData.template_create_url}
              target="_blank"
              rel="noopener noreferrer"
              className="step-link"
            >
              Create Repo from Template
            </a>
          ) : null}
        </div>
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

      <form className="step-section" onSubmit={(e) => void handleBootstrap(e)}>
        {loadingInstallations ? (
          <p className="step-help" role="status">
            Loading GitHub repositories…
          </p>
        ) : null}

        {installationsData && installationsData.repos.length > 0 ? (
          <div className="form-field">
            <label htmlFor="repo-select" className="form-label">
              Select Repository
            </label>
            <select
              id="repo-select"
              className="form-select"
              value={repoUrl}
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
        ) : null}

        <div className="form-field">
          <label htmlFor="repo-url-input" className="form-label">
            Configuration Repository URL
          </label>
          <input
            id="repo-url-input"
            type="url"
            className="form-input"
            value={repoUrl}
            onChange={(e) => setRepoUrl(e.target.value)}
            placeholder="https://github.com/you/aerial-config.git"
            autoComplete="off"
          />
        </div>

        <div className="form-field">
          <label htmlFor="repo-timezone-input" className="form-label">
            Timezone
          </label>
          <input
            id="repo-timezone-input"
            type="text"
            className="form-input"
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
            placeholder="America/Los_Angeles"
          />
        </div>

        <div className="form-field">
          <label htmlFor="repo-channel-input" className="form-label">
            System Channel ID (Optional)
          </label>
          <input
            id="repo-channel-input"
            type="text"
            className="form-input"
            value={systemChannelId}
            onChange={(e) => setSystemChannelId(e.target.value)}
            placeholder="Discord channel ID for system alerts"
          />
        </div>

        <div className="step-nav-footer">
          <div className="btn-row">
            <button type="button" className="btn-secondary" onClick={() => setStep(2)}>
              ← Back
            </button>
            <button type="submit" className="btn-primary" disabled={bootstrapping}>
              {bootstrapping ? 'Bootstrapping…' : 'Link & Bootstrap'}
            </button>
          </div>
          <button type="button" className="btn-secondary" onClick={() => setStep(4)}>
            Continue →
          </button>
        </div>
      </form>
    </section>
  );
}
