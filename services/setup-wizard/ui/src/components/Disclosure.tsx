import { Collapsible, cn } from '@aerial/ui';
import type { ReactNode } from 'react';

export interface DisclosureProps {
  summary: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  panelClassName?: string;
}

const CHEVRON_ICON = (
  <svg
    aria-hidden="true"
    className="size-4 shrink-0 text-[var(--ae-subtle-ink)] transition-transform duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] group-data-[panel-open]:rotate-90 motion-reduce:transition-none"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="m9 18 6-6-6-6" />
  </svg>
);

export function Disclosure({
  summary,
  children,
  defaultOpen,
  open,
  onOpenChange,
  className,
  panelClassName,
}: DisclosureProps) {
  return (
    <Collapsible.Root
      {...(defaultOpen !== undefined ? { defaultOpen } : {})}
      {...(open !== undefined ? { open } : {})}
      {...(onOpenChange !== undefined ? { onOpenChange } : {})}
      className={cn(
        'rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)]',
        className,
      )}
    >
      <Collapsible.Trigger className="w-full justify-between rounded-md px-0 py-0 text-[0.85rem] font-semibold text-[var(--ae-subtle-ink)] hover:bg-transparent hover:text-ink">
        <span className="min-w-0 text-left">{summary}</span>
        {CHEVRON_ICON}
      </Collapsible.Trigger>
      <Collapsible.Panel
        keepMounted
        className={cn('text-[0.85rem] leading-[1.45] text-[var(--ae-subtle-ink)]', panelClassName)}
      >
        {children}
      </Collapsible.Panel>
    </Collapsible.Root>
  );
}
