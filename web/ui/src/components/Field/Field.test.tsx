import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Field } from './Field';

afterEach(cleanup);

describe('Field', () => {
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

  it('supports Field.Control with render={<textarea />} inside Field.Root with size defaults and overrides', () => {
    const fieldTextareaRef = createRef<HTMLTextAreaElement>();
    const defaultTextareaRef = createRef<HTMLTextAreaElement>();
    render(
      <>
        <Field.Root size="sm" disabled>
          <Field.Label>Summary</Field.Label>
          <Field.Control
            id="summary-notes"
            disabled={false}
            placeholder="Describe change..."
            render={<textarea ref={fieldTextareaRef} />}
          />
        </Field.Root>
        <Field.Root invalid>
          <Field.Label size="sm">Token</Field.Label>
          <Field.Control size="sm" defaultValue="bad" />
        </Field.Root>
        <Field.Root>
          <Field.Label>Notes</Field.Label>
          <Field.Control
            className="custom-textarea"
            placeholder="Add notes..."
            render={<textarea ref={defaultTextareaRef} rows={4} />}
          />
        </Field.Root>
      </>,
    );

    const fieldTextarea = screen.getByLabelText('Summary');
    expect(fieldTextarea.tagName).toBe('TEXTAREA');
    expect(fieldTextarea.id).toBe('summary-notes');
    expect(fieldTextareaRef.current).toBe(fieldTextarea);
    expect(fieldTextarea.getAttribute('data-size')).toBe('sm');
    expect(fieldTextarea.className).toContain('min-h-20');
    expect(fieldTextarea.className).toContain('resize-y');
    expect(fieldTextarea.hasAttribute('disabled')).toBe(true);

    expect(screen.getByLabelText('Token').getAttribute('data-size')).toBe('sm');

    const defaultTextarea = screen.getByLabelText('Notes');
    expect(defaultTextarea.tagName).toBe('TEXTAREA');
    expect(defaultTextareaRef.current).toBe(defaultTextarea);
    expect(defaultTextarea.getAttribute('data-size')).toBe('md');
    expect(defaultTextarea.className).toContain('min-h-24');
    expect(defaultTextarea.className).toContain('custom-textarea');
  });

  it('supports option variant on Field.Label for full-row selectable labels', () => {
    render(
      <Field.Root>
        <Field.Label variant="option" data-selected="true">
          Option A
          <input type="radio" name="opt" defaultChecked />
        </Field.Label>
      </Field.Root>,
    );

    const label = screen.getByText('Option A');
    expect(label.getAttribute('data-variant')).toBe('option');
    expect(label.className).toContain('cursor-pointer');
    expect(label.className).toContain('px-3');
    expect(label.className).toContain('py-3');
    expect(label.className).toContain('data-[selected]:border-accent');
    expect(label.className).toContain('data-[selected]:bg-accent-soft');
  });
});
