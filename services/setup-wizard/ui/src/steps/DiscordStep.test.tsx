import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import type { StatusResponse } from '../api/schemas';
import { useWizardStore } from '../store/wizardStore';
import { jsonResponse, requestUrl, resetWizardStore, setDocHidden, setMockFetch } from '../test/wizardFixtures';
import DiscordStep from './DiscordStep';

const DEFAULT_BOT = {
  id: '123',
  username: 'aerial_bot',
  global_name: 'Aerial Bot',
  invite_url: 'https://discord.com/oauth2/authorize?client_id=123',
};

const EMPTY_CHANNELS = { channels: [] };

function setDiscordState(
  statusOverrides: Omit<Partial<StatusResponse>, 'discord_bot'> & { discord_bot?: StatusResponse['discord_bot'] | undefined } = {},
  stateOverrides: Partial<ReturnType<typeof useWizardStore.getState>> = {},
) {
  const { discord_bot, ...rest } = statusOverrides;
  const status: StatusResponse = {
    mode: 'day2',
    configured_keys: { DISCORD_BOT_TOKEN: true },
    ...('discord_bot' in statusOverrides ? (discord_bot ? { discord_bot } : {}) : { discord_bot: DEFAULT_BOT }),
    ...rest,
  };
  useWizardStore.setState({ status, ...stateOverrides });
}

function channelPayload(id: string, name: string, guild_id?: string, guild_name?: string) {
  return {
    id,
    name,
    ...(guild_id ? { guild_id } : {}),
    ...(guild_name ? { guild_name } : {}),
  };
}

describe('DiscordStep', () => {
  beforeEach(() => {
    resetWizardStore({
      status: { mode: 'first_boot', configured_keys: {} },
      currentStep: 2,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('verifies Discord bot token, updates store brand chrome, and navigates', async () => {
    let resolveVerify!: () => void;
    const verifyPromise = new Promise<Response>((resolve) => {
      resolveVerify = () =>
        resolve(jsonResponse({
          id: '123',
          username: 'aerial_bot',
          global_name: 'Aerial Bot',
          suggested_name: 'Gundam Aerial',
          avatar_url: 'https://cdn.example/bot.png',
          invite_url: DEFAULT_BOT.invite_url,
          message_content_intent: true,
        }));
    });
    setMockFetch(async (input) =>
      requestUrl(input).includes('/discord/channel/')
        ? jsonResponse(channelPayload('123456789012345678', 'general', '987654321098765432', 'Asticassia'))
        : verifyPromise,
    );

    render(<DiscordStep />);
    expect(screen.getByRole('heading', { name: 'Connect Discord' })).toBeTruthy();
    expect(screen.getByText('Saved securely')).toBeTruthy();
    expect(screen.getByText('Connect your Discord bot')).toBeTruthy();
    expect(screen.getByText('Choose your default channel')).toBeTruthy();
    // Step 2 stays collapsed until the bot token is verified.
    expect(screen.queryByLabelText('Default Discord Channel ID')).toBeNull();
    expect(screen.queryByText('Need help getting a Discord Channel ID?')).toBeNull();
    const continueBtn = screen.getByRole('button', { name: 'Continue' });
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.hasAttribute('disabled')).toBe(false);
    expect(continueBtn.parentElement?.getAttribute('tabindex')).toBeNull();

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'bot-secret-token' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByRole('button', { name: 'Verifying…' })).toBeTruthy();

    resolveVerify();
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy());
    expect(screen.getByAltText('aerial_bot avatar')).toBeTruthy();
    for (const shown of ['@aerial_bot', 'Bot connected', 'Message Content Intent enabled', 'Default channel selected', 'Replace Discord bot token']) {
      expect(screen.getByText(shown)).toBeTruthy();
    }
    for (const hidden of ['Verified Discord bot @aerial_bot.', 'Message Content Intent disabled', 'Change default Discord channel', 'Need help getting a Discord bot token?']) {
      expect(screen.queryByText(hidden)).toBeNull();
    }
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(useWizardStore.getState().avatarUrl).toBe('https://cdn.example/bot.png');
    expect(useWizardStore.getState().assistantName).toBe('Gundam Aerial');
    expect(useWizardStore.getState().completedSteps[2]).toBe(true);

    // Step 2 expands with manual channel ID disclosure.
    expect(screen.getByText('Enter channel ID manually')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '123456789012345678' } });
    expect(useWizardStore.getState().discordChannelId).toBe('123456789012345678');

    await waitFor(() => expect(screen.getByText('#general in Asticassia')).toBeTruthy());
    expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
    expect(screen.getByText('Default channel selected (#general)')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Change' })).toBeTruthy();
    expect(screen.queryByLabelText('Default Discord Channel ID')).toBeNull();
    expect(screen.queryByText(/Verified —/)).toBeNull();
    expect(screen.queryByText('Enter channel ID manually')).toBeNull();
    expect(screen.queryByText('Change default Discord channel')).toBeNull();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);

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
    setDiscordState({ discord_bot: undefined });
    setMockFetch(async () => jsonResponse({ error: 'invalid bot token' }, 400));

    render(<DiscordStep />);
    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Discord bot token configured')).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.getByText('Enter channel ID manually')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBe('true');
    expect(screen.queryByText('Need help getting a Discord bot token?')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByText('Please paste your Discord bot token.')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'bad-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => expect(screen.getByText('invalid bot token')).toBeTruthy());
  });

  it.each([
    ['99', 'minimal_bot', 'https://discord.com/developers/applications/99/bot'],
    ['', 'no_id_bot', 'https://discord.com/developers/applications'],
  ])('shows warning deep-link when Message Content Intent is disabled (bot id=%j)', (id, username, expectedHref) => {
    setDiscordState({ discord_bot: { id, username, message_content_intent: false } });
    render(<DiscordStep />);
    expect(screen.getAllByText('Message Content Intent disabled').length).toBeGreaterThan(0);
    const link = screen.getByRole('link', { name: 'Enable in Developer Portal' }) as HTMLAnchorElement;
    expect(link.href).toBe(expectedHref);
    expect(link.target).toBe('_blank');
    expect(link.rel).toBe('noopener noreferrer');
    expect(screen.getByText(`@${username}`)).toBeTruthy();
  });

  it('verifies a minimal bot response without avatar or suggested name', async () => {
    useWizardStore.setState({ status: null, assistantName: 'Custom' });
    setMockFetch(async () => jsonResponse({ id: '7', username: 'plain_bot' }));

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'tok-7' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));

    await waitFor(() => expect(screen.getByText('@plain_bot')).toBeTruthy());
    expect(screen.queryByText('Verified Discord bot @plain_bot.')).toBeNull();
    expect(useWizardStore.getState().assistantName).toBe('Custom');
  });

  it('hides invite link and disables Continue when only bot token is configured', () => {
    setDiscordState({ discord_bot: { ...DEFAULT_BOT, message_content_intent: true } });
    render(<DiscordStep />);
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Check again' })).toBeNull();
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBe('true');
  });

  it('resolves Discord channel name with guild, strips leading hash, hides invite, and enables Continue', async () => {
    setDiscordState();
    setMockFetch(async () => jsonResponse(channelPayload('123456789012345678', '#suletta-dev', '987654321098765432', 'Asticassia')));

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '123456789012345678' } });
    expect(screen.getByText('Checking channel…')).toBeTruthy();

    await waitFor(() => expect(screen.getAllByText('#suletta-dev in Asticassia').length).toBeGreaterThan(0));
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
  });

  it('shows invite callout when channel resolution fails, disables Continue, and unlocks on Check again', async () => {
    setDiscordState();
    let shouldSucceed = false;
    setMockFetch(async () =>
      shouldSucceed
        ? jsonResponse(channelPayload('123456789012345678', 'suletta-dev'))
        : jsonResponse({ error: 'forbidden' }, 403),
    );

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '123456789012345678' } });

    await waitFor(() => {
      expect(screen.getByText("Aerial Bot isn't in that server or can't access this channel yet.")).toBeTruthy();
    });
    expect((screen.getByRole('link', { name: 'Invite to Server' }) as HTMLAnchorElement).href).toBe(DEFAULT_BOT.invite_url);
    expect(screen.getByRole('button', { name: 'Check again' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBe('true');
    expect(useWizardStore.getState().discordChannelName).toBe('');

    shouldSucceed = true;
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    await waitFor(() => expect(screen.getAllByText('#suletta-dev').length).toBeGreaterThan(0));
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
  });

  it('re-checks channel access on window focus while in invite error state', async () => {
    setDiscordState();
    let shouldSucceed = false;
    setMockFetch(async () =>
      shouldSucceed
        ? jsonResponse(channelPayload('123456789012345678', 'command-deck', undefined, 'Earth House'))
        : jsonResponse({ error: 'not found' }, 404),
    );

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '123456789012345678' } });

    await waitFor(() => expect(screen.getByRole('button', { name: 'Check again' })).toBeTruthy());
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBe('true');

    // Flush passive useEffect so the window focus listener for the error state is attached.
    await act(async () => {});
    shouldSucceed = true;
    fireEvent(window, new Event('focus'));

    await waitFor(() => expect(screen.getAllByText('#command-deck in Earth House').length).toBeGreaterThan(0), { timeout: 3000 });
    expect(screen.queryByRole('link', { name: 'Invite to Server' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('renders server-hydrated channel summary strip, auto-fetches channels, and tucks editor in collapsible disclosure', () => {
    const fetchMock = setMockFetch(async () => jsonResponse(EMPTY_CHANNELS));
    setDiscordState(
      {
        discord_bot: { ...DEFAULT_BOT, message_content_intent: true },
        discord_channel: channelPayload('123456789012345678', 'aerial-dev', '987654321098765432', 'Asticassia'),
      },
      { discordChannelId: '123456789012345678', discordChannelName: 'aerial-dev' },
    );

    render(<DiscordStep />);
    for (const text of ['Message Content Intent enabled', '#aerial-dev in Asticassia', '123456789012345678', 'Default channel', 'Enter channel ID manually']) {
      expect(screen.getByText(text)).toBeTruthy();
    }
    expect(screen.getByRole('button', { name: 'Change default Discord channel' }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByLabelText('Default Discord Channel ID')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('renders hydrated channel without guild name and falls back to live lookup when channel ID changes', async () => {
    setMockFetch(async () => jsonResponse(channelPayload('222222222222222222', 'ops-alerts')));
    setDiscordState(
      {
        discord_bot: { id: '123', username: 'aerial_bot' },
        discord_channel: channelPayload('123456789012345678', '#aerial-dev'),
      },
      { discordChannelId: '123456789012345678', discordChannelName: 'aerial-dev' },
    );

    render(<DiscordStep />);
    expect(screen.getByText('#aerial-dev')).toBeTruthy();
    expect(screen.queryByText(/#aerial-dev in /)).toBeNull();

    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '222222222222222222' } });
    await waitFor(() => expect(screen.getByText('#ops-alerts')).toBeTruthy());
    expect(screen.getByText('222222222222222222')).toBeTruthy();
  });

  it('keeps channel input mounted and focused when editing a hydrated channel ID', async () => {
    setMockFetch(async () => jsonResponse(channelPayload('222222222222222222', 'ops-alerts')));
    setDiscordState(
      {
        discord_bot: { id: '123', username: 'aerial_bot' },
        discord_channel: channelPayload('123456789012345678', 'aerial-dev'),
      },
      { discordChannelId: '123456789012345678', discordChannelName: 'aerial-dev' },
    );

    render(<DiscordStep />);
    const changeTrigger = screen.getByRole('button', { name: 'Change default Discord channel' });
    fireEvent.click(changeTrigger);
    expect(changeTrigger.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));

    const input = screen.getByLabelText('Default Discord Channel ID') as HTMLInputElement;
    input.focus();
    expect(document.activeElement).toBe(input);

    fireEvent.change(input, { target: { value: '12345678901234567' } });
    expect(document.activeElement).toBe(input);
    expect(screen.getByLabelText('Default Discord Channel ID')).toBe(input);

    fireEvent.change(input, { target: { value: '222222222222222222' } });
    expect(document.activeElement).toBe(input);
    await waitFor(() => expect(screen.getByText('#ops-alerts')).toBeTruthy());
    expect(document.activeElement).toBe(input);
    expect(changeTrigger.getAttribute('aria-expanded')).toBe('true');
  });

  it('lists accessible channels in a grouped dropdown, selects in 1 click, and tucks manual input', async () => {
    setDiscordState();
    const fetchMock = setMockFetch(async (input) => {
      const url = requestUrl(input);
      if (url.endsWith('/discord/channels')) {
        return jsonResponse({
          channels: [
            channelPayload('100000000000000001', 'general', 'g1', 'Asticassia'),
            channelPayload('100000000000000002', 'alerts', 'g2', 'Earth House'),
            channelPayload('100000000000000003', 'misc'),
          ],
        });
      }
      if (url.includes('/discord/channel/100000000000000002')) {
        return jsonResponse(channelPayload('100000000000000002', 'alerts', 'g2', 'Earth House'));
      }
      return jsonResponse({}, 404);
    });

    render(<DiscordStep />);
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    expect(screen.getByText('Asticassia')).toBeTruthy();
    expect(screen.getByText('Earth House')).toBeTruthy();
    fireEvent.keyDown(screen.getByLabelText('Default Discord Channel'), { key: 'Escape' });

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(screen.getByRole('button', { name: 'Enter channel ID manually' }).getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#alerts' }));
    expect(useWizardStore.getState().discordChannelId).toBe('100000000000000002');
    await waitFor(() => expect(screen.getByText('#alerts in Earth House')).toBeTruthy());
    expect(screen.queryByText(/Verified —/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' }).getAttribute('aria-disabled')).toBeNull();
    expect((screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows invite link when bot has zero channels and refreshes on window focus', async () => {
    setDiscordState();
    let channelsCall = 0;
    setMockFetch(async (input) => {
      if (requestUrl(input).endsWith('/discord/channels')) {
        channelsCall++;
        return jsonResponse(
          channelsCall === 1
            ? EMPTY_CHANNELS
            : { channels: [channelPayload('100000000000000001', 'general', 'g1', 'Asticassia')] },
        );
      }
      return jsonResponse({}, 404);
    });

    render(<DiscordStep />);
    expect(((await screen.findByRole('link', { name: 'Invite to Server' })) as HTMLAnchorElement).href).toBe(DEFAULT_BOT.invite_url);

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    expect(screen.getByText('Asticassia')).toBeTruthy();
  });

  it('auto-verifies Discord bot token immediately on paste without clicking Verify', async () => {
    let verifyCalls = 0;
    const pastedToken = ['fake_bot_token_part_one', 'part2', 'fake_bot_token_signature_12345'].join('.');
    setMockFetch(async (input, init) => {
      const url = requestUrl(input);
      if (url.endsWith('/discord/verify')) {
        verifyCalls++;
        expect((JSON.parse(String(init?.body ?? '{}')) as { bot_token?: string }).bot_token).toBe(pastedToken);
        return jsonResponse({ id: '123', username: 'pasted_bot', global_name: 'Pasted Bot', message_content_intent: true });
      }
      return url.endsWith('/discord/channels') ? jsonResponse(EMPTY_CHANNELS) : jsonResponse({}, 404);
    });

    render(<DiscordStep />);
    const input = screen.getByLabelText('Discord Bot Token');
    fireEvent.paste(input, { clipboardData: { getData: () => '   ' } });
    expect(verifyCalls).toBe(0);

    fireEvent.paste(input, { clipboardData: { getData: () => pastedToken } });
    await waitFor(() => expect(screen.getByText('@pasted_bot')).toBeTruthy());
    expect(verifyCalls).toBe(1);
    expect(screen.queryByText('Verified Discord bot @pasted_bot.')).toBeNull();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.queryByText('Change default Discord channel')).toBeNull();
  });

  it('auto-verifies a Discord-formatted token entered via autofill/change without clicking Verify', async () => {
    const autofilledToken = ['fake_autofill_part_one_1', 'part2', 'fake_autofill_signature_67890'].join('.');
    setMockFetch(async (input) =>
      requestUrl(input).endsWith('/discord/verify')
        ? jsonResponse({ id: '456', username: 'autofill_bot', message_content_intent: true })
        : jsonResponse(EMPTY_CHANNELS),
    );

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: autofilledToken } });
    await waitFor(() => expect(screen.getByText('@autofill_bot')).toBeTruthy());
    expect(screen.queryByText('Verified Discord bot @autofill_bot.')).toBeNull();
  });

  it('surfaces error immediately when an invalid token is pasted in day2 replace disclosure', async () => {
    setDiscordState({ discord_bot: { id: '123', username: 'existing_bot' } });
    setMockFetch(async (input) =>
      requestUrl(input).endsWith('/discord/verify')
        ? jsonResponse({ error: 'invalid bot token' }, 400)
        : jsonResponse(EMPTY_CHANNELS),
    );

    render(<DiscordStep />);
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    fireEvent.paste(screen.getByLabelText('Discord Bot Token'), { clipboardData: { getData: () => 'bad-pasted-token' } });
    await waitFor(() => expect(screen.getByText('invalid bot token')).toBeTruthy());
  });

  it('ignores stale verification responses when a newer token is pasted', async () => {
    const pendingResolvers: Array<(res: Response) => void> = [];
    setMockFetch(async (input) =>
      requestUrl(input).endsWith('/discord/verify')
        ? new Promise<Response>((resolve) => { pendingResolvers.push(resolve); })
        : jsonResponse(EMPTY_CHANNELS),
    );

    render(<DiscordStep />);
    const input = screen.getByLabelText('Discord Bot Token');
    for (const token of ['first-stale-token', 'second-stale-token', 'third-winner-token']) {
      fireEvent.paste(input, { clipboardData: { getData: () => token } });
    }
    expect(pendingResolvers).toHaveLength(3);

    pendingResolvers[2]!(jsonResponse({ id: '3', username: 'winner_bot', message_content_intent: true }));
    await waitFor(() => expect(screen.getByText('@winner_bot')).toBeTruthy());

    pendingResolvers[0]!(jsonResponse({ id: '1', username: 'stale_bot' }));
    pendingResolvers[1]!(jsonResponse({ error: 'stale error' }, 400));
    await act(async () => {});

    expect(screen.getByText('@winner_bot')).toBeTruthy();
    expect(screen.queryByText('@stale_bot')).toBeNull();
    expect(screen.queryByText('stale error')).toBeNull();
  });

  it('renders Replace Discord bot token disclosure in first_boot mode when Discord is configured', () => {
    setDiscordState({ mode: 'first_boot', discord_bot: undefined });
    render(<DiscordStep />);
    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Replace Discord bot token')).toBeTruthy();
    expect(screen.getByLabelText('Discord Bot Token')).toBeTruthy();
  });

  it('syncs guild_id and channel metadata into status.discord_channel on dropdown select and resolve', async () => {
    const channel = channelPayload('123456789012345678', 'aerial-dev', '987654321098765432', 'Asticassia');
    setDiscordState(
      { mode: 'first_boot', discord_bot: { id: '123', username: 'aerial_bot' } },
      { discordChannelId: '', discordChannelName: '' },
    );
    setMockFetch(async (input) =>
      requestUrl(input).includes('/discord/channels') ? jsonResponse({ channels: [channel] }) : jsonResponse(channel),
    );

    render(<DiscordStep />);
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#aerial-dev' }));
    expect(useWizardStore.getState().status?.discord_channel).toEqual(channel);
  });

  it('deduplicates focus and visibilitychange channel refreshes and skips when hidden', async () => {
    vi.useFakeTimers();
    try {
      setDiscordState({ mode: 'first_boot' });
      let channelsCalls = 0;
      setMockFetch(async (input) => {
        if (requestUrl(input).endsWith('/discord/channels')) {
          channelsCalls++;
          return jsonResponse(EMPTY_CHANNELS);
        }
        return jsonResponse({}, 404);
      });

      render(<DiscordStep />);
      await act(async () => { await Promise.resolve(); });
      expect(channelsCalls).toBe(1);

      setDocHidden(true);
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
        window.dispatchEvent(new Event('focus'));
      });
      await act(async () => { await vi.advanceTimersByTimeAsync(200); });
      expect(channelsCalls).toBe(1);

      setDocHidden(false);
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
        window.dispatchEvent(new Event('focus'));
      });
      await act(async () => { await vi.advanceTimersByTimeAsync(200); });
      expect(channelsCalls).toBe(2);
    } finally {
      setDocHidden(false);
      vi.useRealTimers();
    }
  });

  it('auto-rechecks disabled Message Content Intent on tab focus/visibilitychange and updates hero copy', async () => {
    vi.useFakeTimers();
    try {
      setDiscordState(
        {
          discord_bot: { id: '99', username: 'minimal_bot', message_content_intent: false },
          discord_channel: channelPayload('123456789012345678', 'aerial-dev', undefined, 'Asticassia'),
        },
        { discordChannelId: '123456789012345678', discordChannelName: 'aerial-dev' },
      );
      let verifyCalls = 0;
      setMockFetch(async (input, init) => {
        if (requestUrl(input).endsWith('/discord/verify')) {
          verifyCalls++;
          expect(JSON.parse(String(init?.body ?? '{}'))).toEqual({ bot_token: '' });
          return jsonResponse({ id: '99', username: 'minimal_bot', message_content_intent: true });
        }
        return jsonResponse(EMPTY_CHANNELS);
      });

      render(<DiscordStep />);
      expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
      expect(screen.queryByRole('link', { name: 'Enable Message Content Intent' })).toBeNull();
      expect(screen.getAllByRole('link', { name: 'Enable in Developer Portal' })).toHaveLength(1);
      expect(screen.getByText(/Save Changes/)).toBeTruthy();

      setDocHidden(false);
      act(() => { window.dispatchEvent(new Event('focus')); });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
        await Promise.resolve();
      });

      expect(verifyCalls).toBe(1);
      expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'Discord Connected' })).toBeTruthy();
      expect(useWizardStore.getState().status?.discord_bot?.message_content_intent).toBe(true);
    } finally {
      setDocHidden(false);
      vi.useRealTimers();
    }
  });

  it('rechecks Message Content Intent on manual Recheck click with in-flight guard', async () => {
    setDiscordState({ discord_bot: { id: '99', username: 'minimal_bot', message_content_intent: false } });
    let resolveVerify!: (res: Response) => void;
    let verifyCalls = 0;
    setMockFetch(async (input) => {
      if (requestUrl(input).endsWith('/discord/verify')) {
        verifyCalls++;
        return new Promise<Response>((resolve) => { resolveVerify = resolve; });
      }
      return jsonResponse(EMPTY_CHANNELS);
    });

    render(<DiscordStep />);
    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Enable Message Content Intent and pick a default channel so your bot can reply in your server.')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Recheck' }));
    expect((screen.getByRole('button', { name: 'Checking…' }) as HTMLButtonElement).disabled).toBe(true);

    // Concurrent focus event while in flight is ignored by the in-flight guard.
    window.dispatchEvent(new Event('focus'));
    await new Promise((r) => setTimeout(r, 200));
    expect(verifyCalls).toBe(1);

    resolveVerify(jsonResponse({ id: '99', username: 'minimal_bot', message_content_intent: true }));
    await waitFor(() => expect(screen.getByText('Message Content Intent enabled')).toBeTruthy());
    expect(screen.queryByRole('button', { name: 'Recheck' })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Finish Discord Setup' })).toBeTruthy();
    expect(screen.getByText('Choose a default Discord channel so your assistant knows where to reply and send alerts.')).toBeTruthy();
  });

  it('keeps disabled intent warning and re-enables Recheck when verify fails transiently', async () => {
    setDiscordState({ discord_bot: { id: '99', username: 'minimal_bot', message_content_intent: false } });
    setMockFetch(async (input) =>
      requestUrl(input).endsWith('/discord/verify')
        ? jsonResponse({ error: 'discord timeout' }, 502)
        : jsonResponse(EMPTY_CHANNELS),
    );

    render(<DiscordStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Recheck' }));
    await waitFor(() => expect((screen.getByRole('button', { name: 'Recheck' }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.getByText('Message Content Intent disabled')).toBeTruthy();
  });

  it('blocks intent recheck during pending replacement token verify so new bot applies and Verify re-enables', async () => {
    setDiscordState({ discord_bot: { id: '99', username: 'old_bot', message_content_intent: false } });
    let resolveReplacement!: (res: Response) => void;
    let emptyVerifyCalls = 0;
    setMockFetch(async (input, init) => {
      if (requestUrl(input).endsWith('/discord/verify')) {
        const body = JSON.parse(String(init?.body ?? '{}')) as { bot_token?: string };
        if (!body.bot_token) {
          emptyVerifyCalls++;
          return jsonResponse({ id: '99', username: 'old_bot', message_content_intent: false });
        }
        return new Promise<Response>((resolve) => { resolveReplacement = resolve; });
      }
      return jsonResponse(EMPTY_CHANNELS);
    });

    render(<DiscordStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'new-replacement-token' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(screen.getByRole('button', { name: 'Verifying…' })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Recheck' }) as HTMLButtonElement).disabled).toBe(true);

    window.dispatchEvent(new Event('focus'));
    await new Promise((r) => setTimeout(r, 200));
    expect(emptyVerifyCalls).toBe(0);

    resolveReplacement(jsonResponse({ id: '100', username: 'new_bot', message_content_intent: true }));
    await waitFor(() => expect(screen.getByText('@new_bot')).toBeTruthy());
    expect((screen.getByRole('button', { name: 'Verify' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByText('Message Content Intent enabled')).toBeTruthy();
  });

  it('sends POST saveDiscordChannel on select and manual Save, keeps lookup GET read-only, and surfaces save errors', async () => {
    setDiscordState({ discord_bot: { ...DEFAULT_BOT, message_content_intent: true } });
    let failSave = false;
    const calls: Array<{ method: string; url: string; setupHeader: string | null }> = [];
    setMockFetch(async (input, init) => {
      const url = requestUrl(input);
      const method = init?.method ?? 'GET';
      calls.push({ method, url, setupHeader: new Headers(init?.headers).get('X-Aerial-Setup') });
      if (url.endsWith('/discord/channels')) {
        return jsonResponse({ channels: [channelPayload('100000000000000001', 'general', 'g1', 'Asticassia')] });
      }
      if (url.includes('/discord/channel/')) {
        if (method === 'POST' && failSave) return jsonResponse({ error: 'failed to open channel PR' }, 502);
        const id = url.split('/').pop() ?? '';
        return jsonResponse(channelPayload(id, id === '100000000000000001' ? 'general' : 'manual-room', 'g1', 'Asticassia'));
      }
      return jsonResponse({}, 404);
    });

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Default Discord Channel ID'), { target: { value: '200000000000000002' } });
    await waitFor(() => expect(screen.getByText('#manual-room in Asticassia')).toBeTruthy());
    expect(calls.filter((c) => c.url.includes('/discord/channel/') && c.method === 'POST')).toHaveLength(0);
    expect(calls.some((c) => c.url.includes('/discord/channel/200000000000000002') && c.method === 'GET')).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Change default Discord channel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(calls.some((c) => c.url.includes('/discord/channel/200000000000000002') && c.method === 'POST' && c.setupHeader === '1')).toBe(true);
    });

    failSave = true;
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    await waitFor(() => expect(screen.getByText('failed to open channel PR')).toBeTruthy());
    expect(calls.some((c) => c.url.includes('/discord/channel/100000000000000001') && c.method === 'POST' && c.setupHeader === '1')).toBe(true);
  });

  it('passes confirm_replace true on replace verify and omits it on initial verify', async () => {
    const verifyBodies: Array<Record<string, unknown>> = [];
    setMockFetch(async (input, init) => {
      if (requestUrl(input).endsWith('/discord/verify')) {
        verifyBodies.push(JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>);
        return jsonResponse({ id: '123', username: 'aerial_bot', message_content_intent: true });
      }
      return jsonResponse(EMPTY_CHANNELS);
    });

    render(<DiscordStep />);
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'first-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => expect(screen.getByText('Replace Discord bot token')).toBeTruthy());
    expect(verifyBodies[0]).toEqual({ bot_token: 'first-tok' });

    fireEvent.click(screen.getByRole('button', { name: 'Replace Discord bot token' }));
    fireEvent.change(screen.getByLabelText('Discord Bot Token'), { target: { value: 'replacement-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => expect(verifyBodies).toHaveLength(2));
    expect(verifyBodies[1]).toEqual({ bot_token: 'replacement-tok', confirm_replace: true });
  });

  it('handles save loading state, stale save responses, non-Error rejections, and first-boot close on save', async () => {
    const saveResolvers: Array<{ resolve: (v: { id: string; name: string }) => void; reject: (e: unknown) => void }> = [];
    const saveDiscordChannel = vi.fn(
      () => new Promise<{ id: string; name: string }>((resolve, reject) => { saveResolvers.push({ resolve, reject }); }),
    );
    const baseClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async (input) =>
        requestUrl(input).endsWith('/discord/channels')
          ? jsonResponse({ channels: [channelPayload('100000000000000001', 'general'), channelPayload('100000000000000002', 'ops')] })
          : jsonResponse(channelPayload('100000000000000001', 'general')),
      ),
    });
    setDiscordState(
      { mode: 'first_boot', discord_bot: { id: '123', username: 'aerial_bot', message_content_intent: true } },
      { apiClient: { ...baseClient, saveDiscordChannel } },
    );

    render(<DiscordStep />);
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#ops' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    expect(saveResolvers).toHaveLength(2);

    saveResolvers[0]!.resolve({ id: '100000000000000001', name: 'stale' });
    await act(async () => {});
    expect(screen.queryByText('#stale')).toBeNull();

    saveResolvers[1]!.resolve({ id: '100000000000000002', name: 'ops' });
    await waitFor(() => expect(screen.getByText('#ops')).toBeTruthy());
    expect(screen.queryByLabelText('Default Discord Channel')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enter channel ID manually' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    saveResolvers[2]!.reject('boom');
    await waitFor(() => expect(screen.getByText('Unable to save default Discord channel.')).toBeTruthy());

    await screen.findByLabelText('Default Discord Channel');
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#general' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Toggle options' }));
    fireEvent.click(await screen.findByRole('option', { name: '#ops' }));
    saveResolvers[3]!.reject(new Error('stale error'));
    saveResolvers[4]!.resolve({ id: '100000000000000002', name: 'ops' });
    await waitFor(() => expect(screen.queryByText('stale error')).toBeNull());
  });
});
