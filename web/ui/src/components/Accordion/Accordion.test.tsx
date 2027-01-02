import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Accordion } from './Accordion';

afterEach(cleanup);

describe('Accordion', () => {
  it('separates header trigger from panel content and toggles expansion state', () => {
    render(
      <Accordion.Root defaultValue={['status']} className="acc-root">
        <Accordion.Item
          value="status"
          className={(state) => (state.open ? 'item-open' : 'item-closed')}
        >
          <Accordion.Header className="acc-header">
            <Accordion.Trigger className="acc-trigger">Cluster status</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel className="acc-panel">All nodes healthy.</Accordion.Panel>
        </Accordion.Item>
        <Accordion.Item value="alerts">
          <Accordion.Header>
            <Accordion.Trigger
              className={(state) => (state.open ? 'trig-open' : 'trig-closed')}
            >
              Active alerts
            </Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>No active alerts.</Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const statusTrigger = screen.getByRole('button', { name: 'Cluster status' });
    const alertsTrigger = screen.getByRole('button', { name: 'Active alerts' });

    expect(statusTrigger.getAttribute('aria-expanded')).toBe('true');
    expect(statusTrigger.hasAttribute('data-panel-open')).toBe(true);
    expect(screen.getByText('All nodes healthy.')).toBeTruthy();

    expect(document.querySelector('.acc-root')).not.toBeNull();
    expect(document.querySelector('.acc-header')).not.toBeNull();
    expect(document.querySelector('.item-open')).not.toBeNull();
    expect(document.querySelector('.acc-panel')).not.toBeNull();
    expect(alertsTrigger.className).toContain('trig-closed');

    fireEvent.click(alertsTrigger);
    expect(alertsTrigger.getAttribute('aria-expanded')).toBe('true');
    expect(alertsTrigger.className).toContain('trig-open');
    expect(screen.getByText('No active alerts.')).toBeTruthy();
  });

  it('renders default accordion styling on root and items', () => {
    render(
      <Accordion.Root defaultValue={['one']} data-testid="acc-root">
        <Accordion.Item value="one" data-testid="acc-item">
          <Accordion.Header>
            <Accordion.Trigger>One</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>First panel</Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const root = screen.getByTestId('acc-root');
    const item = screen.getByTestId('acc-item');
    expect(root.className).toContain('divide-y');
    expect(root.className).toContain('divide-border');
    expect(root.className).toContain('text-ink');
    expect(root.className).not.toContain('border-border');
    expect(root.className).not.toContain('rounded-lg');
    expect(root.className).not.toContain('bg-surface');
    expect(item.className).toContain('min-w-0');
    const trigger = screen.getByRole('button', { name: 'One' });
    expect(trigger.className).toContain('focus-visible:ring-accent-ring');
    expect(trigger.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(trigger.className).toContain('pointer-coarse:min-h-11');
    expect(trigger.className).not.toContain('duration-');
    const chevron = trigger.querySelector('svg');
    expect(chevron?.getAttribute('data-name')).toBe('chevron-down');
    expect(chevron?.getAttribute('class')).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(chevron?.getAttribute('class')).not.toContain('duration-');
  });

  it('disables height animation when overflow="visible" on Accordion.Panel', () => {
    render(
      <Accordion.Root defaultValue={['one']}>
        <Accordion.Item value="one">
          <Accordion.Header>
            <Accordion.Trigger>One</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel overflow="visible" data-testid="acc-panel">
            Unclipped panel
          </Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const panel = screen.getByTestId('acc-panel');
    expect(panel.getAttribute('data-overflow')).toBe('visible');
    expect(panel.className).toContain('overflow-visible');
    expect(panel.className).not.toContain('transition-[height,opacity]');
  });
});
