import { Accordion, Card, cn } from '@aerial/ui';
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

const ITEM_VALUE = 'disclosure';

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
    <Card variant="recessed" padding="none" className={className}>
      <Accordion.Root
        {...(defaultOpen !== undefined ? { defaultValue: defaultOpen ? [ITEM_VALUE] : [] } : {})}
        {...(open !== undefined ? { value: open ? [ITEM_VALUE] : [] } : {})}
        {...(onOpenChange !== undefined
          ? { onValueChange: (next: readonly unknown[]) => onOpenChange(next.includes(ITEM_VALUE)) }
          : {})}
      >
        <Accordion.Item value={ITEM_VALUE}>
          <Accordion.Header>
            <Accordion.Trigger>{summary}</Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel keepMounted>
            <div className={cn('text-sm leading-normal text-ink-muted', panelClassName)}>
              {children}
            </div>
          </Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>
    </Card>
  );
}
