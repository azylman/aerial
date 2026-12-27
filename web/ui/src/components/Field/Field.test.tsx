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

  it('wires Textarea into Field.Root context and supports standalone usage with size defaults and overrides', () => {
    const fieldTextareaRef = createRef<HTMLTextAreaElement>();
    const standaloneRef = createRef<HTMLTextAreaElement>();
    render(
      <>
        <Field.Root size="sm" disabled>
          <Field.Label>Summary</Field.Label>
          <Textarea
            id="summary-notes"
            disabled={false}
            ref={fieldTextareaRef}
            placeholder="Describe change..."
          />
        </Field.Root>
        <Field.Root invalid>
          <Field.Label size="sm">Token</Field.Label>
          <Field.Control size="sm" defaultValue="bad" />
        </Field.Root>
        <Textarea
          ref={standaloneRef}
          size="sm"
          aria-label="Notes"
          className="custom-textarea"
          placeholder="Add notes..."
        />
        <Textarea aria-label="Default notes" />
      </>,
    );

    const fieldTextarea = screen.getByLabelText('Summary');
    expect(fieldTextarea.tagName).toBe('TEXTAREA');
    expect(fieldTextarea.id).toBe('summary-notes');
    expect(fieldTextareaRef.current).toBe(fieldTextarea);
    expect(fieldTextarea.getAttribute('data-size')).toBe('sm');
    expect(fieldTextarea.hasAttribute('disabled')).toBe(true);

    expect(screen.getByLabelText('Token').getAttribute('data-size')).toBe('sm');

    const standalone = screen.getByLabelText('Notes');
    expect(standaloneRef.current).toBe(standalone);
    expect(standalone.getAttribute('data-size')).toBe('sm');
    expect(standalone.className).toContain('custom-textarea');
    expect(screen.getByLabelText('Default notes').getAttribute('data-size')).toBe('md');
  });
});
