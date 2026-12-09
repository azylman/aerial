import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import { deriveCompletedSteps, useWizardStore } from '../store/wizardStore';
import DiscordStep from './DiscordStep';

describe('DiscordStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      view: { kind: 'ready' },
      status: { mode: 'first_boot', configured_keys: {} },
      setupToken: null,
      currentStep: 2,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      discordChannelId: '',
      discordChannelName: '',
      selectedAddons: [],
      theme: 'dark',
      banner: null,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('verifies Discord bot token, updates store brand chrome, and navigates', async () => {
    let resolveVerify!: () => void;
    const verifyPromise = new Promise<Response>((resolve) => {
      resolveVerify = () =>
        resolve(
          new Response(
            JSON.stringify({
              id: '123',
              username: 'aerial_bot',
              global_name: 'Aerial Bot',
              suggested_name: 'Gundam Aerial',
              avatar_url: 'https://cdn.example/bot.png',
              invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
              message_content_intent: true,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
    });
    const fetchMock = vi.fn<typeof fetch>(() => verifyPromise);
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByRole('heading', { name: 'Connect Discord' })).toBeTruthy();
    expect(screen.getByText('Saved securely')).toBeTruthy();
    expect(screen.getByText('Required')).toBeTruthy();
    expect(screen.getByText('How to find a Discord Channel ID')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Continue →' }) as HTMLButtonElement).disabled).toBe(true);

    const input = screen.getByLabelText('Discord Bot Token') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'bot-secret-token' } });
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });
    expect(useWizardStore.getState().discordChannelId).toBe('123456789012345678');
    expect((screen.getByRole('button', { name: 'Continue →' }) as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    expect(screen.getByRole('button', { name: 'Verifying…' })).toBeTruthy();

    resolveVerify();

    await waitFor(() => {
      expect(screen.getByText('Verified Discord bot @aerial_bot.')).toBeTruthy();
    });
    expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
    expect(screen.getByAltText('aerial_bot avatar')).toBeTruthy();
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Invite to Server ↗' })).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByText('Need help creating a Discord bot token?')).toBeNull();
    expect(useWizardStore.getState().avatarUrl).toBe('https://cdn.example/bot.png');
    expect(useWizardStore.getState().assistantName).toBe('Gundam Aerial');
    expect(useWizardStore.getState().completedSteps[2]).toBe(true);
    expect((screen.getByLabelText('Discord Bot Token') as HTMLInputElement).value).toBe('');

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('Verified Discord bot @aerial_bot.')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(1);

    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(useWizardStore.getState().currentStep).toBe(3);
  });

  it('hydrates already-configured token without bot metadata and handles validation/API errors', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true } },
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ error: 'invalid bot token' }), { status: 400 }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
    expect(screen.getByText('Discord bot token configured')).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.getByText('How to find a Discord Channel ID')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Continue →' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByText('Need help creating a Discord bot token?')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByText('Please paste your Discord bot token.')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'bad-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    await waitFor(() => {
      expect(screen.getByText('invalid bot token')).toBeTruthy();
    });
  });

  it('shows warning badge when Message Content Intent is disabled', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '99',
          username: 'minimal_bot',
          message_content_intent: false,
        },
      },
    });

    render(<DiscordStep />);

    expect(screen.getByText('Message Content Intent disabled')).toBeTruthy();
    expect(screen.getByText('@minimal_bot')).toBeTruthy();
  });

  it('verifies a minimal bot response without avatar or suggested name', async () => {
    useWizardStore.setState({ status: null, assistantName: 'Custom' });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ id: '7', username: 'plain_bot' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'tok-7' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    await waitFor(() => {
      expect(screen.getByText('Verified Discord bot @plain_bot.')).toBeTruthy();
    });
    expect(useWizardStore.getState().assistantName).toBe('Custom');
  });

  it('resolves Discord channel name with guild and strips leading hash', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true } },
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          id: '123456789012345678',
          name: '#suletta-dev',
          guild_id: '987654321098765432',
          guild_name: 'Asticassia',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });

    expect(screen.getByText('Checking channel…')).toBeTruthy();

    await waitFor(() => {
      expect(screen.getByText('#suletta-dev')).toBeTruthy();
    });
    expect(screen.getByText('· Asticassia')).toBeTruthy();
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
  });

  it('shows non-blocking warning hint when channel resolution fails and keeps Continue enabled', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true } },
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ error: 'forbidden' }), { status: 403 }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });

    await waitFor(() => {
      expect(
        screen.getByText(
          'Could not resolve channel — make sure the bot is invited to your server and has access to this channel.',
        ),
      ).toBeTruthy();
    });
    expect((screen.getByRole('button', { name: 'Continue →' }) as HTMLButtonElement).disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('');
  });
});
