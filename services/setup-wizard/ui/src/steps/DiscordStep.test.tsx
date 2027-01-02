import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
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
      currentStep: 2,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      discordChannelId: '',
      discordChannelName: '',
      selectedAddons: [],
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
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/discord/channel/')) {
        return new Response(
          JSON.stringify({
            id: '123456789012345678',
            name: 'general',
            guild_id: '987654321098765432',
            guild_name: 'Asticassia',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return verifyPromise;
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByRole('heading', { name: 'Connect Discord' })).toBeTruthy();
    expect(screen.getByText('Saved securely')).toBeTruthy();
    expect(screen.getByText('Connect your Discord bot')).toBeTruthy();
    expect(screen.getByText('Choose your default channel')).toBeTruthy();
    // Step 2 stays collapsed until the bot token is verified.
    expect(screen.queryByLabelText('Default Discord Channel ID')).toBeNull();
    expect(screen.queryByText('Need help getting a Discord Channel ID?')).toBeNull();
    const continueBtn = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement;
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.parentElement?.tagName).not.toBe('SPAN');
    expect(continueBtn.disabled).toBe(false);

    const input = screen.getByLabelText('Discord Bot Token') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'bot-secret-token' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    expect(screen.getByRole('button', { name: 'Verifying…' })).toBeTruthy();

    resolveVerify();

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    });
    expect(screen.getByAltText('aerial_bot avatar')).toBeTruthy();
    expect(screen.getByText('@aerial_bot')).toBeTruthy();
    expect(screen.queryByText('Verified Discord bot @aerial_bot.')).toBeNull();
    expect(screen.getByText('Bot connected')).toBeTruthy();
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    expect(screen.getByText('Default channel selected')).toBeTruthy();
    expect(screen.queryByText('Message Content Intent disabled')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByText('Change default Discord channel')).toBeNull();
    expect(screen.queryByText('Need help getting a Discord bot token?')).toBeNull();
    expect(useWizardStore.getState().avatarUrl).toBe('https://cdn.example/bot.png');
    expect(useWizardStore.getState().assistantName).toBe('Gundam Aerial');
    expect(useWizardStore.getState().completedSteps[2]).toBe(true);

    // Now Step 2 expands with the quiet manual channel ID disclosure.
    expect(screen.getByText('Enter channel ID manually')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });
    expect(useWizardStore.getState().discordChannelId).toBe('123456789012345678');

    await waitFor(() => {
      expect(screen.getByText('#general in Asticassia')).toBeTruthy();
    });
    expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
    // Once resolved in first-boot, Step 2 collapses into a green row with a Change button.
    expect(screen.getByText('Default channel selected (#general)')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Change' })).toBeTruthy();
    expect(screen.queryByLabelText('Default Discord Channel ID')).toBeNull();
    expect(screen.queryByText(/Verified —/)).toBeNull();
    expect(screen.queryByText('Enter channel ID manually')).toBeNull();
    expect(screen.queryByText('Change default Discord channel')).toBeNull();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);

    // Clicking Change re-opens Step 2, and Done collapses it again.
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    expect(screen.getByLabelText('Default Discord Channel ID')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.queryByLabelText('Default Discord Channel ID')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(1);

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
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

    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Discord bot token configured')).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.getByText('Enter channel ID manually')).toBeTruthy();
    const continueBtn = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement;
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.parentElement?.tagName).not.toBe('SPAN');
    expect(continueBtn.disabled).toBe(false);
    expect(screen.queryByText('Need help getting a Discord bot token?')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByText('Please paste your Discord bot token.')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'bad-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    await waitFor(() => {
      expect(screen.getByText('invalid bot token')).toBeTruthy();
    });
  });

  it('shows warning deep-link when Message Content Intent is disabled', () => {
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

    const intentLink = screen.getByRole('link', {
      name: 'Enable in Developer Portal',
    }) as HTMLAnchorElement;
    expect(intentLink.href).toBe('https://discord.com/developers/applications/99/bot');
    expect(intentLink.target).toBe('_blank');
    expect(intentLink.rel).toBe('noopener noreferrer');
    expect(screen.getByText('@minimal_bot')).toBeTruthy();

    cleanup();
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '',
          username: 'no_id_bot',
          message_content_intent: false,
        },
      },
    });
    render(<DiscordStep />);
    expect(screen.getAllByText('Message Content Intent disabled').length).toBeGreaterThan(0);
    const fallbackPortalLink = screen.getByRole('link', {
      name: 'Enable in Developer Portal',
    }) as HTMLAnchorElement;
    expect(fallbackPortalLink.href).toBe('https://discord.com/developers/applications');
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
      expect(screen.getByText('@plain_bot')).toBeTruthy();
    });
    expect(screen.queryByText('Verified Discord bot @plain_bot.')).toBeNull();
    expect(useWizardStore.getState().assistantName).toBe('Custom');
  });

  it('hides invite link and disables Continue when only bot token is configured', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
          message_content_intent: true,
        },
      },
    });

    render(<DiscordStep />);

    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Check again' })).toBeNull();
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    const continueBtn = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement;
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.parentElement?.tagName).not.toBe('SPAN');
    expect(continueBtn.disabled).toBe(false);
  });

  it('resolves Discord channel name with guild, strips leading hash, hides invite, and enables Continue', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
        },
      },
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
      expect(screen.getAllByText('#suletta-dev in Asticassia').length).toBeGreaterThan(0);
    });
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
  });

  it('shows invite callout when channel resolution fails, disables Continue, and unlocks on Check again', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
        },
      },
    });
    let shouldSucceed = false;
    const fetchMock = vi.fn<typeof fetch>(async () => {
      if (!shouldSucceed) {
        return new Response(JSON.stringify({ error: 'forbidden' }), { status: 403 });
      }
      return new Response(
        JSON.stringify({
          id: '123456789012345678',
          name: 'suletta-dev',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });

    await waitFor(() => {
      expect(
        screen.getByText("Aerial Bot isn't in that server or can't access this channel yet."),
      ).toBeTruthy();
    });
    const inviteLink = screen.getByRole('link', { name: 'Invite to Server' }) as HTMLAnchorElement;
    expect(inviteLink.href).toBe('https://discord.com/oauth2/authorize?client_id=123');
    expect(screen.getByRole('button', { name: 'Check again' })).toBeTruthy();
    const continueBtn = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement;
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.parentElement?.tagName).not.toBe('SPAN');
    expect(continueBtn.disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('');

    shouldSucceed = true;
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));

    await waitFor(() => {
      expect(screen.getAllByText('#suletta-dev').length).toBeGreaterThan(0);
    });
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
  });

  it('re-checks channel access on window focus while in invite error state', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
        },
      },
    });
    let shouldSucceed = false;
    const fetchMock = vi.fn<typeof fetch>(async () => {
      if (!shouldSucceed) {
        return new Response(JSON.stringify({ error: 'not found' }), { status: 404 });
      }
      return new Response(
        JSON.stringify({
          id: '123456789012345678',
          name: 'command-deck',
          guild_name: 'Earth House',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '123456789012345678' },
    });

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Check again' })).toBeTruthy();
    });
    const continueBtn = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement;
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.parentElement?.tagName).not.toBe('SPAN');
    expect(continueBtn.disabled).toBe(false);

    // Flush passive useEffect so the window focus listener for the error state is attached.
    await act(async () => {});

    shouldSucceed = true;
    fireEvent(window, new Event('focus'));

    await waitFor(
      () => {
        expect(screen.getAllByText('#command-deck in Earth House').length).toBeGreaterThan(0);
      },
      { timeout: 3000 },
    );
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('renders server-hydrated channel summary strip, auto-fetches channels, and tucks editor in collapsible disclosure', () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.setState({
      discordChannelId: '123456789012345678',
      discordChannelName: 'aerial-dev',
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          message_content_intent: true,
        },
        discord_channel: {
          id: '123456789012345678',
          name: 'aerial-dev',
          guild_id: '987654321098765432',
          guild_name: 'Asticassia',
        },
      },
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    expect(screen.getByText('#aerial-dev in Asticassia')).toBeTruthy();
    expect(screen.getByText('123456789012345678')).toBeTruthy();
    expect(screen.getByText('Default channel')).toBeTruthy();

    const changeTrigger = screen.getByRole('button', { name: 'Change default Discord channel' });
    expect(changeTrigger.getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByLabelText('Default Discord Channel ID')).toBeTruthy();
    expect(screen.getByText('Enter channel ID manually')).toBeTruthy();

    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('renders hydrated channel without guild name and falls back to live lookup when channel ID changes', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          id: '222222222222222222',
          name: 'ops-alerts',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.setState({
      discordChannelId: '123456789012345678',
      discordChannelName: 'aerial-dev',
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
        },
        discord_channel: {
          id: '123456789012345678',
          name: '#aerial-dev',
        },
      },
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByText('#aerial-dev')).toBeTruthy();
    expect(screen.queryByText(/#aerial-dev in /)).toBeNull();

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '222222222222222222' },
    });

    await waitFor(() => {
      expect(screen.getByText('#ops-alerts')).toBeTruthy();
    });
    expect(screen.getByText('222222222222222222')).toBeTruthy();
  });

  it('keeps channel input mounted and focused when editing a hydrated channel ID', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          id: '222222222222222222',
          name: 'ops-alerts',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.setState({
      discordChannelId: '123456789012345678',
      discordChannelName: 'aerial-dev',
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
        },
        discord_channel: {
          id: '123456789012345678',
          name: 'aerial-dev',
        },
      },
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    const changeTrigger = screen.getByRole('button', { name: 'Change default Discord channel' });
    fireEvent.click(changeTrigger);
    expect(changeTrigger.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));

    const input = screen.getByLabelText('Default Discord Channel ID') as HTMLInputElement;
    input.focus();
    expect(document.activeElement).toBe(input);

    // Deleting a character transitions resolvedChannel -> null while keeping focus.
    fireEvent.change(input, { target: { value: '12345678901234567' } });
    expect(document.activeElement).toBe(input);
    expect(screen.getByLabelText('Default Discord Channel ID')).toBe(input);

    // Entering a new valid ID resolves without remounting or stealing focus.
    fireEvent.change(input, { target: { value: '222222222222222222' } });
    expect(document.activeElement).toBe(input);

    await waitFor(() => {
      expect(screen.getByText('#ops-alerts')).toBeTruthy();
    });
    expect(document.activeElement).toBe(input);
    expect(changeTrigger.getAttribute('aria-expanded')).toBe('true');
  });

  it('lists accessible channels in a grouped dropdown, selects in 1 click, and tucks manual input', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
        },
      },
    });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/channels')) {
        return new Response(
          JSON.stringify({
            channels: [
              { id: '100000000000000001', name: 'general', guild_id: 'g1', guild_name: 'Asticassia' },
              { id: '100000000000000002', name: 'alerts', guild_id: 'g2', guild_name: 'Earth House' },
              { id: '100000000000000003', name: 'misc' },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/discord/channel/100000000000000002')) {
        return new Response(
          JSON.stringify({
            id: '100000000000000002',
            name: 'alerts',
            guild_id: 'g2',
            guild_name: 'Earth House',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    expect(screen.getByText('Asticassia')).toBeTruthy();
    expect(screen.getByText('Earth House')).toBeTruthy();
    fireEvent.keyDown(screen.getByLabelText('Default Discord Channel'), { key: 'Escape' });

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledTimes(2);
    });

    const manualTrigger = screen.getByRole('button', { name: 'Enter channel ID manually' });
    expect(manualTrigger.getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#alerts' }));
    expect(useWizardStore.getState().discordChannelId).toBe('100000000000000002');

    await waitFor(() => {
      expect(screen.getByText('#alerts in Earth House')).toBeTruthy();
    });
    expect(screen.queryByText(/Verified —/)).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows invite link when bot has zero channels and refreshes on window focus', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
        },
      },
    });
    let channelsCall = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/channels')) {
        channelsCall++;
        if (channelsCall === 1) {
          return new Response(JSON.stringify({ channels: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response(
          JSON.stringify({
            channels: [
              { id: '100000000000000001', name: 'general', guild_id: 'g1', guild_name: 'Asticassia' },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    const inviteLink = (await screen.findByRole('link', { name: 'Invite to Server' })) as HTMLAnchorElement;
    expect(inviteLink.href).toBe('https://discord.com/oauth2/authorize?client_id=123');

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));

    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    expect(screen.getByText('Asticassia')).toBeTruthy();
  });

  it('auto-verifies Discord bot token immediately on paste without clicking Verify', async () => {
    let verifyCalls = 0;
    const pastedToken = [
      'fake_bot_token_part_one',
      'part2',
      'fake_bot_token_signature_12345',
    ].join('.');
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        verifyCalls++;
        const body = JSON.parse(String(init?.body ?? '{}')) as { bot_token?: string };
        expect(body.bot_token).toBe(pastedToken);
        return new Response(
          JSON.stringify({
            id: '123',
            username: 'pasted_bot',
            global_name: 'Pasted Bot',
            message_content_intent: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/discord/channels')) {
        return new Response(JSON.stringify({ channels: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('{}', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    const input = screen.getByLabelText('Discord Bot Token') as HTMLInputElement;
    // Whitespace-only paste should be ignored.
    fireEvent.paste(input, {
      clipboardData: { getData: () => '   ' },
    });
    expect(verifyCalls).toBe(0);

    // Real paste should auto-verify without clicking Verify.
    fireEvent.paste(input, {
      clipboardData: { getData: () => pastedToken },
    });

    await waitFor(() => {
      expect(screen.getByText('@pasted_bot')).toBeTruthy();
    });
    expect(verifyCalls).toBe(1);
    expect(screen.queryByText('Verified Discord bot @pasted_bot.')).toBeNull();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByText('Change default Discord channel')).toBeNull();
  });

  it('auto-verifies a Discord-formatted token entered via autofill/change without clicking Verify', async () => {
    const autofilledToken = [
      'fake_autofill_part_one_1',
      'part2',
      'fake_autofill_signature_67890',
    ].join('.');
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        return new Response(
          JSON.stringify({
            id: '456',
            username: 'autofill_bot',
            message_content_intent: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), {
      target: { value: autofilledToken },
    });

    await waitFor(() => {
      expect(screen.getByText('@autofill_bot')).toBeTruthy();
    });
    expect(screen.queryByText('Verified Discord bot @autofill_bot.')).toBeNull();
  });

  it('surfaces error immediately when an invalid token is pasted in day2 replace disclosure', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: { id: '123', username: 'existing_bot' },
      },
    });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        return new Response(JSON.stringify({ error: 'invalid bot token' }), { status: 400 });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    const input = screen.getByLabelText('Discord Bot Token') as HTMLInputElement;
    fireEvent.paste(input, {
      clipboardData: { getData: () => 'bad-pasted-token' },
    });

    await waitFor(() => {
      expect(screen.getByText('invalid bot token')).toBeTruthy();
    });
  });

  it('ignores stale verification responses when a newer token is pasted', async () => {
    const pendingResolvers: Array<(res: Response) => void> = [];
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        return new Promise<Response>((resolve) => {
          pendingResolvers.push(resolve);
        });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    const input = screen.getByLabelText('Discord Bot Token') as HTMLInputElement;
    fireEvent.paste(input, { clipboardData: { getData: () => 'first-stale-token' } });
    fireEvent.paste(input, { clipboardData: { getData: () => 'second-stale-token' } });
    fireEvent.paste(input, { clipboardData: { getData: () => 'third-winner-token' } });

    expect(pendingResolvers).toHaveLength(3);

    // Resolve the third (latest) request first, then resolve stale success & stale error.
    pendingResolvers[2]!(
      new Response(JSON.stringify({ id: '3', username: 'winner_bot', message_content_intent: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    await waitFor(() => {
      expect(screen.getByText('@winner_bot')).toBeTruthy();
    });

    pendingResolvers[0]!(
      new Response(JSON.stringify({ id: '1', username: 'stale_bot' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    pendingResolvers[1]!(new Response(JSON.stringify({ error: 'stale error' }), { status: 400 }));
    await act(async () => {});

    expect(screen.getByText('@winner_bot')).toBeTruthy();
    expect(screen.queryByText('@stale_bot')).toBeNull();
    expect(screen.queryByText('stale error')).toBeNull();
  });

  it('renders Replace Discord bot token disclosure in first_boot mode when Discord is configured', () => {
    useWizardStore.setState({
      status: { mode: 'first_boot', configured_keys: { DISCORD_BOT_TOKEN: true } },
    });

    render(<DiscordStep />);

    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.getByLabelText('Discord Bot Token')).toBeTruthy();
  });

  it('syncs guild_id and channel metadata into status.discord_channel on dropdown select and resolve', async () => {
    useWizardStore.setState({
      status: {
        mode: 'first_boot',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: { id: '123', username: 'aerial_bot' },
      },
      discordChannelId: '',
      discordChannelName: '',
    });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/discord/channels')) {
        return new Response(
          JSON.stringify({
            channels: [
              {
                id: '123456789012345678',
                name: 'aerial-dev',
                guild_id: '987654321098765432',
                guild_name: 'Asticassia',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          id: '123456789012345678',
          name: 'aerial-dev',
          guild_id: '987654321098765432',
          guild_name: 'Asticassia',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    await waitFor(() => {
      expect(screen.getByLabelText('Default Discord Channel')).toBeTruthy();
    });

    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#aerial-dev' }));

    expect(useWizardStore.getState().status?.discord_channel).toEqual({
      id: '123456789012345678',
      name: 'aerial-dev',
      guild_id: '987654321098765432',
      guild_name: 'Asticassia',
    });
  });

  it('deduplicates focus and visibilitychange channel refreshes and skips when hidden', async () => {
    vi.useFakeTimers();
    try {
      useWizardStore.setState({
        status: {
          mode: 'first_boot',
          configured_keys: { DISCORD_BOT_TOKEN: true },
          discord_bot: { id: '123', username: 'aerial_bot', invite_url: 'https://discord.com/oauth2/authorize?client_id=123' },
        },
      });
      let channelsCalls = 0;
      const fetchMock = vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.endsWith('/discord/channels')) {
          channelsCalls++;
          return new Response(JSON.stringify({ channels: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return new Response('{}', { status: 404 });
      });
      useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

      render(<DiscordStep />);
      await act(async () => {
        await Promise.resolve();
      });
      expect(channelsCalls).toBe(1);

      // Hidden tab should not schedule a refresh.
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
        window.dispatchEvent(new Event('focus'));
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
      expect(channelsCalls).toBe(1);

      // Returning to tab fires both visibilitychange and focus -> deduplicated into one refresh.
      Object.defineProperty(document, 'hidden', { configurable: true, value: false });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
        window.dispatchEvent(new Event('focus'));
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
      expect(channelsCalls).toBe(2);
    } finally {
      Object.defineProperty(document, 'hidden', { configurable: true, value: false });
      vi.useRealTimers();
    }
  });

  it('auto-rechecks disabled Message Content Intent on tab focus/visibilitychange and updates hero copy', async () => {
    vi.useFakeTimers();
    try {
      useWizardStore.setState({
        discordChannelId: '123456789012345678',
        discordChannelName: 'aerial-dev',
        status: {
          mode: 'day2',
          configured_keys: { DISCORD_BOT_TOKEN: true },
          discord_bot: {
            id: '99',
            username: 'minimal_bot',
            message_content_intent: false,
          },
          discord_channel: {
            id: '123456789012345678',
            name: 'aerial-dev',
            guild_name: 'Asticassia',
          },
        },
      });
      let verifyCalls = 0;
      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.endsWith('/discord/verify')) {
          verifyCalls++;
          expect(JSON.parse(String(init?.body ?? '{}'))).toEqual({ bot_token: '' });
          return new Response(
            JSON.stringify({
              id: '99',
              username: 'minimal_bot',
              message_content_intent: true,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(JSON.stringify({ channels: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      });
      useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

      render(<DiscordStep />);

      // Hero reflects incomplete setup while intent is disabled, and duplicate badge is absent.
      expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
      expect(screen.queryByRole('link', { name: 'Enable Message Content Intent' })).toBeNull();
      expect(screen.getAllByRole('link', { name: 'Enable in Developer Portal' })).toHaveLength(1);
      expect(screen.getByText(/Save Changes/)).toBeTruthy();

      Object.defineProperty(document, 'hidden', { configurable: true, value: false });
      act(() => {
        window.dispatchEvent(new Event('focus'));
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
        await Promise.resolve();
      });

      expect(verifyCalls).toBe(1);
      expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
      expect(useWizardStore.getState().status?.discord_bot?.message_content_intent).toBe(true);
    } finally {
      Object.defineProperty(document, 'hidden', { configurable: true, value: false });
      vi.useRealTimers();
    }
  });

  it('rechecks Message Content Intent on manual Recheck click with in-flight guard', async () => {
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
    let resolveVerify!: (res: Response) => void;
    let verifyCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        verifyCalls++;
        return new Promise<Response>((resolve) => {
          resolveVerify = resolve;
        });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(
      screen.getByText(
        'Enable Message Content Intent and pick a default channel so your bot can reply in your server.',
      ),
    ).toBeTruthy();

    const recheckBtn = screen.getByRole('button', { name: 'Recheck' }) as HTMLButtonElement;
    fireEvent.click(recheckBtn);
    expect(screen.getByRole('button', { name: 'Checking…' })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Checking…' }) as HTMLButtonElement).disabled).toBe(true);

    // Concurrent focus event while in flight is ignored by the in-flight guard.
    window.dispatchEvent(new Event('focus'));
    await new Promise((r) => setTimeout(r, 200));
    expect(verifyCalls).toBe(1);

    resolveVerify(
      new Response(
        JSON.stringify({
          id: '99',
          username: 'minimal_bot',
          message_content_intent: true,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await waitFor(() => {
      expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: 'Recheck' })).toBeNull();
    // Still missing default channel, so hero stays in Finish Discord Setup with channel-only subtitle.
    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(
      screen.getByText('Choose a default Discord channel so your assistant knows where to reply and send alerts.'),
    ).toBeTruthy();
  });

  it('keeps disabled intent warning and re-enables Recheck when verify fails transiently', async () => {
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
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        return new Response(JSON.stringify({ error: 'discord timeout' }), { status: 502 });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.click(screen.getByRole('button', { name: 'Recheck' }));

    await waitFor(() => {
      expect((screen.getByRole('button', { name: 'Recheck' }) as HTMLButtonElement).disabled).toBe(false);
    });
    expect(screen.getByText('Message Content Intent disabled')).toBeTruthy();
  });

  it('blocks intent recheck during pending replacement token verify so new bot applies and Verify re-enables', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '99',
          username: 'old_bot',
          message_content_intent: false,
        },
      },
    });
    let resolveReplacement!: (res: Response) => void;
    let emptyVerifyCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        const body = JSON.parse(String(init?.body ?? '{}')) as { bot_token?: string };
        if (!body.bot_token) {
          emptyVerifyCalls++;
          return new Response(
            JSON.stringify({ id: '99', username: 'old_bot', message_content_intent: false }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Promise<Response>((resolve) => {
          resolveReplacement = resolve;
        });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'new-replacement-token' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByRole('button', { name: 'Verifying…' })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Recheck' }) as HTMLButtonElement).disabled).toBe(true);

    // Focus while replacement token is verifying must not trigger a recheck or cancel verifyToken.
    window.dispatchEvent(new Event('focus'));
    await new Promise((r) => setTimeout(r, 200));
    expect(emptyVerifyCalls).toBe(0);

    resolveReplacement(
      new Response(
        JSON.stringify({ id: '100', username: 'new_bot', message_content_intent: true }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await waitFor(() => {
      expect(screen.getByText('@new_bot')).toBeTruthy();
    });
    expect((screen.getByRole('button', { name: 'Verify' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
  });

  it('sends POST saveDiscordChannel on select and manual Save, keeps lookup GET read-only, and surfaces save errors', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          message_content_intent: true,
        },
      },
    });
    let failSave = false;
    const calls: Array<{ method: string; url: string; body: string; setupHeader: string | null }> = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const method = init?.method ?? 'GET';
      const headers = new Headers(init?.headers);
      calls.push({
        method,
        url,
        body: String(init?.body ?? ''),
        setupHeader: headers.get('X-Aerial-Setup'),
      });
      if (url.endsWith('/discord/channels')) {
        return new Response(
          JSON.stringify({
            channels: [
              { id: '100000000000000001', name: 'general', guild_id: 'g1', guild_name: 'Asticassia' },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/discord/channel/')) {
        if (method === 'POST' && failSave) {
          return new Response(JSON.stringify({ error: 'failed to open channel PR' }), { status: 502 });
        }
        const id = url.split('/').pop() ?? '';
        return new Response(
          JSON.stringify({
            id,
            name: id === '100000000000000001' ? 'general' : 'manual-room',
            guild_id: 'g1',
            guild_name: 'Asticassia',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);

    // Manual typing triggers read-only GET only (never POST).
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), {
      target: { value: '200000000000000002' },
    });
    await waitFor(() => {
      expect(screen.getByText('#manual-room in Asticassia')).toBeTruthy();
    });
    expect(calls.filter((c) => c.url.includes('/discord/channel/') && c.method === 'POST')).toHaveLength(0);
    expect(calls.some((c) => c.url.includes('/discord/channel/200000000000000002') && c.method === 'GET')).toBe(true);

    // Explicit manual Save button sends POST with X-Aerial-Setup: 1.
    fireEvent.click(screen.getByRole('button', { name: 'Change default Discord channel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(
        calls.some(
          (c) =>
            c.url.includes('/discord/channel/200000000000000002') &&
            c.method === 'POST' &&
            c.setupHeader === '1',
        ),
      ).toBe(true);
    });

    // Dropdown select sends POST and surfaces error banner when saving fails.
    failSave = true;
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    await waitFor(() => {
      expect(screen.getByText('failed to open channel PR')).toBeTruthy();
    });
    expect(
      calls.some(
        (c) =>
          c.url.includes('/discord/channel/100000000000000001') &&
          c.method === 'POST' &&
          c.setupHeader === '1',
      ),
    ).toBe(true);
  });

  it('passes confirm_replace true on replace verify and omits it on initial verify', async () => {
    const verifyBodies: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/discord/verify')) {
        verifyBodies.push(JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>);
        return new Response(JSON.stringify({ id: '123', username: 'aerial_bot', message_content_intent: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({ channels: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'first-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => {
      expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    });
    expect(verifyBodies[0]).toEqual({ bot_token: 'first-tok' });

    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'replacement-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => {
      expect(verifyBodies).toHaveLength(2);
    });
    expect(verifyBodies[1]).toEqual({ bot_token: 'replacement-tok', confirm_replace: true });
  });

  it('handles save loading state, stale save responses, non-Error rejections, and first-boot close on save', async () => {
    const saveResolvers: Array<{ resolve: (v: { id: string; name: string }) => void; reject: (e: unknown) => void }> = [];
    const saveDiscordChannel = vi.fn(
      () =>
        new Promise<{ id: string; name: string }>((resolve, reject) => {
          saveResolvers.push({ resolve, reject });
        }),
    );
    const baseClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        if (url.endsWith('/discord/channels')) {
          return new Response(
            JSON.stringify({
              channels: [
                { id: '100000000000000001', name: 'general' },
                { id: '100000000000000002', name: 'ops' },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(JSON.stringify({ id: '100000000000000001', name: 'general' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }),
    });
    useWizardStore.setState({
      status: {
        mode: 'first_boot',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: { id: '123', username: 'aerial_bot', message_content_intent: true },
      },
      apiClient: { ...baseClient, saveDiscordChannel },
    });

    render(<DiscordStep />);
    await screen.findByLabelText('Default Discord Channel');

    // First selection in first_boot triggers a save; reopen editor to verify in-flight Saving… and stale handling.
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#ops' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    expect(saveResolvers).toHaveLength(2);

    // Resolve stale first request -> ignored.
    saveResolvers[0]!.resolve({ id: '100000000000000001', name: 'stale' });
    await act(async () => {});
    expect(screen.queryByText('#stale')).toBeNull();

    // Resolve latest request -> closes first-boot editor.
    saveResolvers[1]!.resolve({ id: '100000000000000002', name: 'ops' });
    await waitFor(() => {
      expect(screen.getByText('#ops')).toBeTruthy();
    });
    expect(screen.queryByLabelText('Default Discord Channel')).toBeNull();

    // Reopen and trigger a non-Error rejection to verify fallback message.
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    const manualSaveBtn = screen.getByRole('button', { name: 'Save' });
    fireEvent.click(manualSaveBtn);
    saveResolvers[2]!.reject('boom');
    await waitFor(() => {
      expect(screen.getByText('Unable to save default Discord channel.')).toBeTruthy();
    });

    // Trigger two overlapping saves and reject the stale one -> error ignored.
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle channel list' }));
    fireEvent.click(await screen.findByRole('option', { name: '#ops' }));
    saveResolvers[3]!.reject(new Error('stale error'));
    saveResolvers[4]!.resolve({ id: '100000000000000002', name: 'ops' });
    await waitFor(() => {
      expect(screen.queryByText('stale error')).toBeNull();
    });
  });
});
