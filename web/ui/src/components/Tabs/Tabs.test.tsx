import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Tabs } from './Tabs';

afterEach(cleanup);

describe('Tabs', () => {
  it('switches tabs, updates aria-selected, and keeps inactive panels mounted when keepMounted is set', () => {
    const onValueChange = vi.fn();
    render(
      <Tabs.Root defaultValue="overview" onValueChange={onValueChange} className="custom-root">
        <Tabs.List className="custom-list" aria-label="Views">
          <Tabs.Tab
            value="overview"
            className={(state) => (state.active ? 'tab-active' : 'tab-idle')}
          >
            Overview
          </Tabs.Tab>
          <Tabs.Tab value="logs">Logs</Tabs.Tab>
          <Tabs.Tab value="disabled" disabled>
            Disabled
          </Tabs.Tab>
          <Tabs.Indicator className="custom-indicator" />
        </Tabs.List>
        <Tabs.Panel value="overview" keepMounted className="custom-panel">
          Overview content
        </Tabs.Panel>
        <Tabs.Panel value="logs" keepMounted>
          Logs content
        </Tabs.Panel>
        <Tabs.Panel value="disabled">Disabled content</Tabs.Panel>
      </Tabs.Root>,
    );

    const overviewTab = screen.getByRole('tab', { name: 'Overview' });
    const logsTab = screen.getByRole('tab', { name: 'Logs' });
    const disabledTab = screen.getByRole('tab', { name: 'Disabled' });

    expect(overviewTab.getAttribute('aria-selected')).toBe('true');
    expect(overviewTab.className).toContain('tab-active');
    expect(logsTab.getAttribute('aria-selected')).toBe('false');
    expect(disabledTab.hasAttribute('data-disabled')).toBe(true);

    const overviewPanel = screen.getByText('Overview content');
    const logsPanel = screen.getByText('Logs content');
    expect(overviewPanel.hasAttribute('hidden')).toBe(false);
    expect(logsPanel.hasAttribute('hidden')).toBe(true);

    fireEvent.click(disabledTab);
    expect(onValueChange).not.toHaveBeenCalled();

    fireEvent.click(logsTab);
    expect(onValueChange).toHaveBeenCalledWith('logs', expect.anything());
    expect(logsTab.getAttribute('aria-selected')).toBe('true');
    expect(overviewTab.className).toContain('tab-idle');
    expect(overviewPanel.hasAttribute('hidden')).toBe(true);
    expect(logsPanel.hasAttribute('hidden')).toBe(false);
  });
});
