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
});
