import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useWizardStore } from '../store/wizardStore';
import { jsonResponse, requestUrl, resetWizardStore, setDocHidden, setMockFetch } from '../test/wizardFixtures';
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
    { id: 'local', display_name: 'Local Engine', auth_modes: [], models: [], secret_keys: [] },
  ],
};

function loginSession(id: string, status: string, overrides: Record<string, unknown> = {}) {
  return { id, engine: 'agy', status, needs_code: false, saved: false, ...overrides };
}

function setEnginesFetch(handler?: (url: string, init?: RequestInit) => Response | Promise<Response>) {
  return setMockFetch(async (input, init) => {
    const url = requestUrl(input);
    if (url.endsWith('/engines')) return jsonResponse(SAMPLE_ENGINES);
    return handler ? handler(url, init) : new Response('not found', { status: 404 });
  });
}

async function selectAntigravity() {
  await waitFor(() => expect(screen.getByRole('radio', { name: /Antigravity/i })).toBeTruthy());
  fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
}

function pickHighModel() {
  fireEvent.click(screen.getByLabelText('Default Model'));
  const highOpt = screen.getByRole('option', { name: 'Gemini 4 Neon (High)' });
  fireEvent.pointerDown(highOpt);
  fireEvent.pointerUp(highOpt);
  fireEvent.click(highOpt);
}

describe('EnginesStep', () => {
  beforeEach(() => {
    setDocHidden(false);
    resetWizardStore({
      status: { mode: 'day2', configured_keys: { CLAUDE_CODE_OAUTH_TOKEN: true } },
      currentStep: 4,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('loads engines, renders model display_name, saves manual credentials via disclosure, and navigates', async () => {
    setEnginesFetch((url) =>
      url.endsWith('/engines/auth')
        ? jsonResponse({ engine: 'agy', stored_keys: ['GEMINI_HARNESS_API_KEY'], patch_needed: false, storage: 'infisical' })
        : new Response('not found', { status: 404 }),
    );

    render(<EnginesStep />);
    expect(screen.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeTruthy();
    await waitFor(() => expect(screen.getByText('Antigravity')).toBeTruthy());
    expect(screen.getByText('Configured')).toBeTruthy();

    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByLabelText('Default Model'));
    expect(screen.getByRole('option', { name: 'Gemini 4 Neon (Medium)' })).toBeTruthy();
    fireEvent.click(screen.getByRole('option', { name: 'Gemini 4 Neon (High)' }));
    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();

    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'secret-key-123' } });
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => expect(useWizardStore.getState().currentStep).toBe(5));
    expect(screen.getByText('Configured for Antigravity')).toBeTruthy();
    expect(screen.getByText('Credentials are saved securely for Antigravity.')).toBeTruthy();
    expect(screen.queryByText('Signed in with Antigravity')).toBeNull();
    expect(screen.queryByText(/Browser sign-in completed/)).toBeNull();
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(3);
  });

  it('selects an engine when clicking card body text and supports radio keyboard navigation', async () => {
    setEnginesFetch();
    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('Antigravity')).toBeTruthy());

    const claudeRadio = screen.getByRole('radio', { name: /Claude Code/i });
    const agyRadio = screen.getByRole('radio', { name: /Antigravity/i });
    const claudeCard = claudeRadio.closest('label');
    const agyCard = agyRadio.closest('label');
    expect(claudeRadio.getAttribute('aria-checked')).toBe('true');
    expect(claudeCard?.getAttribute('data-selected')).toBe('true');
    expect(agyRadio.getAttribute('aria-checked')).toBe('false');

    fireEvent.click(screen.getByText('Antigravity'));
    expect(agyRadio.getAttribute('aria-checked')).toBe('true');
    expect(agyCard?.getAttribute('data-selected')).toBe('true');
    expect(claudeRadio.getAttribute('aria-checked')).toBe('false');
    expect(claudeCard?.getAttribute('data-selected')).toBeNull();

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
    useWizardStore.setState({ status: { mode: 'first_boot', configured_keys: {} } });
    setEnginesFetch();

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('Antigravity')).toBeTruthy());
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();

    const continueBtn = screen.getByRole('button', { name: 'Continue' });
    expect(continueBtn.getAttribute('aria-disabled')).toBe('true');
    expect(continueBtn.hasAttribute('disabled')).toBe(false);
    expect(continueBtn.parentElement?.getAttribute('tabindex')).toBeNull();
    fireEvent.click(continueBtn);
    expect(useWizardStore.getState().currentStep).toBe(4);

    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'typed-key' } });
    expect(continueBtn.getAttribute('aria-disabled')).toBeNull();
    expect((continueBtn as HTMLButtonElement).disabled).toBe(false);
  });

  it('advances an already-configured engine on Continue without re-posting saveEngineAuth', async () => {
    const fetchMock = setEnginesFetch(() => new Response('unexpected call', { status: 500 }));
    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('Claude Code')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(useWizardStore.getState().currentStep).toBe(5);
    expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith('/engines/auth'))).toBe(false);
  });

  it('runs interactive CLI login with code submission, visibility-paused polling, and completion', async () => {
    let pollCount = 0;
    setEnginesFetch((url) => {
      if (url.endsWith('/engines/login/start')) {
        return jsonResponse(loginSession('sess-1', 'awaiting_code', { needs_code: true, auth_url: 'https://auth.example/device', user_code: 'ABCD-1234' }));
      }
      if (url.endsWith('/engines/login/sess-1/code')) return jsonResponse(loginSession('sess-1', 'verifying'));
      if (url.endsWith('/engines/login/sess-1')) {
        pollCount += 1;
        if (pollCount === 1) return jsonResponse({ error: 'temporary poll glitch' }, 500);
        if (pollCount === 2) return jsonResponse(loginSession('sess-1', 'running', { error: 'waiting for user approval' }));
        return jsonResponse(loginSession('sess-1', 'completed', { saved: true, secret_key: 'ANTIGRAVITY_OAUTH_TOKEN' }));
      }
      return new Response('not found', { status: 404 });
    });

    render(<EnginesStep />);
    await selectAntigravity();
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();

    vi.useFakeTimers();
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' })); });
    expect(screen.queryByText(/Status:/)).toBeNull();
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    setDocHidden(true);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
      vi.advanceTimersByTime(4000);
    });
    expect(pollCount).toBe(0);

    fireEvent.change(screen.getByLabelText('Authorization Code'), { target: { value: 'code-999' } });
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Submit Code' })); });

    setDocHidden(false);
    await act(async () => { document.dispatchEvent(new Event('visibilitychange')); });
    expect(screen.getByText('temporary poll glitch')).toBeTruthy();

    await act(async () => { await vi.advanceTimersByTimeAsync(2100); });
    expect(screen.getByText('waiting for user approval')).toBeTruthy();

    await act(async () => { await vi.advanceTimersByTimeAsync(2100); });
    expect(pollCount).toBe(3);
    expect(screen.getByText('Signed in with Antigravity')).toBeTruthy();
    expect(screen.getByText('Signed in')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Sign-In Page' })).toBeNull();
    expect(screen.queryByText(/CLI sign-in completed/)).toBeNull();
    expect(useWizardStore.getState().completedSteps[4]).toBe(true);
    expect(useWizardStore.getState().status?.configured_keys?.['ANTIGRAVITY_OAUTH_TOKEN']).toBe(true);

    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Sign in again' })); });
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
  });

  it('cancels an active CLI login with auth_url only', async () => {
    setEnginesFetch((url, init) => {
      if (url.endsWith('/engines/login/start')) return jsonResponse(loginSession('sess-2', 'running', { auth_url: 'https://auth.example/oauth' }));
      if (url.endsWith('/engines/login/sess-2') && init?.method === 'DELETE') return jsonResponse(loginSession('sess-2', 'cancelled'));
      return new Response('not found', { status: 404 });
    });

    render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy());
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByText('Sign-in cancelled.')).toBeTruthy());
  });

  it('displays error banner when loading engines fails', async () => {
    setMockFetch(async () => jsonResponse({ error: 'engines backend down' }, 503));
    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('engines backend down')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('engines backend down')).toBeNull();
  });

  it('switches engines, sets selected engine as default without a toggle, and handles CLI login and save errors', async () => {
    let failStart = true;
    let failCode = true;
    let failCancel = true;
    const postedPayloads: Array<{ url: string; body: Record<string, unknown> }> = [];
    setEnginesFetch((url, init) => {
      if (init?.body && typeof init.body === 'string') {
        postedPayloads.push({ url, body: JSON.parse(init.body) as Record<string, unknown> });
      }
      if (url.endsWith('/engines/auth')) return jsonResponse({ error: 'auth save failed' }, 500);
      if (url.endsWith('/engines/login/start')) {
        if (failStart) { failStart = false; return jsonResponse({ error: 'login start failed' }, 500); }
        return jsonResponse(loginSession('sess-err', 'awaiting_code', { needs_code: true }));
      }
      if (url.endsWith('/engines/login/sess-err/code')) {
        if (failCode) { failCode = false; return jsonResponse({ error: 'bad code' }, 400); }
        return jsonResponse(loginSession('sess-err', 'completed', { saved: true, secret_key: 'ANTIGRAVITY_OAUTH_TOKEN' }));
      }
      if (url.endsWith('/engines/login/sess-err') && init?.method === 'DELETE' && failCancel) {
        failCancel = false;
        return jsonResponse({ error: 'cancel failed' }, 500);
      }
      return jsonResponse({ error: 'poll error' }, 500);
    });

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('Claude Code')).toBeTruthy());

    fireEvent.click(screen.getByRole('radio', { name: /Local Engine/i }));
    expect(screen.queryByLabelText('Default Model')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Sign in with Browser' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save Credentials' })).toBeNull();

    fireEvent.click(screen.getByRole('radio', { name: /Claude Code/i }));
    expect(screen.queryByRole('checkbox')).toBeNull();
    fireEvent.change(screen.getByLabelText('Claude Sign-In Token'), { target: { value: 'tok-1' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => expect(screen.getByText('auth save failed')).toBeTruthy());
    expect(useWizardStore.getState().currentStep).toBe(4);
    expect(postedPayloads).toContainEqual(expect.objectContaining({ url: expect.stringContaining('/engines/auth'), body: expect.objectContaining({ engine: 'claude', set_default: true }) }));

    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(screen.getByText('login start failed')).toBeTruthy());
    expect(postedPayloads).toContainEqual(expect.objectContaining({ url: expect.stringContaining('/engines/login/start'), body: expect.objectContaining({ engine: 'agy', set_default: true }) }));

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect((screen.getByRole('button', { name: 'Submit Code' }) as HTMLButtonElement).disabled).toBe(true));

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByText('cancel failed')).toBeTruthy());

    fireEvent.change(screen.getByLabelText('Authorization Code'), { target: { value: '123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => expect(screen.getByText('bad code')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    await waitFor(() => expect(screen.getByText('Signed in with Antigravity')).toBeTruthy());
    expect(screen.queryByText(/CLI sign-in completed/)).toBeNull();
  });

  it('shows explicit loading states for CLI login start, submit, cancel, and credential save', async () => {
    let release!: () => void;
    const gate = () => new Promise<void>((resolve) => { release = resolve; });
    setEnginesFetch(async (url, init) => {
      await gate();
      if (url.endsWith('/engines/login/start')) return jsonResponse(loginSession('sess-load', 'awaiting_code', { needs_code: true }));
      if (url.endsWith('/engines/login/sess-load/code')) return jsonResponse(loginSession('sess-load', 'running'));
      if (url.endsWith('/engines/login/sess-load') && init?.method === 'DELETE') return jsonResponse(loginSession('sess-load', 'cancelled'));
      return jsonResponse({ engine: 'agy', stored_keys: ['GEMINI_HARNESS_API_KEY'], patch_needed: false, storage: 'infisical' });
    });

    render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    expect(screen.getByRole('button', { name: 'Starting Sign-In…' })).toBeTruthy();
    release();

    await waitFor(() => expect(screen.getByRole('button', { name: 'Submit Code' })).toBeTruthy());
    fireEvent.change(screen.getByLabelText('Authorization Code'), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit Code' }));
    expect(screen.getByRole('button', { name: 'Submitting…' })).toBeTruthy();
    release();

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Submitting…' })).toBeNull());
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('button', { name: 'Cancelling…' })).toBeTruthy();
    release();

    await waitFor(() => expect(screen.getByText('Sign-in cancelled.')).toBeTruthy());
    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'k' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    release();
    await waitFor(() => expect(useWizardStore.getState().currentStep).toBe(5));
  });

  it('hydrates configured state from server configured_keys on reload with manual copy', async () => {
    useWizardStore.setState({ status: { mode: 'day2', configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true } } });
    setEnginesFetch();

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByText('Configured for Antigravity')).toBeTruthy());
    expect(screen.getByText('Credentials are saved securely for Antigravity.')).toBeTruthy();
    expect(screen.queryByText('Signed in with Antigravity')).toBeNull();
    expect(screen.queryByText('Signed in')).toBeNull();
    const continueBtn = screen.getByRole('button', { name: 'Continue' });
    expect(continueBtn.getAttribute('aria-disabled')).toBeNull();
    expect((continueBtn as HTMLButtonElement).disabled).toBe(false);
  });

  it('persists active CLI login ID, resumes on mount, and clears on cancel or 404', async () => {
    window.localStorage.setItem('aerial-setup-active-cli-login', 'sess-resume');
    setEnginesFetch((url, init) => {
      if (url.endsWith('/engines/login/sess-resume') && (!init?.method || init.method === 'GET')) {
        return jsonResponse(loginSession('sess-resume', 'awaiting_code', { auth_url: 'https://auth.example.com/resume', needs_code: true }));
      }
      if (url.endsWith('/engines/login/sess-resume') && init?.method === 'DELETE') {
        return jsonResponse(loginSession('sess-resume', 'cancelled'));
      }
      return jsonResponse({ error: 'not found' }, 404);
    });

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy());
    expect(screen.getByRole('link', { name: 'Open Sign-In Page' }).getAttribute('href')).toBe('https://auth.example.com/resume');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull());
  });

  it.each([
    ['already completed', () => jsonResponse(loginSession('sess-done', 'completed', { saved: true, secret_key: 'ANTIGRAVITY_OAUTH_TOKEN' })), true],
    ['404 missing', () => jsonResponse({ error: 'not found' }, 404), false],
  ])('clears stored CLI login ID on mount when session is %s', async (_label, makeResponse, expectComplete) => {
    window.localStorage.setItem('aerial-setup-active-cli-login', 'sess-check');
    setEnginesFetch(() => makeResponse());
    render(<EnginesStep />);
    await waitFor(() => expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull());
    if (expectComplete) expect(useWizardStore.getState().completedSteps[4]).toBe(true);
  });

  it('clears stored CLI login ID when startCLILogin returns terminal or poll returns 404', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let startCalls = 0;
    setEnginesFetch((url) => {
      if (url.endsWith('/engines/login/start')) {
        startCalls += 1;
        return startCalls === 1
          ? jsonResponse(loginSession('sess-instant', 'completed', { saved: true }))
          : jsonResponse(loginSession('sess-poll404', 'pending'));
      }
      return jsonResponse({ error: 'not found' }, 404);
    });

    render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(startCalls).toBe(1));
    expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBe('sess-poll404'));
    await vi.advanceTimersByTimeAsync(2100);
    await waitFor(() => expect(window.localStorage.getItem('aerial-setup-active-cli-login')).toBeNull());
  });

  it('persists selectedEngineId and selectedModels in localStorage and prefers configured engine when unpersisted', async () => {
    setEnginesFetch();
    const { unmount } = render(<EnginesStep />);
    await waitFor(() => expect(screen.getByRole('radio', { name: /Claude Code/i }).getAttribute('aria-checked')).toBe('true'));

    fireEvent.click(screen.getByRole('radio', { name: /Antigravity/i }));
    pickHighModel();
    expect(window.localStorage.getItem('aerial-setup-selected-engine')).toBe('agy');
    expect(JSON.parse(window.localStorage.getItem('aerial-setup-selected-models') ?? '{}')).toMatchObject({ agy: 'gemini-4-neon-high' });

    unmount();
    const remount = render(<EnginesStep />);
    await waitFor(() => expect(screen.getByRole('radio', { name: /Antigravity/i }).getAttribute('aria-checked')).toBe('true'));
    expect(screen.getByLabelText('Default Model').textContent).toContain('Gemini 4 Neon (High)');
    remount.unmount();

    for (const corrupt of ['not-json', JSON.stringify(['invalid'])]) {
      window.localStorage.setItem('aerial-setup-selected-models', corrupt);
      const r = render(<EnginesStep />);
      await waitFor(() => expect(screen.getByLabelText('Default Model').textContent).toContain('Gemini 4 Neon (Medium)'));
      r.unmount();
    }
  });

  it('copies the OAuth device user_code to clipboard and shows Copied for 1500ms', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const writeTextMock = vi.fn<(text: string) => Promise<void>>(async () => {});
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: writeTextMock } });

    const fetchMock = setEnginesFetch(() =>
      jsonResponse(loginSession('sess-copy', 'waiting_for_user', { auth_url: 'https://example.com/device', user_code: 'WXYZ-9876' })),
    );

    const { unmount } = render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(screen.getByText('WXYZ-9876')).toBeTruthy());

    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copy Code' })); });
    expect(writeTextMock).toHaveBeenCalledWith('WXYZ-9876');
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copied' })); });
    expect(writeTextMock).toHaveBeenCalledTimes(2);
    await act(async () => { await vi.advanceTimersByTimeAsync(1550); });
    expect(screen.getByRole('button', { name: 'Copy Code' })).toBeTruthy();

    writeTextMock.mockRejectedValueOnce(new Error('denied'));
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copy Code' })); });
    expect(screen.getByRole('button', { name: 'Copy Code' })).toBeTruthy();

    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copy Code' })); });
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
    const fetchCallsBeforeUnmount = fetchMock.mock.calls.length;
    unmount();
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    expect(fetchMock.mock.calls.length).toBe(fetchCallsBeforeUnmount);
  });

  it('guides code-paste Step 1 to Step 2, auto-focuses on window focus, and counts down 60s for agy', async () => {
    const startNow = new Date('2026-06-01T12:00:00.000Z');
    const fetchMock = setEnginesFetch(() =>
      jsonResponse(
        loginSession('sess-agy-step', 'awaiting_code', {
          needs_code: true,
          auth_url: 'https://accounts.google.com/o/oauth2/auth',
          updated_at: startNow.toISOString(),
        }),
      ),
    );

    const { unmount } = render(<EnginesStep />);
    await selectAntigravity();
    vi.useFakeTimers();
    vi.setSystemTime(startNow);

    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' })); });
    expect(screen.queryByText(/Status: awaiting_code/i)).toBeNull();
    expect(screen.getByText('Expires in 1:00')).toBeTruthy();

    const openLink = screen.getByRole('link', { name: 'Open Sign-In Page' });
    const submitBtn = screen.getByRole('button', { name: 'Submit Code' }) as HTMLButtonElement;
    expect(openLink.getAttribute('data-variant')).toBe('primary');
    expect(submitBtn.getAttribute('data-variant')).toBe('secondary');
    expect(submitBtn.disabled).toBe(true);

    openLink.addEventListener('click', (e) => e.preventDefault());
    fireEvent.click(openLink);
    expect(openLink.getAttribute('data-variant')).toBe('secondary');
    expect(submitBtn.getAttribute('data-variant')).toBe('primary');
    expect(openLink.closest('li')?.querySelector('[data-slot="icon"][data-name="check"]')).toBeTruthy();

    const codeInput = screen.getByLabelText('Authorization Code');
    expect(document.activeElement).not.toBe(codeInput);
    fireEvent(window, new Event('focus'));
    expect(document.activeElement).toBe(codeInput);

    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    expect(screen.getByText('Expires in 0:55')).toBeTruthy();

    const callsBeforeUnmount = fetchMock.mock.calls.length;
    unmount();
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    expect(fetchMock.mock.calls.length).toBe(callsBeforeUnmount);
  });

  it('renders transitional starting/completing states and device-code 2-step flow without raw status enums', async () => {
    let phase: 'starting' | 'device' | 'completing' = 'starting';
    setEnginesFetch((url) => {
      if (url.endsWith('/engines/login/start')) return jsonResponse(loginSession('sess-device', 'starting'));
      if (phase === 'device') {
        return jsonResponse(loginSession('sess-device', 'awaiting_browser', { auth_url: 'https://auth.openai.com/codex/device', user_code: 'ZXCV-4321' }));
      }
      return jsonResponse(loginSession('sess-device', 'completing'));
    });

    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));

    await waitFor(() => expect(screen.getByText('Preparing sign-in link…')).toBeTruthy());
    expect(screen.queryByText(/Status: starting/i)).toBeNull();

    phase = 'device';
    await act(async () => { await vi.advanceTimersByTimeAsync(2100); });
    expect(screen.queryByText(/Status: awaiting_browser/i)).toBeNull();
    for (const text of ['Copy this one-time code:', 'ZXCV-4321', 'Open the sign-in page and enter the code above.', 'Waiting for browser approval — updates automatically']) {
      expect(screen.getByText(text)).toBeTruthy();
    }

    phase = 'completing';
    await act(async () => { await vi.advanceTimersByTimeAsync(2100); });
    expect(screen.getByText('Verifying and saving credentials…')).toBeTruthy();
    expect(screen.queryByText(/Status: completing/i)).toBeNull();
  });

  it('enables browser device-code login for codex engines advertising only device_code', async () => {
    setMockFetch(async (input) =>
      requestUrl(input).endsWith('/engines')
        ? jsonResponse({
            engines: [{
              id: 'codex',
              display_name: 'OpenAI Codex',
              auth_modes: ['device_code'],
              default_model: 'gpt-6-luna',
              models: [
                { id: 'gpt-6-luna', display_name: 'GPT-6 Luna' },
                { id: 'gpt-5.6-luna', display_name: 'GPT-5.6 Luna' },
              ],
              secret_keys: ['CODEX_AUTH_JSON'],
            }],
          })
        : new Response('not found', { status: 404 }),
    );
    useWizardStore.setState({ status: { mode: 'day2', configured_keys: {} } });

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByRole('radio', { name: /OpenAI Codex/i })).toBeTruthy());
    expect(screen.getByText('Browser sign-in or key')).toBeTruthy();
    expect(screen.queryByText('Manual credential')).toBeNull();
    expect(screen.getByRole('button', { name: 'Sign in with Browser' })).toBeTruthy();
  });

  it('shows expired and generic failure recovery cards with one-click Try Again', async () => {
    let startAttempt = 0;
    setEnginesFetch((url) => {
      if (url.endsWith('/engines/login/start')) {
        startAttempt += 1;
        if (startAttempt === 1) return jsonResponse(loginSession('sess-exp', 'failed', { error: 'login timed out after 60s' }));
        if (startAttempt === 2) return jsonResponse(loginSession('sess-fail', 'failed', { error: 'oauth server returned 502' }));
        return jsonResponse(loginSession('sess-retry-ok', 'starting'));
      }
      return new Response('not found', { status: 404 });
    });

    render(<EnginesStep />);
    await selectAntigravity();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Browser' }));
    await waitFor(() => expect(screen.getByText('Sign-in link expired')).toBeTruthy());
    expect(screen.getByText(/expire after 60 seconds/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Try Again' }));
    await waitFor(() => expect(screen.getByText('Sign-in could not be completed')).toBeTruthy());
    expect(screen.getByText('oauth server returned 502')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Try Again' }));
    await waitFor(() => expect(screen.getByText('Preparing sign-in link…')).toBeTruthy());
    expect(startAttempt).toBe(3);
  });

  it('persists changed Default Model via POST /api/engines/model on Continue', async () => {
    useWizardStore.setState({ status: { mode: 'day2', configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true } } });
    const fetchMock = setEnginesFetch((url, init) => {
      if (url.endsWith('/engines/model')) {
        expect(JSON.parse(String(init?.body))).toEqual({ engine: 'agy', model: 'gemini-4-neon-high' });
        return jsonResponse({ engine: 'agy', model: 'gemini-4-neon-high' });
      }
      return new Response('not found', { status: 404 });
    });

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByLabelText('Default Model')).toBeTruthy());
    pickHighModel();
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => expect(useWizardStore.getState().currentStep).toBe(5));
    expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith('/engines/model'))).toBe(true);
  });

  it('surfaces error banner and stays on step 4 when POST /api/engines/model fails', async () => {
    useWizardStore.setState({ status: { mode: 'day2', configured_keys: { ANTIGRAVITY_OAUTH_TOKEN: true } } });
    setEnginesFetch((url) =>
      url.endsWith('/engines/model') ? jsonResponse({ error: 'model save rejected' }, 500) : new Response('not found', { status: 404 }),
    );

    render(<EnginesStep />);
    await waitFor(() => expect(screen.getByLabelText('Default Model')).toBeTruthy());
    pickHighModel();
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    await waitFor(() => expect(screen.getByText('model save rejected')).toBeTruthy());
    expect(useWizardStore.getState().currentStep).toBe(4);
  });
});
