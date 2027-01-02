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
    const list = document.querySelector('.custom-list');
    expect(list).not.toBeNull();
    expect(list?.className).toContain('h-9');
    expect(list?.className).toContain('data-[orientation=vertical]:h-auto');
    expect(document.querySelector('.custom-indicator')).not.toBeNull();
    expect(document.querySelector('.custom-panel')).not.toBeNull();

    fireEvent.click(logsTab);
    expect(overviewTab.className).toContain('tab-idle');
  });

  it('defaults to md size and propagates sm size via context with per-tab overrides', () => {
    render(
      <Tabs.Root defaultValue="first" size="sm">
        <Tabs.List aria-label="Small views">
          <Tabs.Tab value="first">First</Tabs.Tab>
          <Tabs.Tab value="second" size="md">
            Second
          </Tabs.Tab>
          <Tabs.Indicator className="pill-indicator" />
        </Tabs.List>
        <Tabs.Panel value="first">First panel</Tabs.Panel>
        <Tabs.Panel value="second">Second panel</Tabs.Panel>
      </Tabs.Root>,
    );

    const tablist = screen.getByRole('tablist', { name: 'Small views' });
    expect(tablist.parentElement?.getAttribute('data-size')).toBe('sm');
    expect(tablist.className).toContain('rounded-full');
    expect(tablist.className).toContain('h-8');
    expect(tablist.className).toContain('pointer-coarse:h-auto');
    expect(tablist.className).toContain('has-[[data-touch-target=true]]:h-auto');
    expect(tablist.className).toContain('data-[orientation=vertical]:h-auto');
    expect(tablist.className).toContain('max-w-full');
    expect(tablist.className).toContain('overflow-x-auto');

    const first = screen.getByRole('tab', { name: 'First' });
    expect(first.getAttribute('data-size')).toBe('sm');
    expect(first.className).toContain('h-full');
    expect(first.className).toContain('data-[orientation=vertical]:h-8');
    expect(first.className).toContain('px-2.5');
    expect(first.className).toContain('text-xs');
    expect(first.className).toContain('pointer-coarse:min-h-11');
    expect(first.className).toContain('[[data-motion=reduced]_&]:transition-none');

    const second = screen.getByRole('tab', { name: 'Second' });
    expect(second.getAttribute('data-size')).toBe('md');
    expect(second.className).toContain('h-full');
    expect(second.className).toContain('data-[orientation=vertical]:h-9');
    const indicator = document.querySelector('.pill-indicator');
    expect(indicator?.className).toContain('rounded-full');
    expect(indicator?.className).toContain('[[data-motion=reduced]_&]:transition-none');
  });

  it('supports touchTarget propagation on Tabs.Root and Tabs.Tab', () => {
    render(
      <Tabs.Root defaultValue="one" touchTarget>
        <Tabs.List aria-label="Touch tabs">
          <Tabs.Tab value="one">One</Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="one">One panel</Tabs.Panel>
      </Tabs.Root>,
    );

    const tablist = screen.getByRole('tablist', { name: 'Touch tabs' });
    expect(tablist.className).toContain('h-auto');
    expect(tablist.className).not.toContain('h-9');

    const tab = screen.getByRole('tab', { name: 'One' });
    expect(tab.getAttribute('data-touch-target')).toBe('true');
    expect(tab.className).toContain('min-h-12');
    expect(tab.className).not.toContain('pointer-coarse:min-h-11');
    expect(screen.getByRole('tabpanel').className).toContain('focus-visible:outline-none');
    expect(screen.getByRole('tabpanel').className).not.toMatch(/(?<![:-])outline-none/);
  });
});
