import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import { createApiClient } from './api/client';
import { StatusBanner } from './components/StatusBanner';
import { deriveCompletedSteps, useWizardStore } from './store/wizardStore';

describe('App', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.history.replaceState(null, '', '/setup/');
    useWizardStore.setState({
      view: { kind: 'loading' },
      status: null,
      setupToken: null,
      currentStep: 1,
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

  it('navigates across all 8 lazy-loaded steps, toggles theme, and shows banners', async () => {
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

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
    });

    expect(screen.getByAltText('Aerial avatar')).toBeTruthy();
    expect(screen.getByText('Connected')).toBeTruthy();
    expect(screen.getByText('Saved!')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('Saved!')).toBeNull();

    const stepTargets: Array<{ button: RegExp; heading: string }> = [
      { button: /Welcome/i, heading: "Hello. Let's set up your assistant." },
      { button: /Discord/i, heading: 'Discord Connected' },
      { button: /Repo/i, heading: 'Link Config Repo' },
      { button: /Engines/i, heading: 'Choose Your AI Brain' },
      { button: /Webhooks/i, heading: 'Public Webhooks' },
      { button: /Add-ons/i, heading: 'Connect Your Apps' },
      { button: /Configure/i, heading: 'Connect Apps' },
      { button: /Ready/i, heading: 'Aerial is ready!' },
    ];

    const nav = screen.getByRole('navigation');
    for (const target of stepTargets) {
      fireEvent.click(within(nav).getByRole('button', { name: target.button }));
      await waitFor(() => {
        expect(screen.getByRole('heading', { name: target.heading })).toBeTruthy();
      });
    }

    fireEvent.click(screen.getByRole('button', { name: 'Switch to light theme' }));
    expect(screen.getByRole('button', { name: 'Switch to dark theme' })).toBeTruthy();
  });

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

  it('renders AuthGate on 401 and unlocks when token is submitted', async () => {
    let authed = false;
    const client = createApiClient({
      getToken: () => useWizardStore.getState().setupToken,
      fetchImpl: vi.fn<typeof fetch>(async () => {
        if (!authed) {
          authed = true;
          return new Response('unauthorized: missing token', { status: 401 });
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
      expect(screen.getByRole('heading', { name: 'Enter Setup Token' })).toBeTruthy();
    });

    fireEvent.submit(screen.getByLabelText('Setup token').closest('form')!);
    fireEvent.change(screen.getByLabelText('Setup token'), { target: { value: 'tok-123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Unlock Setup' }));

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    });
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
});
