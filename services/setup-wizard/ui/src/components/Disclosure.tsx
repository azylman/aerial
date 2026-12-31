import { Card, Collapsible, Icon, cn } from '@aerial/ui';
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
  <span className="inline-flex shrink-0 text-ink-muted transition-transform duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] group-data-[panel-open]:rotate-90 motion-reduce:transition-none">
    <Icon name="chevron-right" size={16} strokeWidth={1.75} />
  </span>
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
    <Card variant="inset" padding="sm" className={className}>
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
          <div className={cn('text-sm leading-normal text-ink-muted', panelClassName)}>
            {children}
          </div>
        </Collapsible.Panel>
      </Collapsible.Root>
    </Card>
  );
}
