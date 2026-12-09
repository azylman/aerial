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
      default_model: 'gemini-2.5-pro',
      models: ['gemini-2.5-pro', 'gemini-2.5-flash'],
      secret_keys: ['GEMINI_HARNESS_API_KEY'],
      supports_cli_login: true,
    },
    {
      id: 'claude',
      display_name: 'Claude Code',
      default_model: 'claude-sonnet-4',
      models: ['claude-sonnet-4'],
      secret_keys: ['CLAUDE_CODE_OAUTH_TOKEN'],
      supports_cli_login: false,
    },
    {
      id: 'local',
      display_name: 'Local Engine',
      models: [],
      secret_keys: [],
      supports_cli_login: false,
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
      setupToken: null,
      currentStep: 4,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      selectedAddons: [],
      theme: 'dark',
      banner: null,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('loads engines, saves manual credentials, and navigates between steps', async () => {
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

    await waitFor(() => {
      expect(screen.getByText('Antigravity')).toBeTruthy();
    });
    expect(screen.getByText('Configured')).toBeTruthy();
    expect(screen.getAllByText('Not configured').length).toBe(2);

    fireEvent.change(screen.getByLabelText('Model', { selector: '#model-agy' }), {
      target: { value: 'gemini-2.5-flash' },
    });

    const saveButtons = screen.getAllByRole('button', { name: 'Save Credentials' });
    fireEvent.click(saveButtons[0]!);
    expect(screen.getByText('Enter at least one credential for Antigravity.')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('GEMINI_HARNESS_API_KEY'), {
      target: { value: 'secret-key-123' },
    });
    fireEvent.click(saveButtons[0]!);

    await waitFor(() => {
      expect(screen.getByText('Saved credentials for Antigravity.')).toBeTruthy();
    });
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(3);

    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(useWizardStore.getState().currentStep).toBe(5);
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
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('not found', { status: 404 });
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<EnginesStep />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Sign in with Antigravity' })).toBeTruthy();
    });

    vi.useFakeTimers();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Antigravity' }));
    });

    expect(screen.getByText('ABCD-1234')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    // Pause polling while document is hidden
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
      vi.advanceTimersByTime(4000);
    });
    expect(pollCount).toBe(0);

    // Submit code
    fireEvent.change(screen.getByLabelText('Verification Code'), {
      target: { value: 'code-999' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    });

    // Resume visibility triggers immediate poll (1st: error), then interval polls (2nd: session.error, 3rd: completed)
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
    expect(screen.getByText('CLI sign-in completed for agy.')).toBeTruthy();
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);
  });

  it('cancels an active CLI login and handles engine load errors', async () => {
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
      expect(screen.getByRole('button', { name: 'Sign in with Antigravity' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Antigravity' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Cancel Login' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Cancel Login' }));
    await waitFor(() => {
      expect(screen.getByText('CLI login cancelled.')).toBeTruthy();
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

  it('handles CLI login start/code/cancel/poll errors, default toggle, and save auth errors', async () => {
    let failStart = true;
    let failCode = true;
    let failCancel = true;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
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

    const checkboxes = screen.getAllByRole('checkbox');
    fireEvent.click(checkboxes[1]!);

    fireEvent.change(screen.getByLabelText('CLAUDE_CODE_OAUTH_TOKEN'), {
      target: { value: 'tok-1' },
    });
    const saveButtons = screen.getAllByRole('button', { name: 'Save Credentials' });
    fireEvent.click(saveButtons[1]!);
    await waitFor(() => {
      expect(screen.getByText('auth save failed')).toBeTruthy();
    });

    // Start login fails first
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Antigravity' }));
    await waitFor(() => {
      expect(screen.getByText('login start failed')).toBeTruthy();
    });

    // Start login succeeds second
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Antigravity' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Submit Code' })).toBeTruthy();
    });

    // Empty code validation
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    expect(screen.getByText('Please enter the verification code.')).toBeTruthy();

    // Cancel fails
    fireEvent.click(screen.getByRole('button', { name: 'Cancel Login' }));
    await waitFor(() => {
      expect(screen.getByText('cancel failed')).toBeTruthy();
    });

    // Submit code fails then succeeds
    fireEvent.change(screen.getByLabelText('Verification Code'), { target: { value: '123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => {
      expect(screen.getByText('bad code')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => {
      expect(screen.getByText('CLI sign-in completed for agy.')).toBeTruthy();
    });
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
      expect(screen.getByRole('button', { name: 'Sign in with Antigravity' })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Antigravity' }));
    expect(screen.getByRole('button', { name: 'Starting Sign-In…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Submit Code' })).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('Verification Code'), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    expect(screen.getByRole('button', { name: 'Submitting…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Submitting…' })).toBeNull();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Cancel Login' }));
    expect(screen.getByRole('button', { name: 'Cancelling…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByText('CLI login cancelled.')).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('GEMINI_HARNESS_API_KEY'), { target: { value: 'k' } });
    fireEvent.click(screen.getAllByRole('button', { name: 'Save Credentials' })[0]!);
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    release();

    await waitFor(() => {
      expect(screen.getByText('Saved credentials for Antigravity.')).toBeTruthy();
    });
  });
});
