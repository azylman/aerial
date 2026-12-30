import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Stepper, type StepperItem } from './Stepper';

afterEach(cleanup);

const STEPS: readonly StepperItem[] = [
  { id: 'one', label: 'Tokens', description: 'Define vars', status: 'done' },
  { id: 'two', label: 'Components', status: 'active' },
  { id: 'three', label: 'Blocked step', description: 'Needs fix', status: 'blocked' },
  { id: 'four', label: 'Ship', status: 'pending' },
];

describe('Stepper', () => {
  it('renders horizontal default static stepper with all statuses and connectors', () => {
    const ref = createRef<HTMLElement>();
    const { container } = render(<Stepper ref={ref} steps={STEPS} className="custom-stepper" />);

    const nav = screen.getByRole('navigation', { name: 'Progress' });
    expect(ref.current).toBe(nav);
    expect(nav.getAttribute('data-slot')).toBe('stepper');
    expect(nav.getAttribute('data-orientation')).toBe('horizontal');
    expect(nav.getAttribute('data-variant')).toBe('default');
    expect(nav.className).toContain('custom-stepper');
    expect(screen.queryAllByRole('button')).toHaveLength(0);

    const active = screen.getByText('Components').closest('[aria-current="step"]');
    expect(active).not.toBeNull();
    expect(screen.getByText('Define vars')).toBeTruthy();
    expect(screen.getByText('Needs fix')).toBeTruthy();

    const connectors = container.querySelectorAll('[data-slot="step-connector"]');
    expect(connectors).toHaveLength(3);
    expect(connectors[0]?.className).toContain('bg-ok-border');
    expect(connectors[1]?.className).toContain('bg-border');
    expect(screen.getByText('(completed)').className).toContain('sr-only');
    expect(screen.getByText('(blocked)').className).toContain('sr-only');
    expect(screen.getByText('(pending)').className).toContain('sr-only');
  });

  it('renders vertical default and custom icon markers', () => {
    const { container } = render(
      <Stepper
        orientation="vertical"
        aria-label="Deploy steps"
        steps={[
          { id: 'a', label: 'First', description: 'Done item', status: 'done' },
          { id: 'b', label: 'Second', status: 'active', icon: <span data-testid="custom-icon">*</span> },
          { id: 'c', label: 'Third', status: 'pending' },
        ]}
      />,
    );

    const nav = screen.getByRole('navigation', { name: 'Deploy steps' });
    expect(nav.getAttribute('data-orientation')).toBe('vertical');
    expect(screen.getByTestId('custom-icon')).toBeTruthy();
    expect(container.querySelectorAll('[data-slot="step-connector"]')).toHaveLength(2);
  });

  it('supports interactive onStepSelect for reachable steps and pills variant', () => {
    const onStepSelect = vi.fn();
    const { rerender } = render(
      <Stepper
        variant="pills"
        steps={[
          ...STEPS,
          { id: 'five', label: 'Override', status: 'pending', reachable: true },
        ]}
        onStepSelect={onStepSelect}
      />,
    );

    const buttons = screen.getAllByRole('button');
    expect(buttons).toHaveLength(5);
    expect((buttons[0] as HTMLButtonElement).disabled).toBe(false);
    expect((buttons[1] as HTMLButtonElement).disabled).toBe(false);
    expect((buttons[2] as HTMLButtonElement).disabled).toBe(true);
    expect((buttons[3] as HTMLButtonElement).disabled).toBe(true);
    expect((buttons[4] as HTMLButtonElement).disabled).toBe(false);

    fireEvent.click(buttons[0]!);
    expect(onStepSelect).toHaveBeenCalledWith('one', STEPS[0], 0);

    fireEvent.click(buttons[4]!);
    expect(onStepSelect).toHaveBeenCalledTimes(2);

    rerender(
      <Stepper
        orientation="vertical"
        variant="pills"
        steps={STEPS}
      />,
    );
    const nav = screen.getByRole('navigation', { name: 'Progress' });
    expect(nav.getAttribute('data-variant')).toBe('pills');
    expect(nav.getAttribute('data-orientation')).toBe('vertical');
    expect(screen.queryAllByRole('button')).toHaveLength(0);
  });

  it('defaults to md size and renders compact sm dimensions for pills and default variants', () => {
    const { container, rerender } = render(
      <Stepper variant="pills" steps={STEPS} onStepSelect={vi.fn()} />,
    );
    const mdNav = screen.getByRole('navigation', { name: 'Progress' });
    expect(mdNav.getAttribute('data-size')).toBe('md');
    expect(container.querySelector('ol')?.className).toContain('gap-2');
    expect(container.querySelector('[data-slot="step-indicator"]')?.className).toContain('size-5');
    expect(screen.getAllByRole('button')[0]?.className).toContain('px-3 py-1.5');
    expect(screen.getByText('Tokens').className).toContain('text-sm');

    rerender(<Stepper variant="pills" size="sm" steps={STEPS} onStepSelect={vi.fn()} />);
    const smPillsNav = screen.getByRole('navigation', { name: 'Progress' });
    expect(smPillsNav.getAttribute('data-size')).toBe('sm');
    expect(container.querySelector('ol')?.className).toContain('gap-1.5');
    expect(container.querySelector('[data-slot="step-indicator"]')?.className).toContain('size-4');
    expect(screen.getAllByRole('button')[0]?.className).toContain('px-2.5 py-1');
    expect(screen.getByText('Tokens').className).toContain('text-xs');
    expect(screen.getByText('Define vars').className).toContain('text-[11px]');

    rerender(<Stepper orientation="vertical" size="sm" steps={STEPS} />);
    const smDefaultNav = screen.getByRole('navigation', { name: 'Progress' });
    expect(smDefaultNav.getAttribute('data-size')).toBe('sm');
    expect(container.querySelector('[data-slot="step-indicator"]')?.className).toContain('size-6');
    expect(screen.getByText('Tokens').className).toContain('text-xs');
  });
});
