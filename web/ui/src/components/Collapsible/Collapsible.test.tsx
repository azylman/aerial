import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Collapsible } from './Collapsible';

afterEach(cleanup);

describe('Collapsible', () => {
  it('toggles panel visibility and supports string and callback className', () => {
    render(
      <Collapsible.Root
        className={(state) => (state.open ? 'col-open' : 'col-closed')}
      >
        <Collapsible.Trigger className="col-trigger">
          Show diagnostics
        </Collapsible.Trigger>
        <Collapsible.Panel className="col-panel">
          Diagnostic payload
        </Collapsible.Panel>
      </Collapsible.Root>,
    );

    const trigger = screen.getByRole('button', { name: 'Show diagnostics' });
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(trigger.className).toContain('col-trigger');
    expect(trigger.className).toContain('motion-reduce:transition-none');
    expect(document.querySelector('.col-closed')).not.toBeNull();
    expect(screen.queryByText('Diagnostic payload')).toBeNull();

    fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(trigger.hasAttribute('data-panel-open')).toBe(true);
    expect(document.querySelector('.col-open')).not.toBeNull();
    expect(document.querySelector('.col-panel')).not.toBeNull();
    expect(screen.getByText('Diagnostic payload')).toBeTruthy();

    fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
  });

  it('respects defaultOpen and disabled state', () => {
    const onOpenChange = vi.fn();
    render(
      <Collapsible.Root defaultOpen disabled onOpenChange={onOpenChange}>
        <Collapsible.Trigger>Locked disclosure</Collapsible.Trigger>
        <Collapsible.Panel>Visible while locked</Collapsible.Panel>
      </Collapsible.Root>,
    );

    const trigger = screen.getByRole('button', { name: 'Locked disclosure' });
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(trigger.hasAttribute('data-disabled')).toBe(true);
    expect(screen.getByText('Visible while locked')).toBeTruthy();

    fireEvent.click(trigger);
    expect(onOpenChange).not.toHaveBeenCalled();
  });
});
