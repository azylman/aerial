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

  it('supports sm size plus rail and bottom-bar navigation variants', () => {
    render(
      <>
        <Tabs.Root defaultValue="home" orientation="vertical" size="sm">
          <Tabs.List variant="rail" aria-label="Sidebar navigation">
            <Tabs.Tab value="home">Home</Tabs.Tab>
            <Tabs.Tab value="settings">Settings</Tabs.Tab>
            <Tabs.Indicator className="rail-indicator" />
          </Tabs.List>
          <Tabs.Panel value="home">Home panel</Tabs.Panel>
          <Tabs.Panel value="settings">Settings panel</Tabs.Panel>
        </Tabs.Root>
        <Tabs.Root defaultValue="feed">
          <Tabs.List variant="bottom-bar" aria-label="Mobile navigation">
            <Tabs.Tab value="feed">Feed</Tabs.Tab>
            <Tabs.Tab value="alerts">Alerts</Tabs.Tab>
            <Tabs.Indicator className="bottom-indicator" />
          </Tabs.List>
          <Tabs.Panel value="feed">Feed panel</Tabs.Panel>
          <Tabs.Panel value="alerts">Alerts panel</Tabs.Panel>
        </Tabs.Root>
      </>,
    );

    const railList = screen.getByRole('tablist', { name: 'Sidebar navigation' });
    expect(railList.getAttribute('data-variant')).toBe('rail');
    expect(railList.className).toContain('flex-col');

    const homeTab = screen.getByRole('tab', { name: 'Home' });
    expect(homeTab.getAttribute('data-size')).toBe('sm');
    expect(homeTab.getAttribute('data-variant')).toBe('rail');
    expect(homeTab.className).toContain('h-8');
    expect(homeTab.className).toContain('px-2.5');
    expect(homeTab.className).toContain('text-xs');
    expect(homeTab.className).toContain('rounded-lg');
    expect(homeTab.className).toContain('justify-start');
    expect(homeTab.className).toContain('data-[active]:hover:bg-transparent');
    expect(homeTab.className).toContain('data-[selected]:hover:bg-transparent');

    const railIndicator = document.querySelector('.rail-indicator');
    expect(railIndicator?.getAttribute('data-variant')).toBe('rail');
    expect(railIndicator?.className).toContain('before:bg-accent');

    const bottomList = screen.getByRole('tablist', { name: 'Mobile navigation' });
    expect(bottomList.getAttribute('data-variant')).toBe('bottom-bar');
    expect(bottomList.className).toContain('fixed');
    expect(bottomList.className).toContain('bottom-0');

    const feedTab = screen.getByRole('tab', { name: 'Feed' });
    expect(feedTab.getAttribute('data-variant')).toBe('bottom-bar');
    expect(feedTab.className).toContain('min-h-12');
    expect(feedTab.className).toContain('flex-col');
    expect(feedTab.className).toContain('rounded-lg');
    expect(feedTab.className).toContain('touch-manipulation');
    expect(feedTab.className).not.toContain('h-9');

    const bottomIndicator = document.querySelector('.bottom-indicator');
    expect(bottomIndicator?.getAttribute('data-variant')).toBe('bottom-bar');
    expect(bottomIndicator?.className).toContain('bg-accent');
  });
});
