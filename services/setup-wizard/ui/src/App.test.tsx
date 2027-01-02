import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import { createApiClient } from './api/client';
import { StatusBanner } from './components/StatusBanner';
import { deriveCompletedSteps, useWizardStore } from './store/wizardStore';

const VALID_TEST_KEY = ['tskey', 'auth', 'EXAMPLE000000', 'NOTAREALKEY000000'].join('-');

describe('App', () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.cookie = 'theme=dark; path=/';
    document.documentElement.dataset['theme'] = 'dark';
    window.history.replaceState(null, '', '/setup/');
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    useWizardStore.setState({
      view: { kind: 'loading' },
      activeView: 'step',
      status: null,
      currentStep: 1,
      navigationDirection: 'forward',
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      selectedAddons: [],
      funnelPrSkipped: false,
      webhookProvider: null,
      banner: null,
    });
  });

  afterEach(() => {
    cleanup();
    document.cookie = 'theme=; path=/; max-age=0';
    delete document.documentElement.dataset['theme'];
    vi.restoreAllMocks();
  });

  it('navigates across all 8 lazy-loaded steps, toggles theme, and shows banners', async () => {
    window.history.replaceState(null, '', '/setup/?step=4');
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes('/api/models')) {
          return new Response(JSON.stringify({ models: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
            discord_bot: {
              id: '1',
              username: 'aerial',
              avatar_url: 'https://cdn.example/aerial.png',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }),
    });
    useWizardStore.getState().setApiClient(client);
    useWizardStore.getState().setBanner({ variant: 'success', message: 'Saved!' });

    render(<App />);

    await waitFor(
      () => {
        expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
      },
      { timeout: 5000 },
    );

    expect(screen.getByAltText('Aerial avatar')).toBeTruthy();
    expect(screen.getByText('Connected')).toBeTruthy();
    expect(screen.getByText('Saved!')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('Saved!')).toBeNull();

    const stepTargets: Array<{ button: RegExp; heading: string; indicator: string }> = [
      { button: /Welcome/i, heading: "Hello. Let's set up your assistant.", indicator: '1 / 7 · Welcome' },
      { button: /Discord/i, heading: 'Finish Discord Setup', indicator: '2 / 7 · Discord' },
      { button: /Repo/i, heading: 'Connect GitHub', indicator: '3 / 7 · Repo' },
      { button: /Engines/i, heading: 'Choose Your AI Brain', indicator: '4 / 7 · Engines' },
      { button: /Webhooks/i, heading: 'Public Webhooks', indicator: '5 / 7 · Webhooks' },
      { button: /Apps/i, heading: 'Connect Your Apps', indicator: '6 / 7 · Apps' },
      { button: /Ready/i, heading: 'Aerial is live!', indicator: '7 / 7 · Ready' },
    ];

    const nav = screen.getByRole('navigation');
    expect(within(nav).getAllByRole('button')).toHaveLength(7);
    for (const target of stepTargets) {
      fireEvent.click(within(nav).getByRole('button', { name: target.button }));
      await waitFor(
        () => {
          expect(screen.getByRole('heading', { name: target.heading })).toBeTruthy();
        },
        { timeout: 5000 },
      );
      expect(screen.getByText(target.indicator)).toBeTruthy();
    }

    useWizardStore.getState().setStep(7);
    await waitFor(
      () => {
        expect(screen.getByText('6 / 7 · Apps')).toBeTruthy();
      },
      { timeout: 5000 },
    );

    fireEvent.click(screen.getByRole('button', { name: 'Switch to light theme' }));
    expect(screen.getByRole('button', { name: 'Switch to dark theme' })).toBeTruthy();
    expect(document.documentElement.dataset['theme']).toBe('light');
    expect(document.cookie).toContain('theme=light');
  }, 20000);

  it('renders StatusBanner info and error variants', () => {
    render(
      <>
        <StatusBanner variant="info" message="Info message" />
        <StatusBanner variant="error" message="Error message" />
      </>,
    );
    expect(screen.getByText('Info message')).toBeTruthy();
    expect(screen.getByText('Error message')).toBeTruthy();
  });

  it('renders error view on API failure and retries on click', async () => {
    let failedOnce = false;
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () => {
        if (!failedOnce) {
          failedOnce = true;
          return new Response('backend unavailable', { status: 503 });
        }
        return new Response(JSON.stringify({ mode: 'first_boot' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }),
    });
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connection Error' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    });
  });

  it('moves focus to the new step heading when navigating between steps', async () => {
    window.history.replaceState(null, '', '/setup/?step=4');
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    render(<App />);
    await waitFor(
      () => {
        expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
      },
      { timeout: 5000 },
    );

    const initialHeading = screen.getByRole('heading', { name: 'Choose Your AI Brain' });
    expect(document.activeElement).not.toBe(initialHeading);

    const nav = screen.getByRole('navigation');
    fireEvent.click(within(nav).getByRole('button', { name: /Discord/i }));
    await waitFor(
      () => {
        const heading = screen.getByRole('heading', { name: 'Finish Discord Setup' });
        expect(document.activeElement).toBe(heading);
        expect(heading.getAttribute('tabindex')).toBe('-1');
      },
      { timeout: 5000 },
    );
  });

  it('syncs currentStep and clears banner on browser popstate without pushing duplicate history', async () => {
    window.history.replaceState(null, '', '/setup/?step=4');
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    render(<App />);
    await waitFor(
      () => {
        expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
      },
      { timeout: 5000 },
    );

    useWizardStore.getState().setBanner({ variant: 'error', message: 'Transient error' });
    const pushSpy = vi.spyOn(window.history, 'pushState');
    try {
      window.history.replaceState(null, '', '/setup/?step=2');
      window.dispatchEvent(new PopStateEvent('popstate'));

      await waitFor(() => {
        expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
      });
      expect(useWizardStore.getState().currentStep).toBe(2);
      expect(useWizardStore.getState().navigationDirection).toBe('backward');
      expect(useWizardStore.getState().banner).toBeNull();
      expect(pushSpy).not.toHaveBeenCalled();

      // Forward browser history navigation sets direction to forward.
      window.history.replaceState(null, '', '/setup/?step=3');
      window.dispatchEvent(new PopStateEvent('popstate'));
      await waitFor(() => {
        expect(screen.getByRole('heading', { name: 'Connect GitHub' })).toBeTruthy();
      });
      expect(useWizardStore.getState().navigationDirection).toBe('forward');

      // Same-step popstate is a no-op; missing-step popstate in day2 mode returns to hub.
      window.dispatchEvent(new PopStateEvent('popstate'));
      expect(useWizardStore.getState().currentStep).toBe(3);
      expect(useWizardStore.getState().activeView).toBe('step');

      window.history.replaceState(null, '', '/setup/');
      window.dispatchEvent(new PopStateEvent('popstate'));
      await waitFor(
        () => {
          expect(screen.getByRole('heading', { name: 'Settings & Connections' })).toBeTruthy();
        },
        { timeout: 5000 },
      );
      expect(useWizardStore.getState().activeView).toBe('hub');
      expect(useWizardStore.getState().navigationDirection).toBe('backward');
    } finally {
      pushSpy.mockRestore();
    }
  });

  it('gates TopChrome step dots in first_boot mode with descriptive tooltips', async () => {
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(JSON.stringify({ mode: 'first_boot', configured_keys: {} }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    });

    const nav = screen.getByRole('navigation');
    const welcomeBtn = within(nav).getByRole('button', { name: /Welcome/i }) as HTMLButtonElement;
    const discordBtn = within(nav).getByRole('button', { name: /Discord/i }) as HTMLButtonElement;
    const repoBtn = within(nav).getByRole('button', { name: /Repo/i }) as HTMLButtonElement;
    const enginesBtn = within(nav).getByRole('button', { name: /Engines/i }) as HTMLButtonElement;

    expect(welcomeBtn.disabled).toBe(false);
    expect(welcomeBtn.getAttribute('aria-current')).toBe('step');
    expect(discordBtn.disabled).toBe(false);
    expect(screen.queryByText('Setting up')).toBeNull();
    expect(screen.queryByText('Connected')).toBeNull();
    expect(repoBtn.disabled).toBe(true);
    expect(enginesBtn.disabled).toBe(true);

    // Once Discord is done, Repo unlocks and Engines remains gated until Config Repository is done.
    useWizardStore.setState({
      completedSteps: { ...useWizardStore.getState().completedSteps, 2: true },
    });
    await waitFor(() => {
      expect(repoBtn.disabled).toBe(false);
    });
    expect(enginesBtn.disabled).toBe(true);
  });

  it('triggers tailscale-funnel and google prepull once on first_boot when keys are not configured', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/addons/prepull')) {
        return new Response(JSON.stringify({ triggered: ['tailscale-funnel', 'google'] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({ mode: 'first_boot', configured_keys: {} }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    const client = createApiClient({ fetchImpl: fetchMock });
    useWizardStore.getState().setApiClient(client);

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    });

    const prepullCalls = fetchMock.mock.calls.filter(([input]) => String(input).includes('/addons/prepull'));
    expect(prepullCalls).toHaveLength(1);
    expect(prepullCalls[0]?.[1]).toEqual(
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ addons: ['tailscale-funnel', 'google'] }),
      }),
    );
  });

  it('skips prepull when TAILSCALE_AUTHKEY and GOOGLE_OAUTH_CLIENT_SECRET are already configured', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          mode: 'first_boot',
          configured_keys: { TAILSCALE_AUTHKEY: true, GOOGLE_OAUTH_CLIENT_SECRET: true },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    const client = createApiClient({ fetchImpl: fetchMock });
    useWizardStore.getState().setApiClient(client);

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    });

    const prepullCalls = fetchMock.mock.calls.filter(([input]) => String(input).includes('/addons/prepull'));
    expect(prepullCalls).toHaveLength(0);
  });

  it('scrolls to top, sets directional transition attributes, and uses requestIdleCallback when available', async () => {
    const cancelIdle = vi.fn();
    const requestIdle = vi.fn((cb: IdleRequestCallback) => {
      cb({ didTimeout: false, timeRemaining: () => 50 });
      return 42;
    });
    const origRequestIdle = window.requestIdleCallback;
    const origCancelIdle = window.cancelIdleCallback;
    window.requestIdleCallback = requestIdle;
    window.cancelIdleCallback = cancelIdle;

    try {
      window.history.replaceState(null, '', '/setup/?step=4');
      const client = createApiClient({
        fetchImpl: vi.fn<typeof fetch>(async () =>
          new Response(
            JSON.stringify({
              mode: 'day2',
              configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        ),
      });
      useWizardStore.getState().setApiClient(client);

      const { container, unmount } = render(<App />);
      await waitFor(() => {
        expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
      });

      expect(window.scrollTo).toHaveBeenCalledWith({ top: 0, behavior: 'instant' });
      expect(requestIdle).toHaveBeenCalled();

      const nav = screen.getByRole('navigation');
      fireEvent.click(within(nav).getByRole('button', { name: /Discord/i }));
      await waitFor(() => {
        expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
      });
      expect(container.querySelector('main > div[data-direction]')?.getAttribute('data-direction')).toBe(
        'backward',
      );

      fireEvent.click(within(nav).getByRole('button', { name: /Repo/i }));
      await waitFor(() => {
        expect(screen.getByRole('heading', { name: 'Connect GitHub' })).toBeTruthy();
      });
      expect(container.querySelector('main > div[data-direction]')?.getAttribute('data-direction')).toBe(
        'forward',
      );

      unmount();
      expect(cancelIdle).toHaveBeenCalledWith(42);
    } finally {
      window.requestIdleCallback = origRequestIdle;
      window.cancelIdleCallback = origCancelIdle;
    }
  });

  it('opens Settings & Connections hub on day2 without ?step and supports round-trip Overview navigation', async () => {
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: {
              DISCORD_BOT_TOKEN: true,
              GITHUB_APP_PRIVATE_KEY: true,
              GEMINI_HARNESS_API_KEY: true,
            },
            discord_bot: { id: '1', username: 'aerial' },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Settings & Connections' })).toBeTruthy();
    });
    expect(window.location.search).toBe('');
    expect(screen.queryByRole('button', { name: 'Overview' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Assistant & Discord/i }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    });
    expect(window.location.search).toBe('?step=2');

    const backBtn = screen.getByRole('button', { name: 'Overview' });
    fireEvent.click(backBtn);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Settings & Connections' })).toBeTruthy();
    });
    expect(window.location.search).toBe('');
  });

  it('prepulls tailscale-funnel and google on first_boot when neither key is configured', async () => {
    const prepullAddons = vi.fn().mockResolvedValue(undefined);
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'first_boot',
            configured_keys: {},
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    client.prepullAddons = prepullAddons;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(prepullAddons).toHaveBeenCalledTimes(1);
    });
    expect(prepullAddons).toHaveBeenCalledWith(['tailscale-funnel', 'google']);
  });

  it('prepulls only missing addons on first_boot when one key is already configured', async () => {
    const prepullAddons = vi.fn().mockResolvedValue(undefined);
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'first_boot',
            configured_keys: { TAILSCALE_AUTHKEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    client.prepullAddons = prepullAddons;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(prepullAddons).toHaveBeenCalledTimes(1);
    });
    expect(prepullAddons).toHaveBeenCalledWith(['google']);
  });

  it('skips prepull when both keys are configured on first_boot', async () => {
    const prepullAddons = vi.fn().mockResolvedValue(undefined);
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'first_boot',
            configured_keys: { TAILSCALE_AUTHKEY: true, GOOGLE_OAUTH_CLIENT_SECRET: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    client.prepullAddons = prepullAddons;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(useWizardStore.getState().view.kind).toBe('ready');
    });
    expect(prepullAddons).not.toHaveBeenCalled();
  });

  it('skips prepull in day2 mode even when keys are unconfigured', async () => {
    const prepullAddons = vi.fn().mockResolvedValue(undefined);
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: {},
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    client.prepullAddons = prepullAddons;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(useWizardStore.getState().view.kind).toBe('ready');
    });
    expect(prepullAddons).not.toHaveBeenCalled();
  });

  it('continues webhook sync after advancing from Step 5 to Step 6 and syncs funnel_fqdn into store', async () => {
    window.history.replaceState(null, '', '/setup/?step=6');
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'waiting_for_funnel',
      funnel_ready: true,
      funnel_fqdn: 'live-r6.tail123.ts.net',
      github_wired: false,
      github_events_configured: true,
    });
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'live-r6.tail123.ts.net',
      webhook_url: 'https://live-r6.tail123.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
    });
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes('/addons')) {
          return new Response(JSON.stringify({ addons: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { TAILSCALE_AUTHKEY: true, GITHUB_APP_PRIVATE_KEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }),
    });
    client.getWebhookStatus = getWebhookStatus;
    client.syncWebhooks = syncWebhooks;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(syncWebhooks).toHaveBeenCalledTimes(1);
    });
    expect(getWebhookStatus).toHaveBeenCalledTimes(1);
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('live-r6.tail123.ts.net');
  });

  it('skips shell webhook sync on Step 6 when funnelPrSkipped is true', async () => {
    window.history.replaceState(null, '', '/setup/?step=6');
    const getWebhookStatus = vi.fn();
    const syncWebhooks = vi.fn();
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes('/addons')) {
          return new Response(JSON.stringify({ addons: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { TAILSCALE_AUTHKEY: true, GITHUB_APP_PRIVATE_KEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }),
    });
    client.getWebhookStatus = getWebhookStatus;
    client.syncWebhooks = syncWebhooks;
    useWizardStore.getState().setApiClient(client);
    useWizardStore.setState({ funnelPrSkipped: true });

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Your Apps' })).toBeTruthy();
    });
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();
  });

  it('skips shell webhook sync on Step 6 when CLOUDFLARED_TUNNEL_TOKEN is configured alongside Tailscale', async () => {
    window.history.replaceState(null, '', '/setup/?step=6');
    const getWebhookStatus = vi.fn();
    const syncWebhooks = vi.fn();
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes('/addons')) {
          return new Response(JSON.stringify({ addons: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            mode: 'day2',
            funnel_fqdn: 'aerial-edge.tail123.ts.net',
            configured_keys: {
              TAILSCALE_AUTHKEY: true,
              CLOUDFLARED_TUNNEL_TOKEN: true,
              GITHUB_APP_PRIVATE_KEY: true,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }),
    });
    client.getWebhookStatus = getWebhookStatus;
    client.syncWebhooks = syncWebhooks;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Your Apps' })).toBeTruthy();
    });
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();
  });

  it('continues webhook sync on Step 6 after explicitly saving Tailscale while Cloudflare token remains configured', async () => {
    window.history.replaceState(null, '', '/setup/?step=5');
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'waiting_for_funnel',
      funnel_ready: true,
      funnel_fqdn: 'aerial-edge.tail123.ts.net',
      github_wired: false,
      github_events_configured: true,
    });
    const syncWebhooks = vi
      .fn()
      .mockResolvedValueOnce({
        status: 'waiting_for_funnel',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: true,
      })
      .mockResolvedValueOnce({
        status: 'wired',
        funnel_ready: true,
        funnel_fqdn: 'aerial-edge.tail123.ts.net',
        webhook_url: 'https://aerial-edge.tail123.ts.net/webhooks/github',
        github_wired: true,
        github_events_configured: true,
      });
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { direct_commit: true },
    });
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes('/addons')) {
          return new Response(JSON.stringify({ addons: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            mode: 'day2',
            funnel_fqdn: 'aerial-edge.tail123.ts.net',
            configured_keys: {
              TAILSCALE_AUTHKEY: true,
              CLOUDFLARED_TUNNEL_TOKEN: true,
              GITHUB_APP_PRIVATE_KEY: true,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }),
    });
    client.configureAddon = configureAddon;
    client.getWebhookStatus = getWebhookStatus;
    client.syncWebhooks = syncWebhooks;
    useWizardStore.getState().setApiClient(client);

    render(<App />);

    await waitFor(() => {
      expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    });
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Tailscale Funnel' }));
    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save Auth Key' }));

    await waitFor(() => {
      expect(syncWebhooks).toHaveBeenCalledTimes(1);
    });
    expect(useWizardStore.getState().webhookProvider).toBe('tailscale');

    // Advancing to Step 6 while waiting_for_funnel keeps webhook sync running via App.tsx.
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Your Apps' })).toBeTruthy();
      expect(syncWebhooks).toHaveBeenCalledTimes(2);
    });
  });
});
