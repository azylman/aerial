import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import { deriveCompletedSteps, useWizardStore } from '../store/wizardStore';
import WelcomeStep from './WelcomeStep';

describe('WelcomeStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      view: { kind: 'ready' },
      status: {
        mode: 'first_boot',
        cluster: {
          all_ready: true,
          components: [
            {
              name: 'eri',
              namespace: 'default',
              present: true,
              ready: true,
              ready_replicas: 1,
              desired_replicas: 1,
            },
          ],
        },
      },
      currentStep: 1,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Nova',
      avatarUrl: null,
      selectedAddons: [],
      theme: 'dark',
      banner: null,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('has no separate Save Name button, auto-saves modified name on Get Started, and advances to step 2', async () => {
    let resolveSave!: () => void;
    const savePromise = new Promise<Response>((resolve) => {
      resolveSave = () =>
        resolve(
          new Response(JSON.stringify({ path: 'rules/identity.md', content: '# Athena' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
    });
    const fetchMock = vi.fn<typeof fetch>(() => savePromise);
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<WelcomeStep />);

    expect(screen.getByRole('heading', { name: "Hello. Let's set up your assistant." })).toBeTruthy();
    expect(screen.getByText('You can rename it anytime later.')).toBeTruthy();

    const input = screen.getByLabelText('Assistant Name') as HTMLInputElement;
    expect(input.value).toBe('Nova');
    expect(screen.queryByRole('button', { name: 'Save Name' })).toBeNull();

    fireEvent.change(input, { target: { value: '  Athena  ' } });
    expect(screen.queryByRole('button', { name: 'Save Name' })).toBeNull();

    const submitBtn = screen.getByRole('button', { name: 'Get Started →' }) as HTMLButtonElement;
    expect(submitBtn.type).toBe('submit');
    fireEvent.click(submitBtn);

    const savingBtn = screen.getByRole('button', { name: 'Saving…' }) as HTMLButtonElement;
    expect(savingBtn.disabled).toBe(true);

    resolveSave();

    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(2);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(useWizardStore.getState().assistantName).toBe('Athena');
    expect(window.localStorage.getItem('aerial-setup-assistant-name')).toBe('Athena');
    expect(useWizardStore.getState().completedSteps[1]).toBe(true);
  });

  it('rejects empty names and stays on step 1 with error banner when saveIdentity fails', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ error: 'identity write failed' }), { status: 500 }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<WelcomeStep />);

    const input = screen.getByLabelText('Assistant Name');
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));

    expect(screen.getByText('Please enter an assistant name.')).toBeTruthy();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(useWizardStore.getState().currentStep).toBe(1);

    fireEvent.change(input, { target: { value: 'Aerial' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));

    await waitFor(() => {
      expect(screen.getByText('identity write failed')).toBeTruthy();
    });
    expect(useWizardStore.getState().currentStep).toBe(1);

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('identity write failed')).toBeNull();

    // Also handles non-Error rejections gracefully.
    vi.spyOn(useWizardStore.getState().apiClient, 'saveIdentity').mockRejectedValueOnce('network down');
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));
    await waitFor(() => {
      expect(screen.getByText('Failed to save assistant name.')).toBeTruthy();
    });
    expect(useWizardStore.getState().currentStep).toBe(1);
  });

  it('advances directly to step 2 without saving when name is unmodified and step 1 is already completed', () => {
    const fetchMock = vi.fn<typeof fetch>();
    useWizardStore.setState({
      completedSteps: { ...useWizardStore.getState().completedSteps, 1: true },
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<WelcomeStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));

    expect(fetchMock).not.toHaveBeenCalled();
    expect(useWizardStore.getState().currentStep).toBe(2);
  });

  it('surfaces auto-detected timezone as an editable pill', () => {
    useWizardStore.setState({ timezone: 'America/New_York' });
    render(<WelcomeStep />);

    fireEvent.click(screen.getByRole('button', { name: /Timezone/i }));
    const tzInput = screen.getByLabelText('Timezone') as HTMLInputElement;
    expect(tzInput.value).toBe('America/New_York');

    fireEvent.change(tzInput, { target: { value: 'Europe/London' } });
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(useWizardStore.getState().timezone).toBe('Europe/London');
    expect(screen.getByText('Europe/London')).toBeTruthy();
  });

  it('preserves custom free-text timezone values like UTC when closing the popup or blurring', async () => {
    useWizardStore.setState({ timezone: 'America/New_York' });
    render(<WelcomeStep />);

    fireEvent.click(screen.getByRole('button', { name: /Timezone/i }));
    const tzInput = screen.getByLabelText('Timezone') as HTMLInputElement;
    const trigger = await screen.findByRole('button', { name: 'Toggle options' });

    fireEvent.click(trigger);
    fireEvent.focus(tzInput);
    fireEvent.change(tzInput, { target: { value: 'UTC' } });
    expect(tzInput.getAttribute('aria-expanded')).toBe('true');

    fireEvent.keyDown(tzInput, { key: 'Escape' });
    fireEvent.blur(tzInput);
    fireEvent.click(document.body);

    expect(useWizardStore.getState().timezone).toBe('UTC');
    expect(tzInput.value).toBe('UTC');

    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(useWizardStore.getState().timezone).toBe('UTC');
    expect(screen.getByText('UTC')).toBeTruthy();

    // Deliberately clearing the field still works via input-change.
    fireEvent.click(screen.getByRole('button', { name: /Timezone/i }));
    const tzInput2 = screen.getByLabelText('Timezone') as HTMLInputElement;
    fireEvent.change(tzInput2, { target: { value: '' } });
    expect(useWizardStore.getState().timezone).toBe('');
  });
});
