import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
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
    const sep = toolbar.querySelector('.tb-sep');
    expect(sep).not.toBeNull();
    expect(sep?.getAttribute('data-orientation')).toBe('vertical');
    expect(sep?.className).toContain('data-[orientation=vertical]:w-px');

    const bold = screen.getByRole('button', { name: 'Bold' });
    const italic = screen.getByRole('button', { name: 'Italic' });
    const docs = screen.getByRole('link', { name: 'Docs' });
    const input = screen.getByRole('textbox', { name: 'Search' });

    expect(bold.className).toContain('btn-on');
    expect(italic.hasAttribute('data-disabled')).toBe(true);
    expect(docs.className).toContain('tb-link');
    expect(input.className).toContain('tb-input');
  });

  it('maps separator orientation perpendicular to a vertical toolbar', () => {
    render(
      <Toolbar.Root orientation="vertical" aria-label="Vertical actions">
        <Toolbar.Button>Up</Toolbar.Button>
        <Toolbar.Separator className="tb-sep-vert" />
        <Toolbar.Button>Down</Toolbar.Button>
      </Toolbar.Root>,
    );

    const sep = document.querySelector('.tb-sep-vert');
    expect(sep?.getAttribute('data-orientation')).toBe('horizontal');
    expect(sep?.className).toContain('data-[orientation=horizontal]:h-px');
    expect(sep?.className).toContain('data-[orientation=horizontal]:w-full');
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

  it('omits floating glass surface and specular sheen for plain variant', () => {
    render(
      <Toolbar.Root variant="plain" aria-label="Plain actions">
        <Toolbar.Button>One</Toolbar.Button>
      </Toolbar.Root>,
    );

    const toolbar = screen.getByRole('toolbar', { name: 'Plain actions' });
    expect(toolbar.getAttribute('data-variant')).toBe('plain');
    expect(toolbar.className).not.toContain('ae-glass-specular');
    expect(toolbar.className).not.toContain('--ae-glass-toolbar-bg');
    expect(toolbar.className).not.toContain('--ae-glass-toolbar-shadow');
    expect(toolbar.className).not.toContain('backdrop-blur');
  });
});
