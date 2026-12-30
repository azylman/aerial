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
    className="size-4 shrink-0 text-ink-muted transition-transform duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] group-data-[panel-open]:rotate-90 motion-reduce:transition-none"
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
    <div
      className={cn(
        'rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-3.5 py-[11px] shadow-[var(--ae-glass-highlight)]',
        className,
      )}
    >
      <Collapsible.Root
        {...(defaultOpen !== undefined ? { defaultOpen } : {})}
        {...(open !== undefined ? { open } : {})}
        {...(onOpenChange !== undefined ? { onOpenChange } : {})}
      >
        <Collapsible.Trigger className="w-full">
          <span className="min-w-0 text-left">{summary}</span>
          {CHEVRON_ICON}
        </Collapsible.Trigger>
        <Collapsible.Panel keepMounted>
          <div className={cn('text-[0.85rem] leading-[1.45] text-ink-muted', panelClassName)}>
            {children}
          </div>
        </Collapsible.Panel>
      </Collapsible.Root>
    </div>
  );
}
