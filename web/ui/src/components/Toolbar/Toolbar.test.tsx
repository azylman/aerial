import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Toolbar } from './Toolbar';

afterEach(cleanup);

describe('Toolbar', () => {
  it('renders all compound slots with string and state-callback className', () => {
    render(
      <Toolbar.Root
        aria-label="Editor actions"
        className={(state) =>
          state.orientation === 'horizontal' ? 'tb-horiz' : 'tb-vert'
        }
      >
        <Toolbar.Group className="tb-group" aria-label="Formatting">
          <Toolbar.Button
            className={(state) => (state.disabled ? 'btn-off' : 'btn-on')}
          >
            Bold
          </Toolbar.Button>
          <Toolbar.Button disabled>Italic</Toolbar.Button>
        </Toolbar.Group>
        <Toolbar.Separator className="tb-sep" />
        <Toolbar.Link href="#docs" className="tb-link">
          Docs
        </Toolbar.Link>
        <Toolbar.Input aria-label="Search" placeholder="Filter..." className="tb-input" />
      </Toolbar.Root>,
    );

    const toolbar = screen.getByRole('toolbar', { name: 'Editor actions' });
    expect(toolbar.className).toContain('tb-horiz');
    expect(toolbar.querySelector('.tb-group')).not.toBeNull();
    expect(toolbar.querySelector('.tb-sep')).not.toBeNull();

    const bold = screen.getByRole('button', { name: 'Bold' });
    const italic = screen.getByRole('button', { name: 'Italic' });
    const docs = screen.getByRole('link', { name: 'Docs' });
    const input = screen.getByRole('textbox', { name: 'Search' });

    expect(bold.className).toContain('btn-on');
    expect(bold.className).toContain('motion-reduce:transition-none');
    expect(italic.hasAttribute('data-disabled')).toBe(true);
    expect(docs.className).toContain('tb-link');
    expect(input.className).toContain('tb-input');
  });

  it('supports roving tabIndex and arrow-key navigation across controls', async () => {
    render(
      <Toolbar.Root aria-label="Formatting">
        <Toolbar.Button>Bold</Toolbar.Button>
        <Toolbar.Button>Italic</Toolbar.Button>
        <Toolbar.Link href="#help">Help</Toolbar.Link>
      </Toolbar.Root>,
    );

    const bold = screen.getByRole('button', { name: 'Bold' });
    const italic = screen.getByRole('button', { name: 'Italic' });
    const help = screen.getByRole('link', { name: 'Help' });

    expect(bold.getAttribute('tabindex')).toBe('0');
    expect(italic.getAttribute('tabindex')).toBe('-1');
    expect(help.getAttribute('tabindex')).toBe('-1');

    bold.focus();
    fireEvent.keyDown(bold, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(italic));
    expect(italic.getAttribute('tabindex')).toBe('0');
    expect(bold.getAttribute('tabindex')).toBe('-1');

    fireEvent.keyDown(italic, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(help));

    fireEvent.keyDown(help, { key: 'ArrowLeft' });
    await waitFor(() => expect(document.activeElement).toBe(italic));
  });

  it('fires onClick for enabled buttons and ignores disabled buttons', () => {
    const onRun = vi.fn();
    const onStop = vi.fn();
    render(
      <Toolbar.Root aria-label="Run controls">
        <Toolbar.Button onClick={onRun}>Run</Toolbar.Button>
        <Toolbar.Button disabled onClick={onStop}>
          Stop
        </Toolbar.Button>
      </Toolbar.Root>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Run' }));
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    expect(onRun).toHaveBeenCalledTimes(1);
    expect(onStop).not.toHaveBeenCalled();
  });
});
