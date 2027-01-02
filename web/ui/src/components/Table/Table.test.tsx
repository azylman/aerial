import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Table } from './Table';

afterEach(cleanup);

describe('Table', () => {
  it('renders semantic table slots with responsive container and default col scope', () => {
    const tableRef = createRef<HTMLTableElement>();
    const cellRef = createRef<HTMLTableCellElement>();
    render(
      <Table.Root
        ref={tableRef}
        containerClassName="custom-container"
        className="custom-table"
      >
        <Table.Caption className="custom-caption">Service health</Table.Caption>
        <Table.Header className="custom-header">
          <Table.Row className="custom-row">
            <Table.Head className="custom-head">Service</Table.Head>
            <Table.Head scope="colgroup">Status</Table.Head>
          </Table.Row>
        </Table.Header>
        <Table.Body className="custom-body">
          <Table.Row>
            <Table.Cell ref={cellRef} className="custom-cell">
              eri
            </Table.Cell>
            <Table.Cell>Healthy</Table.Cell>
          </Table.Row>
        </Table.Body>
      </Table.Root>,
    );

    const table = screen.getByRole('table', { name: 'Service health' });
    expect(tableRef.current).toBe(table);
    expect(table.getAttribute('data-slot')).toBe('table');
    expect(table.className).toContain('custom-table');

    const caption = table.querySelector('caption');
    expect(caption?.getAttribute('data-slot')).toBe('table-caption');
    expect(caption?.className).toContain('custom-caption');

    const container = table.parentElement;
    expect(container?.getAttribute('data-slot')).toBe('table-container');
    expect(container?.getAttribute('tabindex')).toBeNull();
    expect(container?.getAttribute('role')).toBeNull();
    expect(container?.className).toContain('focus-visible:ring-2');
    expect(container?.className).toContain('custom-container');
    expect(container?.className).toContain('overflow-x-auto');
    expect(container?.className).not.toContain('border-border');
    expect(container?.className).not.toContain('rounded-lg');
    expect(container?.className).not.toContain('bg-surface');

    const header = table.querySelector('thead');
    expect(header?.getAttribute('data-slot')).toBe('table-header');
    expect(header?.className).toContain('custom-header');

    const body = table.querySelector('tbody');
    expect(body?.getAttribute('data-slot')).toBe('table-body');
    expect(body?.className).toContain('custom-body');

    const serviceHead = screen.getByRole('columnheader', { name: 'Service' });
    expect(serviceHead.getAttribute('data-slot')).toBe('table-head');
    expect(serviceHead.getAttribute('scope')).toBe('col');
    expect(serviceHead.className).toContain('custom-head');

    const statusHead = screen.getByRole('columnheader', { name: 'Status' });
    expect(statusHead.getAttribute('scope')).toBe('colgroup');

    const firstRow = header?.querySelector('tr');
    expect(firstRow?.getAttribute('data-slot')).toBe('table-row');
    expect(firstRow?.className).toContain('custom-row');
    expect(firstRow?.className).toContain('[[data-motion=reduced]_&]:transition-none');

    const cell = screen.getByRole('cell', { name: 'eri' });
    expect(cellRef.current).toBe(cell);
    expect(cell.getAttribute('data-slot')).toBe('table-cell');
    expect(cell.className).toContain('custom-cell');
  });

  it('adds focusable named region only when container overflows or via containerProps', () => {
    const origScrollWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollWidth');
    const origClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
    Object.defineProperty(HTMLElement.prototype, 'scrollWidth', { configurable: true, get: () => 800 });
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 300 });
    try {
      render(
        <Table.Root>
          <Table.Caption>Wide metrics</Table.Caption>
          <Table.Body>
            <Table.Row>
              <Table.Cell>Value</Table.Cell>
            </Table.Row>
          </Table.Body>
        </Table.Root>,
      );
      const region = screen.getByRole('region', { name: 'Wide metrics' });
      expect(region.getAttribute('tabindex')).toBe('0');
      expect(region.className).toContain('focus-visible:ring-2');
    } finally {
      if (origScrollWidth) Object.defineProperty(HTMLElement.prototype, 'scrollWidth', origScrollWidth);
      if (origClientWidth) Object.defineProperty(HTMLElement.prototype, 'clientWidth', origClientWidth);
    }

    render(
      <Table.Root containerProps={{ tabIndex: 0, 'aria-label': 'Custom scroll region' }}>
        <Table.Body>
          <Table.Row>
            <Table.Cell>Row</Table.Cell>
          </Table.Row>
        </Table.Body>
      </Table.Root>,
    );
    expect(screen.getByRole('region', { name: 'Custom scroll region' }).getAttribute('tabindex')).toBe('0');
  });
});
