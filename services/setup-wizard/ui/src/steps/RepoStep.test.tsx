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

    expect(screen.getByRole('heading', { name: 'Connect GitHub' })).toBeTruthy();
    expect(screen.getByText('GitHub Repository Connected')).toBeTruthy();
    expect(screen.getByText('https://github.com/alice/aerial-config.git')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Create GitHub App' })).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(2);

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('renders fallback text in day2 mode when config_repo_url is absent', () => {
    useWizardStore.setState({
      status: { mode: 'day2', mode_info: { mode: 'day2', has_git_repository: true } },
    });
    render(<RepoStep />);
    expect(screen.getByText('Automatic sync is active.')).toBeTruthy();
  });

  it('collapses Steps 1 and 2 into green rows once repos appear and strips callback query params without a banner', async () => {
    window.history.replaceState(null, '', '/setup/?step=3&github_created=1');
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          configured: true,
          install_url: 'https://github.com/apps/aerial-config-app/installations/new',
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

    expect(window.location.search).toBe('?step=3');
    expect(
      screen.queryByText(
        'GitHub App created. Install it on your repository or select a repo below.',
      ),
    ).toBeNull();

    await waitFor(() => {
      expect(screen.getByLabelText('Select Repository')).toBeTruthy();
    });
    expect(screen.getByText('Private repository ready')).toBeTruthy();
    expect(screen.getByText('GitHub App connected')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Manage' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Create Repo from Template' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Create GitHub App' })).toBeNull();
    expect(screen.queryByLabelText('Repository URL')).toBeNull();

    const repoSelect = screen.getByLabelText('Select Repository') as HTMLSelectElement;
    expect(repoSelect.value).toBe('alice/repo-one');
    const repoToggle = await screen.findByRole('button', { name: 'Toggle repository list' });
    expect(repoToggle.getAttribute('data-touch-target')).toBe('true');
    expect(repoToggle.className).toContain('after:min-h-12');
    expect(repoToggle.className).toContain('after:min-w-12');
    fireEvent.click(repoToggle);
    fireEvent.click(await screen.findByRole('option', { name: 'alice/repo-two' }));
    expect(repoSelect.value).toBe('alice/repo-two');

    expect(screen.queryByRole('button', { name: /skip for now/i })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(2);
  });

  it('shows Install App on Repo as the single active button after App creation before install', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          configured: true,
          install_url: 'https://github.com/apps/aerial-config-app/installations/new',
          template_create_url: 'https://github.com/azylman/aerial-config-example/generate',
          installations: [],
          repos: [],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);

    await waitFor(() => {
      const installLink = screen.getByRole('link', { name: 'Install App on Repo' });
      expect(installLink).toBeTruthy();
      expect(installLink.getAttribute('href')).toBe(
        'https://github.com/apps/aerial-config-app/installations/new',
      );
    });
    expect(screen.queryByRole('button', { name: 'Create GitHub App' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Create Repo from Template' })).toBeTruthy();
    expect(screen.queryByLabelText('Repository URL')).toBeNull();
    expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
  });

  it('handles GitHub callback query params, bootstrap actions, and auto-advance', async () => {
    window.history.replaceState(
      null,
      '',
      '/setup/?step=3&github_installed=1&installation_id=42',
    );

    const fetchMock = vi.fn<typeof fetch>(async (input) => {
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
      screen.queryByText('GitHub App installed. Select your configuration repository below.'),
    ).toBeNull();

    await waitFor(() => {
      expect(screen.getByText('GitHub App connected')).toBeTruthy();
    });
    expect(screen.getByRole('link', { name: 'Manage' })).toBeTruthy();

    useWizardStore.setState({ discordChannelId: '999', timezone: 'UTC' });
    expect(screen.queryByLabelText('System Channel ID (Optional)')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    await waitFor(() => {
      expect(screen.getByText('Connected your private repository')).toBeTruthy();
    });
    expect(screen.getByText('Saved initial settings to your repository')).toBeTruthy();
    expect(screen.getByText('Configured Aerial identity')).toBeTruthy();
    expect(screen.getByText('Connected', { selector: '[data-tone="ok"]' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Connected' })).toBeTruthy();
    expect(screen.getByText('Moving to AI Engines…')).toBeTruthy();
    expect(useWizardStore.getState().completedSteps[3]).toBe(true);

    await waitFor(
      () => {
        expect(useWizardStore.getState().currentStep).toBe(4);
      },
      { timeout: 2000 },
    );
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

    fireEvent.click(screen.getByRole('button', { name: 'Create GitHub App' }));
    await waitFor(() => {
      expect(screen.getByText('manifest rejected')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));
    expect(screen.getByText('Please enter or select a repository URL.')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    expect(
      screen.getByText('Requires connecting a GitHub App in Step 2 to authenticate.'),
    ).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    expect(
      screen.getByText('Connect a GitHub App in Step 2 before linking your repository.'),
    ).toBeTruthy();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes('/bootstrap'))).toBe(false);

    // When GitHub App is configured, bootstrap failure surfaces the backend error.
    cleanup();
    const fetchMockConfigured = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: true, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ error: 'bootstrap failed' }), { status: 500 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMockConfigured }));
    render(<RepoStep />);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    await waitFor(() => {
      expect(screen.getByText('bootstrap failed')).toBeTruthy();
    });
  });

  it('submits subpath manifest form and shows loading states when preparing manifest and bootstrapping', async () => {
    let release!: () => void;
    const gate = () =>
      new Promise<void>((resolve) => {
        release = resolve;
      });
    const submitSpy = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: false, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      await gate();
      if (url.includes('/github/manifest')) {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        expect(body['redirect_url']).toBe('http://localhost:3000/setup/api/github/callback');
        expect(body['setup_url']).toBe('http://localhost:3000/setup/api/github/setup-callback');
        return new Response(JSON.stringify({ name: 'app' }), {
          status: 200,
          headers: {
            'Content-Type': 'application/json',
            'X-Aerial-Manifest-State': 'state-xyz',
          },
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
      expect(screen.getByRole('button', { name: 'Create GitHub App' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Create GitHub App' }));
    expect(screen.getByRole('button', { name: 'Preparing…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(submitSpy).toHaveBeenCalledTimes(1);
    });
    const manifestForm = screen.getByRole('form', { name: 'GitHub App manifest submission' });
    expect(manifestForm.getAttribute('action')).toBe(
      'https://github.com/settings/apps/new?state=state-xyz',
    );

    submitSpy.mockRestore();
    cleanup();

    const fetchMockBootstrap = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: true, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      await gate();
      return new Response(JSON.stringify({ bootstrapped: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMockBootstrap }));

    render(<RepoStep />);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));
    expect(screen.getByRole('button', { name: 'Connecting…' })).toBeTruthy();
    expect(
      screen.getByText('Connecting your repository and saving initial settings…'),
    ).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByText('Connected your private repository')).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: 'Connected' })).toBeTruthy();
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
      expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    await waitFor(() => {
      expect(screen.getByText('Created initial settings update')).toBeTruthy();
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
      expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    await waitFor(() => {
      expect(screen.getByText('Updated your assistant settings')).toBeTruthy();
    });
  });

  it('updates status.mode_info on bootstrap so navigating back renders connected card immediately', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/github/installations')) {
        return new Response(
          JSON.stringify({ configured: true, template_create_url: '', installations: [], repos: [] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/status')) {
        return new Response(
          JSON.stringify({
            mode: 'day2',
            mode_info: {
              mode: 'day2',
              has_git_repository: true,
              config_repo_url: 'https://github.com/alice/aerial-config.git',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ bootstrapped: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.setState({ status: null });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    const { unmount } = render(<RepoStep />);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Enter URL manually' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enter URL manually' }));
    fireEvent.change(screen.getByLabelText('Repository URL'), {
      target: { value: 'https://github.com/alice/aerial-config.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Connect & Continue' }));

    await waitFor(() => {
      expect(useWizardStore.getState().status?.mode_info?.has_git_repository).toBe(true);
    });
    expect(useWizardStore.getState().status?.mode_info?.config_repo_url).toBe(
      'https://github.com/alice/aerial-config.git',
    );
    unmount();

    // Simulate navigating back to Step 3.
    render(<RepoStep />);
    expect(screen.getByText('GitHub Repository Connected')).toBeTruthy();
    expect(screen.getByText('https://github.com/alice/aerial-config.git')).toBeTruthy();
  });

  it('refreshes repositories on window focus and ignores focus while a load is in flight', async () => {
    let calls = 0;
    let resolveInFlight: (value: Response) => void = () => {};
    const fetchMock = vi.fn<typeof fetch>(async () => {
      calls += 1;
      if (calls === 1) {
        return new Response(
          JSON.stringify({
            configured: true,
            install_url: 'https://github.com/apps/aerial-config-app/installations/new',
            template_create_url: '',
            installations: [],
            repos: [],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (calls === 2) {
        return new Promise<Response>((resolve) => {
          resolveInFlight = resolve;
        });
      }
      return new Response(
        JSON.stringify({
          configured: true,
          install_url: 'https://github.com/apps/aerial-config-app/installations/new',
          template_create_url: '',
          installations: [],
          repos: [
            {
              owner: 'alice',
              name: 'aerial-config',
              full_name: 'alice/aerial-config',
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);
    await waitFor(() => {
      expect(calls).toBe(1);
    });
    expect(screen.queryByLabelText('Select Repository')).toBeNull();

    // First focus starts a refresh; a second focus while in-flight is skipped.
    fireEvent(window, new Event('focus'));
    await waitFor(() => {
      expect(calls).toBe(2);
    });
    fireEvent(window, new Event('focus'));
    expect(calls).toBe(2);

    resolveInFlight(
      new Response(
        JSON.stringify({
          configured: true,
          install_url: 'https://github.com/apps/aerial-config-app/installations/new',
          template_create_url: '',
          installations: [],
          repos: [
            {
              owner: 'alice',
              name: 'aerial-config',
              full_name: 'alice/aerial-config',
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await waitFor(() => {
      expect(screen.getByLabelText('Select Repository')).toBeTruthy();
    });
    const repoToggle = await screen.findByRole('button', { name: 'Toggle repository list' });
    expect(repoToggle.getAttribute('data-touch-target')).toBe('true');
    expect(repoToggle.className).toContain('after:min-h-12');
    expect(repoToggle.className).toContain('after:min-w-12');
    fireEvent.click(repoToggle);
    expect(await screen.findByRole('option', { name: 'alice/aerial-config' })).toBeTruthy();
  });

  it('reloads repositories when clicking the Refresh button', async () => {
    let calls = 0;
    const fetchMock = vi.fn<typeof fetch>(async () => {
      calls += 1;
      return new Response(
        JSON.stringify({
          configured: true,
          install_url: 'https://github.com/apps/aerial-config-app/installations/new',
          template_create_url: '',
          installations: [],
          repos:
            calls === 1
              ? []
              : [
                  {
                    owner: 'alice',
                    name: 'fresh-config',
                    full_name: 'alice/fresh-config',
                  },
                ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<RepoStep />);
    await waitFor(() => {
      expect(calls).toBe(1);
    });

    const refreshBtn = screen.getByRole('button', { name: 'Refresh' });
    fireEvent.click(refreshBtn);

    await waitFor(() => {
      expect(calls).toBe(2);
      expect(screen.getByLabelText('Select Repository')).toBeTruthy();
    });
    const repoToggle = await screen.findByRole('button', { name: 'Toggle repository list' });
    expect(repoToggle.getAttribute('data-touch-target')).toBe('true');
    expect(repoToggle.className).toContain('after:min-h-12');
    expect(repoToggle.className).toContain('after:min-w-12');
    fireEvent.click(repoToggle);
    expect(await screen.findByRole('option', { name: 'alice/fresh-config' })).toBeTruthy();
  });
});
