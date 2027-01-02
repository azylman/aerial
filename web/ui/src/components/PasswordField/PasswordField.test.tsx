import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { PasswordField } from './PasswordField';

afterEach(cleanup);

describe('PasswordField', () => {
  it('toggles password visibility with accessible labeling and inherits size from root', () => {
    render(
      <PasswordField.Root size="sm">
        <PasswordField.Group
          className={(state) => (state.revealed ? 'group-revealed' : 'group-masked')}
        >
          <PasswordField.Input
            aria-label="API token"
            defaultValue="secret-value"
            className="custom-input"
          />
          <PasswordField.Toggle
            className={(state) => (state.revealed ? 'toggle-on' : 'toggle-off')}
          />
        </PasswordField.Group>
      </PasswordField.Root>,
    );

    const input = screen.getByLabelText('API token') as HTMLInputElement;
    const toggle = screen.getByRole('button', { name: 'Show password' });

    expect(input.type).toBe('password');
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(input.className).toContain('custom-input');
    expect(toggle.getAttribute('data-size')).toBe('sm');
    expect(toggle.getAttribute('aria-pressed')).toBe('false');
    expect(toggle.className).toContain('focus-visible:ring-accent');
    expect(toggle.className).not.toContain('focus-visible:ring-accent-ring');
    expect(toggle.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('eye');
    expect(toggle.className).toContain('toggle-off');
    expect(document.querySelector('.group-masked')?.getAttribute('data-size')).toBe('sm');

    fireEvent.click(toggle);
    expect(input.type).toBe('text');
    expect(toggle.getAttribute('aria-pressed')).toBe('true');
    expect(toggle.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('eye-off');
    expect(toggle.className).toContain('toggle-on');
    expect(document.querySelector('.group-revealed')).not.toBeNull();
  });

  it('supports custom toggle children, ToggleIndicator standalone usage, and render prop', () => {
    render(
      <PasswordField.Root defaultRevealed>
        <PasswordField.Group className="static-group">
          <PasswordField.Input aria-label="Password" size="sm" />
          <PasswordField.Toggle aria-label="Toggle secret" className="custom-toggle">
            <PasswordField.ToggleIndicator match="off" className="ind-off" />
            <PasswordField.ToggleIndicator match="on" className="ind-on" />
            <PasswordField.ToggleIndicator className="ind-child">
              <span>Visible</span>
            </PasswordField.ToggleIndicator>
          </PasswordField.Toggle>
          <PasswordField.Toggle
            aria-label="Custom render toggle"
            render={<button type="button">Flip</button>}
          />
        </PasswordField.Group>
      </PasswordField.Root>,
    );

    const input = screen.getByLabelText('Password') as HTMLInputElement;
    expect(input.type).toBe('text');
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(document.querySelector('.static-group')?.getAttribute('data-size')).toBe('md');
    expect(screen.getByRole('button', { name: 'Toggle secret' }).className).toContain(
      'custom-toggle',
    );
    expect(document.querySelector('.ind-on')).not.toBeNull();
    expect(document.querySelector('.ind-child')?.textContent).toBe('Visible');
    const renderToggle = screen.getByRole('button', { name: 'Custom render toggle' });
    expect(renderToggle.textContent).toBe('Flip');
    expect(renderToggle.className).not.toContain('rounded-r-lg');
    expect(renderToggle.className).not.toContain('w-9');
  });

  it('supports touchTarget propagation and coarse-pointer sizing', () => {
    render(
      <PasswordField.Root touchTarget>
        <PasswordField.Group data-testid="pf-group">
          <PasswordField.Input aria-label="Touch password" />
          <PasswordField.Toggle />
        </PasswordField.Group>
      </PasswordField.Root>,
    );

    const group = screen.getByTestId('pf-group');
    const input = screen.getByLabelText('Touch password');
    const toggle = screen.getByRole('button', { name: 'Show password' });
    expect(group.getAttribute('data-touch-target')).toBe('true');
    expect(group.className).toContain('h-12');
    expect(group.className).not.toContain('pointer-coarse:min-h-11');
    expect(group.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(input.getAttribute('data-touch-target')).toBe('true');
    expect(input.className).toContain('pointer-coarse:text-base');
    expect(toggle.getAttribute('data-touch-target')).toBe('true');
    expect(toggle.className).toContain('self-stretch');
    expect(toggle.className).toContain('min-w-12');
    expect(toggle.className).not.toContain('pointer-coarse:min-w-11');
    expect(toggle.className).toContain('[[data-motion=reduced]_&]:transition-none');
  });
});
