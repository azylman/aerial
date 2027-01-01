import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BuildDetailAPIResponse, DocketTaskLookup, VanadisBuildDTO } from '../api/types';
import { useConsoleStore } from '../store/store';
import { ConsoleDrawer, type DrawerPanels, drawerTitle, type OpenDrawer } from './Drawer';

const PANELS: DrawerPanels = {
  service: ({ target }) => <p>service body {target.name}</p>,
  build: ({ target }) => <p>build body {target.id}{target.chunkId ? ` chunk ${target.chunkId}` : ''}</p>,
  task: ({ target }) => <p>task body {target.id}</p>,
};

const build = (id: string, title: string): VanadisBuildDTO => ({
  id,
  thread_id: 't',
  tier: 1,
  title,
  objective: '',
  status: 'running',
  created_at: '2026-11-08T11:00:00Z',
  updated_at: '2026-11-08T11:00:00Z',
});
const detail = (id: string, title: string, key: 'build' | 'entry' = 'build'): BuildDetailAPIResponse => ({
  status: 'ok',
  chunks: [],
  [key]: build(id, title),
});

const lookup = (id: number, title: string | null): DocketTaskLookup => ({
  id,
  task: title === null ? null : { id, title, status: 'open', created_at: '2026-11-08T11:00:00Z', updated_at: '2026-11-08T11:00:00Z' },
});

describe('drawerTitle', () => {
  it.each<{ name: string; drawer: OpenDrawer; detail: BuildDetailAPIResponse | null; task?: DocketTaskLookup; want: string }>([
    { name: 'service', drawer: { kind: 'service', name: 'aerial-eri' }, detail: null, want: 'Diagnostics · aerial-eri' },
    { name: 'build before its detail', drawer: { kind: 'build', id: 'build-17-ab' }, detail: null, want: 'Build · build-17-ab' },
    { name: 'build with its detail', drawer: { kind: 'build', id: 'b-1' }, detail: detail('b-1', 'Ship it #1'), want: 'Build · Ship it #1' },
    { name: 'build with chunkId keeps stable title', drawer: { kind: 'build', id: 'b-1', chunkId: 'c-1' }, detail: detail('b-1', 'Ship it #1'), want: 'Build · Ship it #1' },
    { name: 'legacy entry key', drawer: { kind: 'build', id: 'b-1' }, detail: detail('b-1', 'Old', 'entry'), want: 'Build · Old' },
    { name: 'untitled build', drawer: { kind: 'build', id: 'b-1' }, detail: detail('b-1', ''), want: 'Build · b-1' },
    { name: 'another build\'s detail', drawer: { kind: 'build', id: 'b-2' }, detail: detail('b-1', 'Ship it #1'), want: 'Build · b-2' },
    { name: 'task before its detail', drawer: { kind: 'task', id: 7 }, detail: null, want: 'Task · #7' },
    { name: 'task with its detail', drawer: { kind: 'task', id: 7 }, detail: null, task: lookup(7, 'Fix the widget'), want: 'Task · #7 Fix the widget' },
    { name: 'untitled task', drawer: { kind: 'task', id: 7 }, detail: null, task: lookup(7, ''), want: 'Task · #7' },
    { name: 'another task\'s detail', drawer: { kind: 'task', id: 8 }, detail: null, task: lookup(7, 'Fix the widget'), want: 'Task · #8' },
    { name: 'missing task', drawer: { kind: 'task', id: 7 }, detail: null, task: lookup(7, null), want: 'Task · #7' },
  ])('$name', ({ drawer, detail: d, task, want }) => {
    expect(drawerTitle(drawer, d, task ?? null)).toBe(want);
  });
});

function Trigger() {
  return <button type="button">trigger</button>;
}

const SERVICE: OpenDrawer = { kind: 'service', name: 'haro' };
const BUILD: OpenDrawer = { kind: 'build', id: 'b-42' };
const TASK: OpenDrawer = { kind: 'task', id: 42 };

describe('ConsoleDrawer', () => {
  beforeEach(() => {
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders nothing when closed', () => {
    render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('opens service, build, and task drawers and retitles when detail lands', () => {
    render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );

    act(() => useConsoleStore.getState().openDrawer(SERVICE));
    expect(screen.getByRole('dialog', { name: 'Diagnostics · haro' })).toBeTruthy();
    expect(screen.getByText('service body haro')).toBeTruthy();

    act(() => useConsoleStore.getState().openDrawer(BUILD));
    expect(screen.getByRole('dialog', { name: 'Build · b-42' })).toBeTruthy();
    expect(screen.getByText('build body b-42')).toBeTruthy();

    act(() => useConsoleStore.getState().setBuildDetail(detail('b-42', 'Ship it #1')));
    expect(screen.getByRole('dialog', { name: 'Build · Ship it #1' })).toBeTruthy();

    act(() => useConsoleStore.getState().openDrawer({ kind: 'build', id: 'b-42', chunkId: 'c-1' }));
    expect(screen.getByText('build body b-42 chunk c-1')).toBeTruthy();

    act(() => useConsoleStore.getState().openDrawer(TASK));
    expect(screen.getByRole('dialog', { name: 'Task · #42' })).toBeTruthy();
    expect(screen.getByText('task body 42')).toBeTruthy();

    act(() => useConsoleStore.getState().setDocketTask(lookup(42, 'Wire the tab')));
    expect(screen.getByRole('dialog', { name: 'Task · #42 Wire the tab' })).toBeTruthy();

    act(() => useConsoleStore.getState().openDrawer({ kind: 'task', id: 9 }));
    expect(screen.getByRole('dialog', { name: 'Task · #9' })).toBeTruthy();
  });

  it('shows a drawer already open at mount', () => {
    useConsoleStore.getState().openDrawer(BUILD);
    render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );
    expect(screen.getByRole('dialog', { name: 'Build · b-42' })).toBeTruthy();
    expect(screen.getByText('build body b-42')).toBeTruthy();
  });

  it('closes via close button, Escape key, and store action using native Base UI modal behavior', () => {
    render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );

    act(() => useConsoleStore.getState().openDrawer(SERVICE));
    const closeBtn = screen.getByRole('button', { name: 'Close drawer' });
    act(() => fireEvent.click(closeBtn));
    expect(useConsoleStore.getState().drawer.kind).toBe('closed');
    expect(screen.queryByRole('dialog')).toBeNull();

    act(() => useConsoleStore.getState().openDrawer(SERVICE));
    expect(screen.getByRole('dialog', { name: 'Diagnostics · haro' })).toBeTruthy();
    act(() => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' }));
    expect(useConsoleStore.getState().drawer.kind).toBe('closed');
    expect(screen.queryByRole('dialog')).toBeNull();

    act(() => useConsoleStore.getState().openDrawer(BUILD));
    act(() => useConsoleStore.getState().closeDrawer());
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('selects bottom side with handle on mobile and right side on desktop', () => {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: false,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const { unmount } = render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );
    act(() => useConsoleStore.getState().openDrawer(SERVICE));
    let dialog = screen.getByRole('dialog', { name: 'Diagnostics · haro' });
    expect(dialog.getAttribute('data-side')).toBe('bottom');
    expect(dialog.querySelector('[data-slot="drawer-handle"]')).toBeTruthy();
    unmount();

    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query === '(min-width: 48rem)',
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    render(
      <StrictMode>
        <Trigger />
        <ConsoleDrawer panels={PANELS} />
      </StrictMode>,
    );
    act(() => useConsoleStore.getState().openDrawer(SERVICE));
    dialog = screen.getByRole('dialog', { name: 'Diagnostics · haro' });
    expect(dialog.getAttribute('data-side')).toBe('right');
    expect(dialog.querySelector('[data-slot="drawer-handle"]')).toBeNull();
  });
});
