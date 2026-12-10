import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import { deriveCompletedSteps, useWizardStore } from '../store/wizardStore';
import RepoStep from './RepoStep';

describe('RepoStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.history.replaceState(null, '', '/setup/?step=3');
    useWizardStore.setState({
      view: { kind: 'ready' },
      status: { mode: 'first_boot' },
      currentStep: 3,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      selectedAddons: [],
      theme: 'dark',
      banner: null,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders connected card in day2 mode without calling first-boot endpoints', () => {
    const fetchMock = vi.fn<typeof fetch>();
    useWizardStore.setState({
      status: {
        mode: 'day2',
        mode_info: {
          mode: 'day2',
          has_git_repository: true,
          config_repo_url: 'https://github.com/alice/aerial-config.git',
        },
      },
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    expect(screen.getByRole('heading', { name: 'Link Config Repo' })).toBeTruthy();
    expect(screen.getByText('Configuration Repository Connected')).toBeTruthy();
    expect(screen.getByText('https://github.com/alice/aerial-config.git')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Connect GitHub App' })).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(2);

    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('renders fallback text in day2 mode when config_repo_url is absent', () => {
    useWizardStore.setState({
      status: { mode: 'day2', mode_info: { mode: 'day2', has_git_repository: true } },
    });
    render(<RepoStep />);
    expect(screen.getByText('GitOps repository is active.')).toBeTruthy();
  });

  it('handles github_created=1 query param, repo select dropdown, dismiss, and nav buttons', async () => {
    window.history.replaceState(null, '', '/setup/?step=3&github_created=1');
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          configured: true,
          template_create_url: '',
          installations: [],
          repos: [
            {
              owner: 'alice',
              name: 'repo-one',
              full_name: 'alice/repo-one',
            },
            {
              owner: 'alice',
              name: 'repo-two',
              full_name: 'alice/repo-two',
              clone_url: 'https://github.com/alice/repo-two.git',
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    expect(
      screen.getByText(
        'GitHub App created. Install it on your repository or select a repo below.',
      ),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));

    await waitFor(() => {
      expect(screen.getByLabelText('Select Repository')).toBeTruthy();
    });
    expect(screen.queryByLabelText('Config Repo URL')).toBeNull();
    const repoSelect = screen.getByLabelText('Select Repository') as HTMLSelectElement;
    expect(repoSelect.value).toBe('https://github.com/alice/repo-one.git');
    fireEvent.change(repoSelect, {
      target: { value: 'https://github.com/alice/repo-two.git' },
    });
    expect(repoSelect.value).toBe('https://github.com/alice/repo-two.git');

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(2);
    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('handles GitHub callback query params, subpath manifest creation, and bootstrap', async () => {
    window.history.replaceState(
      null,
      '',
      '/setup/?step=3&github_installed=1&installation_id=42',
    );
    const submitSpy = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({
            configured: true,
            installation_id: 42,
            install_url: 'https://github.com/apps/aerial-config-app/installations/new',
            template_create_url: 'https://github.com/azylman/aerial-config-example/generate',
            installations: [{ id: 42, account: 'alice' }],
            repos: [
              {
                owner: 'alice',
                name: 'aerial-config',
                full_name: 'alice/aerial-config',
                clone_url: 'https://github.com/alice/aerial-config.git',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/github/manifest')) {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        expect(body['redirect_url']).toBe('http://localhost:3000/setup/api/github/callback');
        expect(body['setup_url']).toBe('http://localhost:3000/setup/api/github/setup-callback');
        return new Response(JSON.stringify({ name: 'aerial-config-app' }), {
          status: 200,
          headers: {
            'Content-Type': 'application/json',
            'X-Aerial-Manifest-State': 'state-xyz',
          },
        });
      }
      if (url.includes('/bootstrap')) {
        return new Response(
          JSON.stringify({
            bootstrapped: true,
            direct_commit: true,
            identity_rule_rendered: true,
          }),
          {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    expect(window.location.search).toBe('?step=3');
    expect(
      screen.getByText('GitHub App installed. Select your configuration repository below.'),
    ).toBeTruthy();

    await waitFor(() => {
      expect(screen.getByText('App Configured')).toBeTruthy();
    });
    expect(screen.getByRole('link', { name: 'Install App on Repo ↗' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Create Repo from Template ↗' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Connect GitHub App' }));
    await waitFor(() => {
      expect(submitSpy).toHaveBeenCalledTimes(1);
    });
    const manifestForm = screen.getByRole('form', { name: 'GitHub App manifest submission' });
    expect(manifestForm.getAttribute('action')).toBe(
      'https://github.com/settings/apps/new?state=state-xyz',
    );

    useWizardStore.setState({ discordChannelId: '999' });
    fireEvent.change(screen.getByLabelText('Timezone'), { target: { value: 'UTC' } });
    expect(screen.queryByLabelText('System Channel ID (Optional)')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));

    await waitFor(() => {
      expect(screen.getByText('Linked repository to cluster GitOps')).toBeTruthy();
    });
    expect(screen.getByText('Committed initial configuration to main')).toBeTruthy();
    expect(screen.getByText('Configured Aerial identity')).toBeTruthy();
    expect(screen.getByText('Connected')).toBeTruthy();
    expect(screen.getByText('Moving to AI Engines…')).toBeTruthy();
    expect(useWizardStore.getState().completedSteps[3]).toBe(true);

    await waitFor(
      () => {
        expect(useWizardStore.getState().currentStep).toBe(4);
      },
      { timeout: 2000 },
    );

    submitSpy.mockRestore();
  });

  it('surfaces errors on installations load, manifest creation, empty URL, and bootstrap failure', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(JSON.stringify({ error: 'installations unavailable' }), {
          status: 500,
        });
      }
      if (url.includes('/github/manifest')) {
        return new Response(JSON.stringify({ error: 'manifest rejected' }), { status: 403 });
      }
      return new Response(JSON.stringify({ error: 'bootstrap failed' }), { status: 500 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    await waitFor(() => {
      expect(screen.getByText('installations unavailable')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect GitHub App' }));
    await waitFor(() => {
      expect(screen.getByText('manifest rejected')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));
    expect(screen.getByText('Please enter or select a repository URL.')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Config Repo URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));

    await waitFor(() => {
      expect(screen.getByText('bootstrap failed')).toBeTruthy();
    });
  });

  it('shows loading states when preparing manifest and bootstrapping', async () => {
    let release!: () => void;
    const gate = () =>
      new Promise<void>((resolve) => {
        release = resolve;
      });
    const submitSpy = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});

    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: false, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      await gate();
      if (url.includes('/github/manifest')) {
        return new Response(JSON.stringify({ name: 'app' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({ bootstrapped: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Connect GitHub App' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect GitHub App' }));
    expect(screen.getByRole('button', { name: 'Preparing Manifest…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(submitSpy).toHaveBeenCalledTimes(1);
    });

    fireEvent.change(screen.getByLabelText('Config Repo URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));
    expect(screen.getByRole('button', { name: 'Connecting…' })).toBeTruthy();
    expect(
      screen.getByText('Linking repository, writing initial configuration, and starting GitOps sync…'),
    ).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByText('Linked repository to cluster GitOps')).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: 'Connected ✓' })).toBeTruthy();

    submitSpy.mockRestore();
  });

  it('reports PR creation and overrides_patched action variants on bootstrap', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: true, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          bootstrapped: true,
          identity_pr: { html_url: 'https://github.com/alice/aerial-config/pull/1' },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Config Repo URL')).toBeTruthy();
    });
    fireEvent.change(screen.getByLabelText('Config Repo URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));

    await waitFor(() => {
      expect(screen.getByText('Opened initial configuration pull request')).toBeTruthy();
    });

    cleanup();
    const fetchMock2 = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: true, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ bootstrapped: true, overrides_patched: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock2 }));

    render(<RepoStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Config Repo URL')).toBeTruthy();
    });
    fireEvent.change(screen.getByLabelText('Config Repo URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue →' }));

    await waitFor(() => {
      expect(screen.getByText('Updated cluster configuration')).toBeTruthy();
    });
  });
});
