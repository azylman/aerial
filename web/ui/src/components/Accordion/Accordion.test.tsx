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
    expect(statusTrigger.textContent).not.toContain('All nodes healthy.');
    expect(statusTrigger.querySelector('svg')?.getAttribute('class')).toContain(
      'motion-reduce:transition-none',
    );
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

  it('keeps enabled triggers tab-focusable with proper ARIA state and ignores disabled items', () => {
    render(
      <Accordion.Root>
        <Accordion.Item value="first">
          <Accordion.Header>
            <Accordion.Trigger>First</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>First panel</Accordion.Panel>
        </Accordion.Item>
        <Accordion.Item value="disabled" disabled>
          <Accordion.Header>
            <Accordion.Trigger>Disabled</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>Locked panel</Accordion.Panel>
        </Accordion.Item>
        <Accordion.Item value="last">
          <Accordion.Header>
            <Accordion.Trigger>Last</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>Last panel</Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const first = screen.getByRole('button', { name: 'First' });
    const disabled = screen.getByRole('button', { name: 'Disabled' });
    const last = screen.getByRole('button', { name: 'Last' });

    expect(first.getAttribute('aria-expanded')).toBe('false');
    expect(first.getAttribute('aria-controls')).toBeNull();
    expect(disabled.hasAttribute('data-disabled')).toBe(true);
    expect(disabled.getAttribute('disabled')).toBe('');
    expect(last.getAttribute('tabindex')).toBe('0');

    fireEvent.click(disabled);
    expect(disabled.getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(first);
    expect(first.getAttribute('aria-expanded')).toBe('true');
    const panelId = first.getAttribute('aria-controls');
    expect(panelId).not.toBeNull();
    expect(document.getElementById(panelId!)?.textContent).toContain('First panel');
  });
});
