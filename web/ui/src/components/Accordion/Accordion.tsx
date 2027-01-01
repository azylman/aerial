import { Accordion as BaseAccordion } from '@base-ui/react/accordion';
import { mergeClassName } from '../../lib/cn';

export type AccordionRootProps = BaseAccordion.Root.Props;
export type AccordionItemProps = BaseAccordion.Item.Props;
export type AccordionHeaderProps = BaseAccordion.Header.Props;
export type AccordionTriggerProps = BaseAccordion.Trigger.Props;
export type AccordionPanelOverflow = 'hidden' | 'visible';
export interface AccordionPanelProps extends BaseAccordion.Panel.Props {
  overflow?: AccordionPanelOverflow;
}

const ROOT_CLASSES =
  'flex w-full min-w-0 flex-col divide-y divide-border rounded-lg border border-border bg-surface text-ink';

const ITEM_CLASSES = 'min-w-0';

const HEADER_CLASSES = 'flex min-w-0';

const TRIGGER_CLASSES =
  'group flex w-full min-w-0 cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left text-sm font-medium text-ink transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const PANEL_CLASSES =
  'overflow-hidden text-sm leading-6 text-ink-muted h-[var(--accordion-panel-height)] transition-[height,opacity] duration-250 ease-out data-[open]:opacity-100 data-[starting-style]:h-0 data-[starting-style]:opacity-0 data-[ending-style]:h-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const PANEL_VISIBLE_CLASSES =
  'overflow-visible text-sm leading-6 text-ink-muted data-[open]:opacity-100';

function ChevronIcon() {
  return (
    <svg
      aria-hidden="true"
      className="size-4 shrink-0 text-ink-muted transition-transform duration-150 ease-out group-data-[panel-open]:rotate-180 motion-reduce:transition-none"
      viewBox="0 0 24 24"
      fill="none"
    >
      <path
        d="m6 9 6 6 6-6"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function AccordionRoot({ className, ...props }: AccordionRootProps) {
  return <BaseAccordion.Root className={mergeClassName(ROOT_CLASSES, className)} {...props} />;
}

function AccordionItem({ className, ...props }: AccordionItemProps) {
  return <BaseAccordion.Item className={mergeClassName(ITEM_CLASSES, className)} {...props} />;
}

function AccordionHeader({ className, ...props }: AccordionHeaderProps) {
  return <BaseAccordion.Header className={mergeClassName(HEADER_CLASSES, className)} {...props} />;
}

function AccordionTrigger({ className, children, ...props }: AccordionTriggerProps) {
  return (
    <BaseAccordion.Trigger className={mergeClassName(TRIGGER_CLASSES, className)} {...props}>
      <span className="min-w-0 flex-1 text-left">{children}</span>
      <ChevronIcon />
    </BaseAccordion.Trigger>
  );
}

function AccordionPanel({
  overflow = 'hidden',
  className,
  children,
  ...props
}: AccordionPanelProps) {
  const baseClasses = overflow === 'visible' ? PANEL_VISIBLE_CLASSES : PANEL_CLASSES;
  return (
    <BaseAccordion.Panel
      data-overflow={overflow}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      <div className="px-4 pb-3.5 pt-0.5">{children}</div>
    </BaseAccordion.Panel>
  );
}

export const Accordion = {
  Root: AccordionRoot,
  Item: AccordionItem,
  Header: AccordionHeader,
  Trigger: AccordionTrigger,
  Panel: AccordionPanel,
};
