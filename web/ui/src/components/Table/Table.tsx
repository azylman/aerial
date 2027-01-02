import { useEffect, useRef, useState, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export interface TableRootProps extends ComponentPropsWithRef<'table'> {
  containerClassName?: string;
  containerProps?: Omit<ComponentPropsWithRef<'div'>, 'children'>;
}
export type TableHeaderProps = ComponentPropsWithRef<'thead'>;
export type TableBodyProps = ComponentPropsWithRef<'tbody'>;
export type TableRowProps = ComponentPropsWithRef<'tr'>;
export type TableHeadProps = ComponentPropsWithRef<'th'>;
export type TableCellProps = ComponentPropsWithRef<'td'>;
export type TableCaptionProps = ComponentPropsWithRef<'caption'>;

const CONTAINER_CLASSES =
  'relative w-full overflow-x-auto overscroll-x-contain focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset';

const TABLE_CLASSES =
  'w-full border-collapse text-left text-sm leading-normal text-ink tabular-nums [&_caption]:border-b [&_caption]:border-border [&_caption]:bg-surface-elevated [&_caption]:px-4 [&_caption]:py-2.5 [&_caption]:text-left [&_caption]:font-mono [&_caption]:text-xs [&_caption]:font-semibold [&_caption]:uppercase [&_caption]:tracking-wider [&_caption]:text-ink-muted [&_caption]:[caption-side:top]';

function TableRoot({ className, containerClassName, containerProps, ...props }: TableRootProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [scrollState, setScrollState] = useState<{
    overflowing: boolean;
    captionText: string | undefined;
  }>({ overflowing: false, captionText: undefined });

  useEffect(() => {
    const el = containerRef.current;
    if (el === null) return;
    const update = () => {
      const nextOverflowing = el.scrollWidth > el.clientWidth;
      const nextCaptionText = el.querySelector('caption')?.textContent?.trim() || undefined;
      setScrollState((prev) =>
        prev.overflowing === nextOverflowing && prev.captionText === nextCaptionText
          ? prev
          : { overflowing: nextOverflowing, captionText: nextCaptionText },
      );
    };
    update();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(update);
    observer.observe(el);
    const table = el.querySelector('table');
    if (table !== null) {
      observer.observe(table);
    }
    return () => {
      observer.disconnect();
    };
  }, []);

  const hasExplicitTabIndex = containerProps?.tabIndex !== undefined;
  const resolvedTabIndex = hasExplicitTabIndex
    ? containerProps.tabIndex
    : scrollState.overflowing
      ? 0
      : undefined;
  const isFocusable = resolvedTabIndex !== undefined && resolvedTabIndex >= 0;
  const resolvedRole = containerProps?.role ?? (isFocusable ? 'region' : undefined);
  const hasExplicitName = Boolean(
    containerProps?.['aria-label']?.trim() || containerProps?.['aria-labelledby']?.trim(),
  );
  const resolvedAriaLabel =
    hasExplicitName || !isFocusable
      ? containerProps?.['aria-label']
      : (props['aria-label'] ?? scrollState.captionText ?? 'Scrollable table');

  const { className: containerPropsClassName, ref: containerPropsRef, ...restContainerProps } =
    containerProps ?? {};

  return (
    <div
      data-slot="table-container"
      {...restContainerProps}
      ref={(node) => {
        containerRef.current = node;
        if (typeof containerPropsRef === 'function') {
          containerPropsRef(node);
        } else if (containerPropsRef && typeof containerPropsRef === 'object') {
          containerPropsRef.current = node;
        }
      }}
      tabIndex={resolvedTabIndex}
      role={resolvedRole}
      aria-label={resolvedAriaLabel}
      className={cn(CONTAINER_CLASSES, containerClassName, containerPropsClassName)}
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
