import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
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

  it('renders floating glass surface and specular sheen', () => {
    render(
      <Toolbar.Root aria-label="Glass actions">
        <Toolbar.Button>One</Toolbar.Button>
      </Toolbar.Root>,
    );

    const toolbar = screen.getByRole('toolbar', { name: 'Glass actions' });
    expect(toolbar.className).toContain('ae-glass-specular');
    expect(toolbar.className).toContain('--ae-glass-toolbar-bg');
  });

  it('supports touchTarget propagation, coarse-pointer hit areas, and reduced-motion guards', () => {
    render(
      <Toolbar.Root touchTarget aria-label="Touch actions">
        <Toolbar.Button>Save</Toolbar.Button>
        <Toolbar.Link href="#help">Help</Toolbar.Link>
        <Toolbar.Input aria-label="Filter" />
      </Toolbar.Root>,
    );

    const toolbar = screen.getByRole('toolbar', { name: 'Touch actions' });
    expect(toolbar.getAttribute('data-touch-target')).toBe('true');

    const btn = screen.getByRole('button', { name: 'Save' });
    const link = screen.getByRole('link', { name: 'Help' });
    const input = screen.getByRole('textbox', { name: 'Filter' });
    for (const el of [btn, link, input]) {
      expect(el.getAttribute('data-touch-target')).toBe('true');
      expect(el.className).toContain('min-h-12');
      expect(el.className).not.toContain('pointer-coarse:min-h-11');
      expect(el.className).toContain('[[data-motion=reduced]_&]:transition-none');
    }
    expect(input.className).toContain('pointer-coarse:text-base');
  });

  it('preserves data-touch-target on a render prop Button when Toolbar.Root touchTarget is false', () => {
    render(
      <Toolbar.Root aria-label="Zoom controls">
        <Toolbar.Button render={<Button iconOnly touchTarget aria-label="Zoom in" />}>
          +
        </Toolbar.Button>
      </Toolbar.Root>,
    );

    expect(screen.getByRole('button', { name: 'Zoom in' }).getAttribute('data-touch-target')).toBe('true');
  });

  it('defaults Toolbar controls to sm (h-8 text-xs) and propagates md size with per-control overrides', () => {
    render(
      <>
        <Toolbar.Root aria-label="Default actions">
          <Toolbar.Button>Cut</Toolbar.Button>
          <Toolbar.Link href="#copy">Copy</Toolbar.Link>
          <Toolbar.Input aria-label="Default query" />
        </Toolbar.Root>
        <Toolbar.Root size="md" aria-label="Medium actions">
          <Toolbar.Button>Paste</Toolbar.Button>
          <Toolbar.Button size="sm">Compact</Toolbar.Button>
          <Toolbar.Link href="#share">Share</Toolbar.Link>
          <Toolbar.Input aria-label="Medium query" />
        </Toolbar.Root>
      </>,
    );

    const defaultToolbar = screen.getByRole('toolbar', { name: 'Default actions' });
    expect(defaultToolbar.getAttribute('data-size')).toBe('sm');
    for (const el of [
      screen.getByRole('button', { name: 'Cut' }),
      screen.getByRole('link', { name: 'Copy' }),
      screen.getByRole('textbox', { name: 'Default query' }),
    ]) {
      expect(el.getAttribute('data-size')).toBe('sm');
      expect(el.className).toContain('h-8');
      expect(el.className).toContain('text-xs');
    }

    const mediumToolbar = screen.getByRole('toolbar', { name: 'Medium actions' });
    expect(mediumToolbar.getAttribute('data-size')).toBe('md');
    for (const el of [
      screen.getByRole('button', { name: 'Paste' }),
      screen.getByRole('link', { name: 'Share' }),
      screen.getByRole('textbox', { name: 'Medium query' }),
    ]) {
      expect(el.getAttribute('data-size')).toBe('md');
      expect(el.className).toContain('h-9');
      expect(el.className).toContain('text-sm');
    }

    const compactOverride = screen.getByRole('button', { name: 'Compact' });
    expect(compactOverride.getAttribute('data-size')).toBe('sm');
    expect(compactOverride.className).toContain('h-8');
    expect(compactOverride.className).toContain('text-xs');
  });
});
