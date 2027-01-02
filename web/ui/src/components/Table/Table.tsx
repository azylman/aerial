import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export interface TableRootProps extends ComponentPropsWithRef<'table'> {
  containerClassName?: string;
}
export type TableHeaderProps = ComponentPropsWithRef<'thead'>;
export type TableBodyProps = ComponentPropsWithRef<'tbody'>;
export type TableRowProps = ComponentPropsWithRef<'tr'>;
export type TableHeadProps = ComponentPropsWithRef<'th'>;
export type TableCellProps = ComponentPropsWithRef<'td'>;
export type TableCaptionProps = ComponentPropsWithRef<'caption'>;

const CONTAINER_CLASSES =
  'relative w-full overflow-x-auto overscroll-x-contain rounded-lg border border-border bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset';

const TABLE_CLASSES =
  'w-full border-collapse text-left text-sm leading-normal text-ink tabular-nums [&_caption]:border-b [&_caption]:border-border [&_caption]:bg-surface-elevated [&_caption]:px-4 [&_caption]:py-2.5 [&_caption]:text-left [&_caption]:font-mono [&_caption]:text-xs [&_caption]:font-semibold [&_caption]:uppercase [&_caption]:tracking-wider [&_caption]:text-ink-muted [&_caption]:[caption-side:top]';

function TableRoot({ className, containerClassName, ...props }: TableRootProps) {
  return (
    <div
      data-slot="table-container"
      tabIndex={0}
      className={cn(CONTAINER_CLASSES, containerClassName)}
    >
      <table data-slot="table" className={cn(TABLE_CLASSES, className)} {...props} />
    </div>
  );
}

function TableHeader({ className, ...props }: TableHeaderProps) {
  return (
    <thead
      data-slot="table-header"
      className={cn('bg-surface-elevated', className)}
      {...props}
    />
  );
}

function TableBody({ className, ...props }: TableBodyProps) {
  return (
    <tbody
      data-slot="table-body"
      className={cn(
        '[&_tr:hover]:bg-surface-muted [&_tr:last-child>td]:border-b-0 [&_tr:last-child>th]:border-b-0',
        className,
      )}
      {...props}
    />
  );
}

function TableRow({ className, ...props }: TableRowProps) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        'transition-colors motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
        className,
      )}
      {...props}
    />
  );
}

function TableHead({ scope = 'col', className, ...props }: TableHeadProps) {
  return (
    <th
      data-slot="table-head"
      scope={scope}
      className={cn(
        'border-b border-border px-4 py-2.5 text-left align-top font-semibold whitespace-nowrap text-ink',
        className,
      )}
      {...props}
    />
  );
}

function TableCell({ className, ...props }: TableCellProps) {
  return (
    <td
      data-slot="table-cell"
      className={cn('border-b border-border px-4 py-2.5 align-top text-ink', className)}
      {...props}
    />
  );
}

function TableCaption({ className, ...props }: TableCaptionProps) {
  return <caption data-slot="table-caption" className={className} {...props} />;
}

export const Table = {
  Root: TableRoot,
  Header: TableHeader,
  Body: TableBody,
  Row: TableRow,
  Head: TableHead,
  Cell: TableCell,
  Caption: TableCaption,
};
