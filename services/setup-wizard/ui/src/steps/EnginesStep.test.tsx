import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import { deriveCompletedSteps, useWizardStore } from '../store/wizardStore';
import EnginesStep from './EnginesStep';

const SAMPLE_ENGINES = {
  engines: [
    {
      id: 'agy',
      display_name: 'Antigravity',
      auth_modes: ['oauth', 'api_key'],
      default_model: 'gemini-4-neon-medium',
      models: [
        { id: 'gemini-4-neon-medium', display_name: 'Gemini 4 Neon (Medium)' },
        { id: 'gemini-4-neon-high', display_name: 'Gemini 4 Neon (High)' },
      ],
      secret_keys: ['GEMINI_HARNESS_API_KEY', 'ANTIGRAVITY_OAUTH_TOKEN'],
    },
    {
      id: 'claude',
      display_name: 'Claude Code',
      auth_modes: ['token'],
      default_model: 'claude-sonnet-4',
      models: [{ id: 'claude-sonnet-4', display_name: 'Claude Sonnet 4' }],
      secret_keys: ['CLAUDE_CODE_OAUTH_TOKEN'],
    },
    {
      id: 'local',
      display_name: 'Local Engine',
      auth_modes: [],
      models: [],
      secret_keys: [],
    },
  ],
};

describe('EnginesStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    useWizardStore.setState({
      view: { kind: 'ready' },
      status: { mode: 'day2', configured_keys: { CLAUDE_CODE_OAUTH_TOKEN: true } },
      currentStep: 4,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      selectedAddons: [],
      banner: null,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('loads engines, renders model display_name, saves manual credentials via disclosure, and navigates', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/auth')) {
        return new Response(
          JSON.stringify({
            engine: 'agy',
            stored_keys: ['GEMINI_HARNESS_API_KEY'],
            patch_needed: false,
            storage: 'infisical',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();

    await waitFor(() => {
      expect(screen.getByText('Antigravity')).toBeTruthy();
    });
    expect(screen.getByText('Configured')).toBeTruthy();
    // Configured engine (Claude Code) is selected by default; switch to Antigravity to test model list and manual save.
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByLabelText('Default Model'));
    expect(screen.getByRole('option', { name: 'Gemini 4 Neon (Medium)' })).toBeTruthy();
    expect(screen.getByRole('option', { name: 'Gemini 4 Neon (High)' })).toBeTruthy();

    fireEvent.click(screen.getByRole('option', { name: 'Gemini 4 Neon (High)' }));

    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();

    fireEvent.change(screen.getByLabelText('Gemini API Key'), {
      target: { value: 'secret-key-123' },
    });
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(5);
    });
    expect(screen.getByText('Configured for Antigravity')).toBeTruthy();
    expect(screen.getByText('Credentials are saved securely for Antigravity.')).toBeTruthy();
    expect(screen.queryByText('Signed in with Antigravity')).toBeNull();
    expect(screen.queryByText(/Browser sign-in completed/)).toBeNull();
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(3);
  });

  it('selects an engine when clicking card body text and supports radio keyboard navigation', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify(SAMPLE_ENGINES), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByText('Antigravity')).toBeTruthy();
    });

    const claudeRadio = screen.getByRole('radio', { name: /Claude Code/i });
    const agyRadio = screen.getByRole('radio', { name: /Antigravity/i });
    const claudeCard = claudeRadio.closest('label');
    const agyCard = agyRadio.closest('label');
    expect(claudeRadio.getAttribute('aria-checked')).toBe('true');
    expect(claudeCard?.getAttribute('data-selected')).toBe('true');
    expect(agyRadio.getAttribute('aria-checked')).toBe('false');
    expect(document.querySelector('[data-variant="default"] [data-variant="recessed"]')).toBeNull();

    // Click the engine name text inside the card body (not just the radio indicator circle).
    fireEvent.click(screen.getByText('Antigravity'));
    expect(agyRadio.getAttribute('aria-checked')).toBe('true');
    expect(agyCard?.getAttribute('data-selected')).toBe('true');
    expect(claudeRadio.getAttribute('aria-checked')).toBe('false');
    expect(claudeCard?.getAttribute('data-selected')).toBeNull();

    // Keyboard arrow navigation within RadioGroup moves focus and updates selection.
    agyRadio.focus();
    await act(async () => {
      fireEvent.keyDown(agyRadio, { key: 'ArrowRight' });
      await Promise.resolve();
    });
    expect(claudeRadio.getAttribute('aria-checked')).toBe('true');
    expect(claudeCard?.getAttribute('data-selected')).toBe('true');
    expect(document.activeElement).toBe(claudeRadio);
  });

  it('disables Continue until at least one engine is configured or a manual credential is typed', async () => {
    useWizardStore.setState({
      status: { mode: 'first_boot', configured_keys: {} },
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify(SAMPLE_ENGINES), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByText('Antigravity')).toBeTruthy();
    });

    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();
    const continueBtn = screen.getByRole('button', { name: 'Continue' });
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.hasAttribute('disabled')).toBe(false);
    expect(continueBtn.parentElement?.getAttribute('tabindex')).toBeNull();
    fireEvent.click(continueBtn);
    expect(useWizardStore.getState().currentStep).toBe(4);

    fireEvent.change(screen.getByLabelText('Gemini API Key'), {
      target: { value: 'typed-key' },
    });
    expect(continueBtn.getAttribute('aria-disabled')).toBeNull();
    expect((continueBtn as HTMLButtonElement).disabled).toBe(false);
  });

  it('advances an already-configured engine on Continue without re-posting saveEngineAuth', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('unexpected call', { status: 500 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByText('Claude Code')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(useWizardStore.getState().currentStep).toBe(5);
    expect(
      fetchMock.mock.calls.some(([input]) => String(input).endsWith('/engines/auth')),
    ).toBe(false);
  });

  it('runs interactive CLI login with code submission, visibility-paused polling, and completion', async () => {
    let pollCount = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-1',
            engine: 'agy',
            status: 'awaiting_code',
            needs_code: true,
            saved: false,
            auth_url: 'https://auth.example/device',
            user_code: 'ABCD-1234',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-1/code')) {
        return new Response(
          JSON.stringify({
            id: 'sess-1',
            engine: 'agy',
            status: 'verifying',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-1')) {
        pollCount += 1;
        if (pollCount === 1) {
          return new Response(JSON.stringify({ error: 'temporary poll glitch' }), { status: 500 });
        }
        if (pollCount === 2) {
          return new Response(
            JSON.stringify({
              id: 'sess-1',
              engine: 'agy',
              status: 'running',
              needs_code: false,
              saved: false,
              error: 'waiting for user approval',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(
          JSON.stringify({
            id: 'sess-1',
            engine: 'agy',
            status: 'completed',
            needs_code: false,
            saved: true,
            secret_key: 'ANTIGRAVITY_OAUTH_TOKEN',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();

    vi.useFakeTimers();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    });

    expect(screen.queryByText(/Status:/)).toBeNull();
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
      vi.advanceTimersByTime(4000);
    });
    expect(pollCount).toBe(0);

    fireEvent.change(screen.getByLabelText('Authorization Code'), {
      target: { value: 'code-999' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    });

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByText('temporary poll glitch')).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    expect(screen.getByText('waiting for user approval')).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });

    expect(pollCount).toBe(3);
    expect(screen.getByText('Signed in with Antigravity')).toBeTruthy();
    expect(screen.getByText('Signed in')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Sign-In Page' })).toBeNull();
    expect(screen.queryByText(/CLI sign-in completed/)).toBeNull();
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);
    expect(useWizardStore.getState().status?.configured_keys?.['ANTIGRAVITY_OAUTH_TOKEN']).toBe(true);

    // Re-authenticating from the inline signed-in panel works
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Sign in again' }));
    });
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
  });

  it('cancels an active CLI login with auth_url only', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-2',
            engine: 'agy',
            status: 'running',
            needs_code: false,
            saved: false,
            auth_url: 'https://auth.example/oauth',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-2') && init?.method === 'DELETE') {
        return new Response(
          JSON.stringify({
            id: 'sess-2',
            engine: 'agy',
            status: 'cancelled',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
    });
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(screen.getByText('Sign-in cancelled.')).toBeTruthy();
    });
  });

  it('displays error banner when loading engines fails', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ error: 'engines backend down' }), { status: 503 }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByText('engines backend down')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('engines backend down')).toBeNull();
  });

  it('switches engines, sets selected engine as default without a toggle, and handles CLI login and save errors', async () => {
    let failStart = true;
    let failCode = true;
    let failCancel = true;
    const postedPayloads: Array<{ url: string; body: Record<string, unknown> }> = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (init?.body && typeof init.body === 'string') {
        postedPayloads.push({ url, body: JSON.parse(init.body) as Record<string, unknown> });
      }
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/auth')) {
        return new Response(JSON.stringify({ error: 'auth save failed' }), { status: 500 });
      }
      if (url.endsWith('/engines/login/start')) {
        if (failStart) {
          failStart = false;
          return new Response(JSON.stringify({ error: 'login start failed' }), { status: 500 });
        }
        return new Response(
          JSON.stringify({
            id: 'sess-err',
            engine: 'agy',
            status: 'awaiting_code',
            needs_code: true,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-err/code')) {
        if (failCode) {
          failCode = false;
          return new Response(JSON.stringify({ error: 'bad code' }), { status: 400 });
        }
        return new Response(
          JSON.stringify({
            id: 'sess-err',
            engine: 'agy',
            status: 'completed',
            needs_code: false,
            saved: true,
            secret_key: 'ANTIGRAVITY_OAUTH_TOKEN',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-err') && init?.method === 'DELETE') {
        if (failCancel) {
          failCancel = false;
          return new Response(JSON.stringify({ error: 'cancel failed' }), { status: 500 });
        }
      }
      return new Response(JSON.stringify({ error: 'poll error' }), { status: 500 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByText('Claude Code')).toBeTruthy();
    });

    // Switch to Local Engine (no models, no secret_keys, no CLI login)
    fireEvent.click(screen.getByRole('radio', { name: /Local Engine/i }));
    expect(screen.queryByLabelText('Default Model')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Sign in with Browser' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();

    // Switch to Claude Code card — no redundant default-engine toggle should be shown
    fireEvent.click(screen.getByRole('radio', { name: /Claude Code/i }));
    expect(screen.queryByRole('checkbox')).toBeNull();

    fireEvent.change(screen.getByLabelText('Claude Sign-In Token'), {
      target: { value: 'tok-1' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => {
      expect(screen.getByText('auth save failed')).toBeTruthy();
    });
    expect(useWizardStore.getState().currentStep).toBe(4);
    expect(postedPayloads).toContainEqual(
      expect.objectContaining({
        url: expect.stringContaining('/engines/auth'),
        body: expect.objectContaining({ engine: 'claude', set_default: true }),
      }),
    );

    // Switch back to Antigravity for CLI login tests
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => {
      expect(screen.getByText('login start failed')).toBeTruthy();
    });
    expect(postedPayloads).toContainEqual(
      expect.objectContaining({
        url: expect.stringContaining('/engines/login/start'),
        body: expect.objectContaining({ engine: 'agy', set_default: true }),
      }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Submit Code' })).toBeTruthy();
    });

    expect((screen.getByRole('button', { name: 'Submit Code' }) as HTMLButtonElement).disabled).toBe(
      true,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(screen.getByText('cancel failed')).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('Authorization Code'), { target: { value: '123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => {
      expect(screen.getByText('bad code')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => {
      expect(screen.getByText('Signed in with Antigravity')).toBeTruthy();
    });
    expect(screen.queryByText(/CLI sign-in completed/)).toBeNull();
  });

  it('shows explicit loading states for CLI login start, submit, cancel, and credential save', async () => {
    let release!: () => void;
    const gate = () =>
      new Promise<void>((resolve) => {
        release = resolve;
      });

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      await gate();
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-load',
            engine: 'agy',
            status: 'awaiting_code',
            needs_code: true,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-load/code')) {
        return new Response(
          JSON.stringify({
            id: 'sess-load',
            engine: 'agy',
            status: 'running',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-load') && init?.method === 'DELETE') {
        return new Response(
          JSON.stringify({
            id: 'sess-load',
            engine: 'agy',
            status: 'cancelled',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          engine: 'agy',
          stored_keys: ['GEMINI_HARNESS_API_KEY'],
          patch_needed: false,
          storage: 'infisical',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    expect(screen.getByRole('button', { name: 'Starting Sign-In…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Submit Code' })).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('Authorization Code'), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    expect(screen.getByRole('button', { name: 'Submitting…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Submitting…' })).toBeNull();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('button', { name: 'Cancelling…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByText('Sign-in cancelled.')).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'k' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(5);
    });
  });

  it('hydrates configured state from server configured_keys on reload with manual copy', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true },
      },
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify(SAMPLE_ENGINES), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByText('Configured for Antigravity')).toBeTruthy();
    });
    expect(screen.getByText('Credentials are saved securely for Antigravity.')).toBeTruthy();
    expect(screen.queryByText('Signed in with Antigravity')).toBeNull();
    expect(screen.queryByText('Signed in')).toBeNull();
    const continueBtn = screen.getByRole('button', { name: 'Continue' });
    expect(continueBtn.getAttribute('aria-disabled')).toBeNull();
    expect((continueBtn as HTMLButtonElement).disabled).toBe(false);
  });

  it('persists active CLI login ID, resumes on mount, and clears on cancel or 404', async () => {
    window.localStorage.setItem('aerial-setup-active-cli-login', 'sess-resume');
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/sess-resume') && (!init?.method || init.method === 'GET')) {
        return new Response(
          JSON.stringify({
            id: 'sess-resume',
            engine: 'agy',
            status: 'awaiting_code',
            auth_url: 'https://auth.example.com/resume',
            needs_code: true,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/engines/login/sess-resume') && init?.method === 'DELETE') {
        return new Response(
          JSON.stringify({
            id: 'sess-resume',
            engine: 'agy',
            status: 'cancelled',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({ error: 'not found' }), { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
    });
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' }).getAttribute('href')).toBe(
      'https://auth.example.com/resume',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();
    });
  });

  it('clears stored CLI login ID on mount when session is already completed or 404', async () => {
    window.localStorage.setItem('aerial-setup-active-cli-login', 'sess-done');
    const fetchDone = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(
        JSON.stringify({
          id: 'sess-done',
          engine: 'agy',
          status: 'completed',
          needs_code: false,
          saved: true,
          secret_key: 'ANTIGRAVITY_OAUTH_TOKEN',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchDone }));

    const { unmount } = render(<EnginesStep />);
    await waitFor(() => {
      expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();
    });
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);
    unmount();

    window.localStorage.setItem('aerial-setup-active-cli-login', 'sess-missing');
    const fetchMissing = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({ error: 'not found' }), { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMissing }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();
    });
  });

  it('clears stored CLI login ID when startCLILogin returns terminal or poll returns 404', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let startCalls = 0;
      const fetchMock = vi.fn<typeof fetch>(async (input) => {
        const url = String(input);
        if (url.endsWith('/engines')) {
          return new Response(JSON.stringify(SAMPLE_ENGINES), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        if (url.endsWith('/engines/login/start')) {
          startCalls += 1;
          if (startCalls === 1) {
            return new Response(
              JSON.stringify({
                id: 'sess-instant',
                engine: 'agy',
                status: 'completed',
                needs_code: false,
                saved: true,
              }),
              { status: 200, headers: { 'Content-Type': 'application/json' } },
            );
          }
          return new Response(
            JSON.stringify({
              id: 'sess-poll404',
              engine: 'agy',
              status: 'pending',
              needs_code: false,
              saved: false,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(JSON.stringify({ error: 'not found' }), { status: 404 });
      });
      useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

      render(<EnginesStep />);
      await waitFor(() => {
        expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
      });
      fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
      expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();

      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
      await waitFor(() => {
        expect(startCalls).toBe(1);
      });
      expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();

      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
      await waitFor(() => {
        expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBe('sess-poll404');
      });

      await vi.advanceTimersByTimeAsync(2100);
      await waitFor(() => {
        expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();
      });
    } finally {
      vi.useRealTimers();
    }
  });

  it('persists selectedEngineId and selectedModels in localStorage and prefers configured engine when unpersisted', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify(SAMPLE_ENGINES), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    // With CLAUDE_CODE_OAUTH_TOKEN configured and nothing in localStorage, Claude Code is selected by default.
    const { unmount } = render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Claude Code/i }).getAttribute('aria-checked')).toBe('true');
    });

    // Switch to Antigravity and pick a non-default model.
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByLabelText('Default Model'));
    const highOpt = screen.getByRole('option', { name: 'Gemini 4 Neon (High)' });
    fireEvent.pointerDown(highOpt);
    fireEvent.pointerUp(highOpt);
    fireEvent.click(highOpt);
    expect(window.localStorage.getItem('aerial-setup-selected-engine')).toBe('agy');
    expect(JSON.parse(window.localStorage.getItem('aerial-setup-selected-models') ?? '{}')).toMatchObject({
      agy: 'gemini-4-neon-high',
    });

    // Remounting restores the persisted engine and model over the configured engine default.
    unmount();
    const { unmount: unmount2 } = render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i }).getAttribute('aria-checked')).toBe('true');
    });
    expect(screen.getByLabelText('Default Model').textContent).toContain('Gemini 4 Neon (High)');

    // Corrupt or non-object stored models fall back cleanly to defaults.
    unmount2();
    window.localStorage.setItem('aerial-setup-selected-models', 'not-json');
    const { unmount: unmount3 } = render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Default Model').textContent).toContain(
        'Gemini 4 Neon (Medium)',
      );
    });

    unmount3();
    window.localStorage.setItem('aerial-setup-selected-models', JSON.stringify(['invalid']));
    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Default Model').textContent).toContain(
        'Gemini 4 Neon (Medium)',
      );
    });
  });

  it('copies the OAuth device user_code to clipboard and shows Copied for 1500ms', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const writeTextMock = vi.fn<(text: string) => Promise<void>>(async () => {});
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: writeTextMock },
    });

    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-copy',
            engine: 'agy',
            status: 'waiting_for_user',
            auth_url: 'https://example.com/device',
            user_code: 'WXYZ-9876',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          id: 'sess-copy',
          engine: 'agy',
          status: 'waiting_for_user',
          auth_url: 'https://example.com/device',
          user_code: 'WXYZ-9876',
          needs_code: false,
          saved: false,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    const { unmount } = render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));

    await waitFor(() => {
      expect(screen.getByText('WXYZ-9876')).toBeTruthy();
    });

    const copyBtn = screen.getByRole('button', { name: 'Copy Code' });
    await act(async () => {
      fireEvent.click(copyBtn);
    });
    expect(writeTextMock).toHaveBeenCalledWith('WXYZ-9876');
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

    // Clicking again while Copied is active resets the timer cleanly.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copied' }));
    });
    expect(writeTextMock).toHaveBeenCalledTimes(2);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1550);
    });
    expect(screen.getByRole('button', { name: 'Copy Code' })).toBeTruthy();

    // Rejection is handled gracefully without switching to Copied.
    writeTextMock.mockRejectedValueOnce(new Error('denied'));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Code' }));
    });
    expect(screen.getByRole('button', { name: 'Copy Code' })).toBeTruthy();

    // Unmounting while a copy timer is active cleans up the timer without error.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Code' }));
    });
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
    const fetchCallsBeforeUnmount = fetchMock.mock.calls.length;
    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(fetchMock.mock.calls.length).toBe(fetchCallsBeforeUnmount);
  });

  it('guides code-paste Step 1 to Step 2, auto-focuses on window focus, and counts down 60s for agy', async () => {
    const startNow = new Date('2026-06-01T12:00:00.000Z');

    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-agy-step',
            engine: 'agy',
            status: 'awaiting_code',
            needs_code: true,
            saved: false,
            auth_url: 'https://accounts.google.com/o/oauth2/auth',
            updated_at: startNow.toISOString(),
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          id: 'sess-agy-step',
          engine: 'agy',
          status: 'awaiting_code',
          needs_code: true,
          saved: false,
          auth_url: 'https://accounts.google.com/o/oauth2/auth',
          updated_at: startNow.toISOString(),
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    const { unmount } = render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));

    vi.useFakeTimers();
    vi.setSystemTime(startNow);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    });

    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    // Never renders raw internal status enum
    expect(screen.queryByText(/Status: awaiting_code/i)).toBeNull();
    expect(screen.getByText('Expires in 1:00')).toBeTruthy();

    const openLink = screen.getByRole('link', { name: 'Open Sign-In Page' });
    const submitBtn = screen.getByRole('button', { name: 'Submit Code' }) as HTMLButtonElement;
    expect(openLink.getAttribute('data-variant')).toBe('primary');
    expect(submitBtn.getAttribute('data-variant')).toBe('secondary');
    expect(submitBtn.disabled).toBe(true);

    // Clicking Open Sign-In Page promotes Step 2 and demotes Step 1 button
    openLink.addEventListener('click', (e) => e.preventDefault());
    fireEvent.click(openLink);
    expect(openLink.getAttribute('data-variant')).toBe('secondary');
    expect(submitBtn.getAttribute('data-variant')).toBe('primary');
    expect(openLink.closest('li')?.querySelector('[data-slot="icon"][data-name="check"]')).toBeTruthy();

    // Returning focus to the window focuses the authorization code input
    const codeInput = screen.getByLabelText('Authorization Code') as HTMLInputElement;
    expect(document.activeElement).not.toBe(codeInput);
    fireEvent(window, new Event('focus'));
    expect(document.activeElement).toBe(codeInput);

    // Countdown ticks down every second
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(screen.getByText('Expires in 0:55')).toBeTruthy();

    const fetchCallsBeforeUnmount = fetchMock.mock.calls.length;
    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(fetchMock.mock.calls.length).toBe(fetchCallsBeforeUnmount);
  });

  it('renders transitional starting/completing states and device-code 2-step flow without raw status enums', async () => {
    let phase: 'starting' | 'device' | 'completing' = 'starting';
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        return new Response(
          JSON.stringify({
            id: 'sess-device',
            engine: 'agy',
            status: 'starting',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (phase === 'device') {
        return new Response(
          JSON.stringify({
            id: 'sess-device',
            engine: 'agy',
            status: 'awaiting_browser',
            needs_code: false,
            saved: false,
            auth_url: 'https://auth.openai.com/codex/device',
            user_code: 'ZXCV-4321',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          id: 'sess-device',
          engine: 'agy',
          status: 'completing',
          needs_code: false,
          saved: false,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));

    await waitFor(() => {
      expect(screen.getByText('Preparing sign-in link…')).toBeTruthy();
    });
    expect(screen.queryByText(/Status: starting/i)).toBeNull();

    phase = 'device';
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    expect(screen.queryByText(/Status: awaiting_browser/i)).toBeNull();
    expect(screen.getByText('Copy this one-time code:')).toBeTruthy();
    expect(screen.getByText('ZXCV-4321')).toBeTruthy();
    expect(document.querySelector('[data-variant="default"] [data-variant="recessed"]')).toBeNull();
    expect(screen.getByText('Open the sign-in page and enter the code above.')).toBeTruthy();
    expect(screen.getByText('Waiting for browser approval — updates automatically')).toBeTruthy();

    phase = 'completing';
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    expect(screen.getByText('Verifying and saving credentials…')).toBeTruthy();
    expect(screen.queryByText(/Status: completing/i)).toBeNull();
  });

  it('enables browser device-code login for codex engines advertising only device_code', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      if (String(input).endsWith('/engines')) {
        return new Response(
          JSON.stringify({
            engines: [
              {
                id: 'codex',
                display_name: 'OpenAI Codex',
                auth_modes: ['device_code'],
                default_model: 'gpt-6-luna',
                models: [
                  { id: 'gpt-6-luna', display_name: 'GPT-6 Luna' },
                  { id: 'gpt-5.6-luna', display_name: 'GPT-5.6 Luna' },
                ],
                secret_keys: ['CODEX_AUTH_JSON'],
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.setState({ status: { mode: 'day2', configured_keys: {} } });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /OpenAI Codex/i })).toBeTruthy();
    });
    expect(screen.getByText('Browser sign-in or key')).toBeTruthy();
    expect(screen.queryByText('Manual credential')).toBeNull();
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();
  });

  it('shows expired and generic failure recovery cards with one-click Try Again', async () => {
    let startAttempt = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/login/start')) {
        startAttempt += 1;
        if (startAttempt === 1) {
          return new Response(
            JSON.stringify({
              id: 'sess-exp',
              engine: 'agy',
              status: 'failed',
              needs_code: false,
              saved: false,
              error: 'login timed out after 60s',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        if (startAttempt === 2) {
          return new Response(
            JSON.stringify({
              id: 'sess-fail',
              engine: 'agy',
              status: 'failed',
              needs_code: false,
              saved: false,
              error: 'oauth server returned 502',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(
          JSON.stringify({
            id: 'sess-retry-ok',
            engine: 'agy',
            status: 'starting',
            needs_code: false,
            saved: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));

    await waitFor(() => {
      expect(screen.getByText('Sign-in link expired')).toBeTruthy();
    });
    expect(screen.getByText(/expire after 60 seconds/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Try Again' }));
    await waitFor(() => {
      expect(screen.getByText('Sign-in could not be completed')).toBeTruthy();
    });
    expect(screen.getByText('oauth server returned 502')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Try Again' }));
    await waitFor(() => {
      expect(screen.getByText('Preparing sign-in link…')).toBeTruthy();
    });
    expect(startAttempt).toBe(3);
  });

  it('persists changed Default Model via POST /api/engines/model on Continue', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true } },
    });
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/model')) {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        expect(body['engine']).toBe('agy');
        expect(body['model']).toBe('gemini-4-neon-high');
        return new Response(JSON.stringify({ engine: 'agy', model: 'gemini-4-neon-high' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Default Model')).toBeTruthy();
    });

    fireEvent.click(screen.getByLabelText('Default Model'));
    const highOpt = screen.getByRole('option', { name: 'Gemini 4 Neon (High)' });
    fireEvent.pointerDown(highOpt);
    fireEvent.pointerUp(highOpt);
    fireEvent.click(highOpt);
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(5);
    });
    expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith('/engines/model'))).toBe(true);
  });

  it('surfaces error banner and stays on step 4 when POST /api/engines/model fails', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true } },
    });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/engines')) {
        return new Response(JSON.stringify(SAMPLE_ENGINES), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/engines/model')) {
        return new Response(JSON.stringify({ error: 'model save rejected' }), { status: 500 });
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);
    await waitFor(() => {
      expect(screen.getByLabelText('Default Model')).toBeTruthy();
    });

    fireEvent.click(screen.getByLabelText('Default Model'));
    const highOpt2 = screen.getByRole('option', { name: 'Gemini 4 Neon (High)' });
    fireEvent.pointerDown(highOpt2);
    fireEvent.pointerUp(highOpt2);
    fireEvent.click(highOpt2);
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => {
      expect(screen.getByText('model save rejected')).toBeTruthy();
    });
    expect(useWizardStore.getState().currentStep).toBe(4);
  });
});
