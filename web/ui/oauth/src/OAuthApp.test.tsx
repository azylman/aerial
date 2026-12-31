import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  OAuthApp,
  parseOAuthState,
  sanitizeRelativeUrl,
  sanitizeReturnUrl,
} from './OAuthApp';

beforeEach(() => {
  window.history.replaceState(null, '', '/oauth/test');
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('URL sanitizers', () => {
  it('validates same-origin relative URLs', () => {
    expect(sanitizeRelativeUrl('/oauth/google/start')).toBe('/oauth/google/start');
    expect(sanitizeRelativeUrl('  /oauth/x/start?account=a  ')).toBe('/oauth/x/start?account=a');
    expect(sanitizeRelativeUrl('')).toBe('');
    expect(sanitizeRelativeUrl('//evil.example/phish')).toBe('');
    expect(sanitizeRelativeUrl('https://evil.example/phish')).toBe('');
    expect(sanitizeRelativeUrl('javascript:alert(1)')).toBe('');
    expect(sanitizeRelativeUrl('/ok\r\nHeader: 1')).toBe('');
    expect(sanitizeRelativeUrl('/\\evil')).toBe('');
  });

  it('validates safe return URLs and rejects unsafe schemes', () => {
    expect(sanitizeReturnUrl('discord://')).toBe('discord://');
    expect(
      sanitizeReturnUrl('discord://discord.com/channels/123456789012345678/987654321098765432'),
    ).toBe('discord://discord.com/channels/123456789012345678/987654321098765432');
    expect(sanitizeReturnUrl('/setup?step=done')).toBe('/setup?step=done');
    expect(sanitizeReturnUrl('./done')).toBe('./done');
    expect(sanitizeReturnUrl('../../?step=3&github_installed=1')).toBe(
      '../../?step=3&github_installed=1',
    );
    expect(sanitizeReturnUrl('')).toBe('');
    expect(sanitizeReturnUrl('https://evil.example')).toBe('');
    expect(sanitizeReturnUrl('//evil.example')).toBe('');
    expect(sanitizeReturnUrl('javascript:alert(1)')).toBe('');
    expect(sanitizeReturnUrl('discord://discord.com/channels/123/456')).toBe('');
    expect(sanitizeReturnUrl('/setup bad')).toBe('');
    expect(sanitizeReturnUrl('/setup\nHeader: 1')).toBe('');
    expect(sanitizeReturnUrl('../\tbad')).toBe('');
  });
});

describe('parseOAuthState', () => {
  it('returns fallback error state on missing or invalid JSON', () => {
    expect(parseOAuthState(null).variant).toBe('error');
    expect(parseOAuthState('   ').variant).toBe('error');
    expect(parseOAuthState('{bad json').variant).toBe('error');
    expect(parseOAuthState('[]').variant).toBe('error');
    expect(parseOAuthState('"str"').variant).toBe('error');
  });

  it('applies defaults for start, success, and error payloads and filters bad entries', () => {
    const start = parseOAuthState(
      JSON.stringify({
        variant: 'start',
        provider_label: 'Google',
        scope_rows: [
          null,
          { label: '   ' },
          { label: 'View calendar', icon_key: 'calendar' },
          { label: 'Verify identity', icon_key: '' },
        ],
        raw_scopes: ['calendar.readonly', 42, '   ', 'openid'],
        action_path: 'https://evil.example',
      }),
    );
    expect(start.heading).toBe('Connect Google');
    expect(start.message).toBe('Authorize Aerial to connect your Google account.');
    expect(start.buttonLabel).toBe('Continue with Google');
    expect(start.actionPath).toBe('');
    expect(start.scopeRows).toEqual([
      { label: 'View calendar', iconKey: 'calendar' },
      { label: 'Verify identity', iconKey: 'shield' },
    ]);
    expect(start.rawScopes).toEqual(['calendar.readonly', 'openid']);

    const successDiscord = parseOAuthState(
      JSON.stringify({
        variant: 'success',
        provider_label: 'X',
        return_url: 'discord://',
      }),
    );
    expect(successDiscord.heading).toBe('X Connected');
    expect(successDiscord.returnLabel).toBe('Return to Discord');

    const successLocal = parseOAuthState(
      JSON.stringify({
        variant: 'success',
        return_url: '/setup',
      }),
    );
    expect(successLocal.providerLabel).toBe('Account');
    expect(successLocal.returnLabel).toBe('Return to Aerial');

    const unknown = parseOAuthState(
      JSON.stringify({
        variant: 'bogus',
        scope_rows: 'nope',
        raw_scopes: 'nope',
      }),
    );
    expect(unknown.variant).toBe('error');
    expect(unknown.heading).toBe('Authorization Failed');
    expect(unknown.scopeRows).toEqual([]);
    expect(unknown.rawScopes).toEqual([]);
  });
});

describe('OAuthApp start screen', () => {
  it('renders provider badges, scopes, technical details, and prevents double submit', () => {
    const state = parseOAuthState(
      JSON.stringify({
        variant: 'start',
        heading: 'Connect Google',
        message: 'Authorize Aerial to connect your Google account.',
        provider_key: 'google',
        provider_label: 'Google',
        account: 'work@example.com',
        action_path: '/oauth/google/start',
        button_label: 'Continue with Google',
        scope_rows: [
          { label: 'Refresh tokens', icon_key: 'refresh' },
          { label: 'Read email', icon_key: 'mail' },
          { label: 'Read messages', icon_key: 'message' },
          { label: 'Read calendar', icon_key: 'calendar' },
          { label: 'Read files', icon_key: 'folder' },
          { label: 'View profile', icon_key: 'user' },
          { label: 'Manage tasks', icon_key: 'check' },
          { label: 'Custom scope', icon_key: 'shield' },
          { label: 'Unknown icon scope', icon_key: 'unknown-key' },
        ],
        raw_scopes: ['calendar.readonly', 'gmail.send'],
      }),
    );

    const { container } = render(<OAuthApp state={state} />);
    expect(screen.getByRole('heading', { name: 'Connect Google' })).toBeTruthy();
    expect(screen.getByText('work@example.com')).toBeTruthy();
    expect(screen.getByText('Aerial will be able to')).toBeTruthy();
    const expectedScopeLabels = [
      'Refresh tokens',
      'Read email',
      'Read messages',
      'Read calendar',
      'Read files',
      'View profile',
      'Manage tasks',
      'Custom scope',
      'Unknown icon scope',
    ];
    const scopeIconsByLabel = new Map<string, string>();
    for (const label of expectedScopeLabels) {
      const row = screen.getByText(label).closest('li');
      const iconMarkup = row?.querySelector('svg')?.innerHTML ?? '';
      expect(iconMarkup, `missing icon SVG for "${label}"`).not.toBe('');
      scopeIconsByLabel.set(label, iconMarkup);
    }
    const knownIconMarkups = expectedScopeLabels
      .slice(0, 8)
      .map((label) => scopeIconsByLabel.get(label));
    expect(new Set(knownIconMarkups).size).toBe(8);
    expect(scopeIconsByLabel.get('Unknown icon scope')).toBe(
      scopeIconsByLabel.get('Custom scope'),
    );
    expect(screen.getByText('Technical details')).toBeTruthy();
    expect(screen.getByText('calendar.readonly')).toBeTruthy();
    expect(screen.getByText('gmail.send')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Toggle color theme' })).toBeTruthy();

    const form = container.querySelector('form');
    expect(form?.getAttribute('method')).toBe('POST');
    expect(form?.getAttribute('action')).toBe('/oauth/google/start');

    const submitEvent = new Event('submit', { bubbles: true, cancelable: true });
    act(() => {
      form?.dispatchEvent(submitEvent);
    });
    expect(submitEvent.defaultPrevented).toBe(false);
    expect(screen.getByRole('button', { name: 'Redirecting...' })).toBeTruthy();

    const secondSubmit = new Event('submit', { bubbles: true, cancelable: true });
    act(() => {
      form?.dispatchEvent(secondSubmit);
    });
    expect(secondSubmit.defaultPrevented).toBe(true);
  });

  it('renders distinct provider marks, aliases twitter to x, and falls back to initial A', () => {
    const getProviderBadge = (providerKey: string, providerLabel: string): HTMLElement => {
      cleanup();
      const state = parseOAuthState(
        JSON.stringify({
          variant: 'start',
          provider_key: providerKey,
          provider_label: providerLabel,
        }),
      );
      const { container } = render(<OAuthApp state={state} />);
      expect(screen.queryByText('Aerial will be able to')).toBeNull();
      expect(screen.getByRole('button', { name: /Continue with/i })).toBeTruthy();
      const badges = container.querySelectorAll('section [aria-hidden="true"] > [data-tone="neutral"]');
      const providerBadge = badges[1] as HTMLElement | undefined;
      expect(providerBadge, `missing provider mark badge for "${providerKey}"`).toBeTruthy();
      return providerBadge!;
    };

    const distinctBrands = [
      'x',
      'google',
      'github',
      'discord',
      'bluesky',
      'openai',
      'anthropic',
      'stripe',
    ];
    const getMarkKey = (badge: HTMLElement): string => {
      const imgSrc = badge.querySelector('img')?.getAttribute('src');
      if (imgSrc) return imgSrc;
      const maskStyle = badge.querySelector('[data-slot="mask-icon"]')?.getAttribute('style') ?? '';
      return maskStyle;
    };
    const markByProvider = new Map<string, string>();
    for (const brand of distinctBrands) {
      const badge = getProviderBadge(brand, brand);
      const key = getMarkKey(badge);
      expect(key, `missing logo mark for "${brand}"`).not.toBe('');
      markByProvider.set(brand, key);
    }
    expect(new Set(markByProvider.values()).size).toBe(distinctBrands.length);

    const twitterBadge = getProviderBadge('twitter', 'twitter');
    expect(getMarkKey(twitterBadge)).toBe(markByProvider.get('x'));

    const fallbackBadge = getProviderBadge('custom-app', '---');
    expect(getMarkKey(fallbackBadge)).toBe('');
    expect(fallbackBadge.textContent?.trim()).toBe('A');
  });

  it('omits raw scopes disclosure when raw_scopes is empty', () => {
    const state = parseOAuthState(
      JSON.stringify({
        variant: 'start',
        provider_key: 'x',
        provider_label: 'X',
        scope_rows: [{ label: 'Read posts on X', icon_key: 'message' }],
        raw_scopes: [],
      }),
    );
    render(<OAuthApp state={state} />);
    expect(screen.getByText('Read posts on X')).toBeTruthy();
    expect(screen.queryByText('Technical details')).toBeNull();
  });
});

describe('OAuthApp success screen', () => {
  it('renders status banner, scrubs query string, and shows return link', () => {
    window.history.replaceState(null, '', '/oauth/x/callback?code=secret&state=abc');
    const state = parseOAuthState(
      JSON.stringify({
        variant: 'success',
        heading: 'X Connected',
        message: 'X is ready to use in Aerial.',
        provider_key: 'x',
        provider_label: 'X',
        account: 'aerial',
        popup_mode: false,
        return_url: 'discord://',
        return_label: 'Back to Discord',
        scrub_query: true,
      }),
    );

    render(<OAuthApp state={state} />);
    expect(window.location.search).toBe('');
    expect(screen.getByRole('heading', { name: 'X Connected' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('X is ready to use in Aerial.');
    expect(screen.getByText('You can safely close this tab now.')).toBeTruthy();

    const link = screen.getByRole('button', { name: 'Back to Discord' });
    expect(link.getAttribute('href')).toBe('discord://');
  });

  it('broadcasts completion and auto-closes in popup mode', () => {
    vi.useFakeTimers();
    const postMessage = vi.fn();
    const close = vi.fn();
    const windowClose = vi.fn();

    class FakeBroadcastChannel {
      constructor(public name: string) {}
      postMessage = postMessage;
      close = close;
    }

    vi.stubGlobal('BroadcastChannel', FakeBroadcastChannel);
    vi.stubGlobal('close', windowClose);

    const state = parseOAuthState(
      JSON.stringify({
        variant: 'success',
        provider_key: 'google',
        provider_label: 'Google',
        account: 'personal',
        popup_mode: true,
        scrub_query: false,
      }),
    );

    render(<OAuthApp state={state} />);
    expect(postMessage).toHaveBeenCalledWith({
      type: 'oauth-complete',
      provider: 'google',
      account: 'personal',
    });
    expect(close).toHaveBeenCalledTimes(1);
    expect(screen.getByText('Closing this window automatically...')).toBeTruthy();

    act(() => {
      vi.advanceTimersByTime(1200);
    });
    expect(windowClose).toHaveBeenCalledTimes(1);
    expect(screen.getByText('You can safely close this tab now.')).toBeTruthy();
  });

  it('handles BroadcastChannel and history.replaceState failures gracefully', () => {
    window.history.replaceState(null, '', '/oauth/cb?code=1');
    vi.spyOn(window.history, 'replaceState').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.stubGlobal('BroadcastChannel', function ThrowingChannel() {
      throw new Error('unavailable');
    });
    vi.stubGlobal('opener', {});

    const state = parseOAuthState(
      JSON.stringify({
        variant: 'success',
        provider_key: 'github',
        provider_label: 'GitHub',
        scrub_query: true,
      }),
    );

    const { unmount } = render(<OAuthApp state={state} />);
    expect(screen.getByRole('heading', { name: 'GitHub Connected' })).toBeTruthy();
    unmount();
  });
});

describe('OAuthApp error screen', () => {
  it('renders error alert banner, scrubs query, and displays validated try-again link', () => {
    window.history.replaceState(null, '', '/oauth/google/callback?error=access_denied');
    const state = parseOAuthState(
      JSON.stringify({
        variant: 'error',
        heading: 'Authorization Failed',
        message: 'state mismatch',
        provider_key: 'google',
        provider_label: 'Google',
        account: '<script>alert("xss")</script>',
        try_again_url: '/oauth/google/start',
        scrub_query: true,
      }),
    );

    render(<OAuthApp state={state} />);
    expect(window.location.search).toBe('');
    expect(screen.getByRole('alert').textContent).toContain('state mismatch');
    expect(screen.getByText('<script>alert("xss")</script>')).toBeTruthy();
    const retry = screen.getByRole('button', { name: 'Try Again' });
    expect(retry.getAttribute('href')).toBe('/oauth/google/start');
  });

  it('omits try-again button when try_again_url is empty or unsafe', () => {
    const state = parseOAuthState(
      JSON.stringify({
        variant: 'error',
        message: 'failed',
        try_again_url: 'javascript:alert(1)',
      }),
    );

    render(<OAuthApp state={state} />);
    expect(screen.queryByRole('button', { name: 'Try Again' })).toBeNull();
    expect(screen.getByText('You can close this tab or retry from Aerial.')).toBeTruthy();
  });
});
