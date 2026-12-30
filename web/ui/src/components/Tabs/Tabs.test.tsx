import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Tabs } from './Tabs';

afterEach(cleanup);

describe('Tabs', () => {
  it('merges string and state-callback className across all slot wrappers', () => {
    render(
      <Tabs.Root defaultValue="overview" className="custom-root">
        <Tabs.List className="custom-list" aria-label="Views">
          <Tabs.Tab
            value="overview"
            className={(state) => (state.active ? 'tab-active' : 'tab-idle')}
          >
            Overview
          </Tabs.Tab>
          <Tabs.Tab value="logs">Logs</Tabs.Tab>
          <Tabs.Indicator className="custom-indicator" />
        </Tabs.List>
        <Tabs.Panel value="overview" keepMounted className="custom-panel">
          Overview content
        </Tabs.Panel>
        <Tabs.Panel value="logs" keepMounted>
          Logs content
        </Tabs.Panel>
      </Tabs.Root>,
    );

    const overviewTab = screen.getByRole('tab', { name: 'Overview' });
    const logsTab = screen.getByRole('tab', { name: 'Logs' });

    expect(overviewTab.className).toContain('tab-active');
    expect(document.querySelector('.custom-root')).not.toBeNull();
    expect(document.querySelector('.custom-list')).not.toBeNull();
    expect(document.querySelector('.custom-indicator')).not.toBeNull();
    expect(document.querySelector('.custom-panel')).not.toBeNull();

    fireEvent.click(logsTab);
    expect(overviewTab.className).toContain('tab-idle');
  });

  it('defaults to md size and propagates touch size via context with per-tab overrides', () => {
    render(
      <Tabs.Root defaultValue="first" size="touch">
        <Tabs.List aria-label="Touch views">
          <Tabs.Tab value="first">First</Tabs.Tab>
          <Tabs.Tab value="second" size="md">
            Second
          </Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="first">First panel</Tabs.Panel>
        <Tabs.Panel value="second">Second panel</Tabs.Panel>
      </Tabs.Root>,
    );

    const tablist = screen.getByRole('tablist', { name: 'Touch views' });
    expect(tablist.parentElement?.getAttribute('data-size')).toBe('touch');

    const first = screen.getByRole('tab', { name: 'First' });
    expect(first.getAttribute('data-size')).toBe('touch');
    expect(first.className).toContain('h-12');
    expect(first.className).toContain('px-4');
    expect(first.className).toContain('text-base');
    expect(first.className).toContain('touch-manipulation');
    expect(first.className).toContain('[-webkit-tap-highlight-color:transparent]');

    const second = screen.getByRole('tab', { name: 'Second' });
    expect(second.getAttribute('data-size')).toBe('md');
    expect(second.className).toContain('h-9');
  });

  it('supports unframed plain Tabs.List variant without capsule rail chrome', () => {
    render(
      <Tabs.Root defaultValue="a">
        <Tabs.List variant="plain" aria-label="Unframed tabs">
          <Tabs.Tab value="a">A</Tabs.Tab>
          <Tabs.Tab value="b">B</Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="a">Panel A</Tabs.Panel>
        <Tabs.Panel value="b">Panel B</Tabs.Panel>
      </Tabs.Root>,
    );

    const list = screen.getByRole('tablist', { name: 'Unframed tabs' });
    expect(list.getAttribute('data-variant')).toBe('plain');
    expect(list.className).not.toContain('rounded-full');
    expect(list.className).not.toContain('backdrop-blur');
    expect(list.className).not.toContain('--ae-control-track-bg');
  });
});
