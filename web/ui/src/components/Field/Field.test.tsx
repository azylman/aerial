import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Field, Textarea } from './Field';

afterEach(cleanup);

describe('Field and Textarea', () => {
  it('connects label, control, description, and inherits size from Field.Root', () => {
    render(
      <Field.Root size="sm" className="custom-root">
        <Field.Label className="custom-label">Service name</Field.Label>
        <Field.Control
          placeholder="aerial-api"
          className={(state) => (state.disabled ? 'ctrl-disabled' : 'ctrl-enabled')}
        />
        <Field.Description className="custom-desc">Lowercase DNS label.</Field.Description>
        <Field.Error match className="custom-error">
          Required field
        </Field.Error>
      </Field.Root>,
    );

    const input = screen.getByLabelText('Service name');
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(input.className).toContain('ctrl-enabled');
    expect(screen.getByText('Service name').getAttribute('data-size')).toBe('sm');
    expect(screen.getByText('Lowercase DNS label.').className).toContain('custom-desc');
    expect(screen.getByText('Required field').className).toContain('custom-error');
  });

  it('supports invalid state, size overrides, and standalone Textarea ref/className', () => {
    const textareaRef = createRef<HTMLTextAreaElement>();
    render(
      <>
        <Field.Root invalid>
          <Field.Label size="sm">Token</Field.Label>
          <Field.Control size="sm" defaultValue="bad" />
          <Field.Error match>Invalid token</Field.Error>
        </Field.Root>
        <Textarea
          ref={textareaRef}
          size="sm"
          aria-label="Notes"
          className="custom-textarea"
          placeholder="Add notes..."
        />
        <Textarea aria-label="Default notes" />
      </>,
    );

    const input = screen.getByLabelText('Token');
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(input.hasAttribute('data-invalid')).toBe(true);
    expect(screen.getByText('Invalid token')).not.toBeNull();

    const textarea = screen.getByLabelText('Notes');
    expect(textareaRef.current).toBe(textarea);
    expect(textarea.getAttribute('data-size')).toBe('sm');
    expect(textarea.className).toContain('custom-textarea');
    expect(screen.getByLabelText('Default notes').getAttribute('data-size')).toBe('md');
  });
});
