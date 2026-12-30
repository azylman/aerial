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

  it('defaults to default variant and propagates separated variant glass cards to items', () => {
    const { rerender } = render(
      <Accordion.Root defaultValue={['one']} data-testid="acc-root">
        <Accordion.Item value="one" data-testid="acc-item">
          <Accordion.Header>
            <Accordion.Trigger>One</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>First panel</Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const defaultRoot = screen.getByTestId('acc-root');
    const defaultItem = screen.getByTestId('acc-item');
    expect(defaultRoot.getAttribute('data-variant')).toBe('default');
    expect(defaultRoot.className).toContain('divide-y');
    expect(defaultRoot.className).toContain('border-border');
    expect(defaultRoot.className).toContain('bg-surface');
    expect(defaultItem.getAttribute('data-variant')).toBe('default');
    expect(defaultItem.className).not.toContain('bg-[var(--ae-glass-card)]');

    rerender(
      <Accordion.Root variant="separated" defaultValue={['one']} data-testid="acc-root">
        <Accordion.Item value="one" data-testid="acc-item">
          <Accordion.Header>
            <Accordion.Trigger>One</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel>First panel</Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>,
    );

    const separatedRoot = screen.getByTestId('acc-root');
    const separatedItem = screen.getByTestId('acc-item');
    expect(separatedRoot.getAttribute('data-variant')).toBe('separated');
    expect(separatedRoot.className).toContain('gap-3');
    expect(separatedRoot.className).not.toContain('divide-y');
    expect(separatedRoot.className).not.toContain('border-border');
    expect(separatedRoot.className).not.toContain('bg-surface');
    expect(separatedItem.getAttribute('data-variant')).toBe('separated');
    expect(separatedItem.className).toContain('rounded-xl');
    expect(separatedItem.className).toContain('border-[var(--ae-glass-hairline)]');
    expect(separatedItem.className).toContain('bg-[var(--ae-glass-card)]');
    expect(separatedItem.className).toContain(
      'shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)]',
    );
    expect(separatedItem.className).toContain('backdrop-blur-[14px]');
    expect(separatedItem.className).toContain('overflow-hidden');
  });
});
