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
        cluster: { namespace: 'default', pods_ready: 5, pods_total: 5 },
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

  it('hydrates assistant name from store, reveals Save Name when modified, and navigates to step 2', async () => {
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

    fireEvent.change(input, { target: { value: 'Athena' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Name' }));

    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();

    resolveSave();

    await waitFor(() => {
      expect(screen.getByText('Saved assistant identity as Athena.')).toBeTruthy();
    });
    expect(useWizardStore.getState().assistantName).toBe('Athena');
    expect(useWizardStore.getState().completedSteps[1]).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(screen.queryByText('Saved assistant identity as Athena.')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));
    expect(useWizardStore.getState().currentStep).toBe(2);
  });

  it('validates empty name and surfaces API error banner', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(JSON.stringify({ error: 'identity write failed' }), { status: 500 }),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    render(<WelcomeStep />);

    const input = screen.getByLabelText('Assistant Name');
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Name' }));
    expect(screen.getByText('Please enter an assistant name.')).toBeTruthy();

    fireEvent.change(input, { target: { value: 'Aerial' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Name' }));

    await waitFor(() => {
      expect(screen.getByText('identity write failed')).toBeTruthy();
    });
  });

  it('persists typed assistant name to store and localStorage when clicking Get Started directly', () => {
    render(<WelcomeStep />);

    const input = screen.getByLabelText('Assistant Name');
    fireEvent.change(input, { target: { value: '  Calibarn  ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));

    expect(useWizardStore.getState().assistantName).toBe('Calibarn');
    expect(window.localStorage.getItem('aerial-setup-assistant-name')).toBe('Calibarn');
    expect(useWizardStore.getState().currentStep).toBe(2);

    // Blank input does not overwrite stored name when clicking Get Started.
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get Started →' }));
    expect(useWizardStore.getState().assistantName).toBe('Calibarn');
  });
});
