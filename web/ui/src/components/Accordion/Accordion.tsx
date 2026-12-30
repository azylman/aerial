import { createContext, useContext } from 'react';
import { Accordion as BaseAccordion } from '@base-ui/react/accordion';
import { cn } from '../../lib/cn';

export type AccordionVariant = 'default' | 'separated';

const AccordionVariantContext = createContext<AccordionVariant>('default');

export interface AccordionRootProps extends BaseAccordion.Root.Props {
  variant?: AccordionVariant;
}
export type AccordionItemProps = BaseAccordion.Item.Props;
export type AccordionHeaderProps = BaseAccordion.Header.Props;
export type AccordionTriggerProps = BaseAccordion.Trigger.Props;
export type AccordionPanelProps = BaseAccordion.Panel.Props;

const ROOT_VARIANT_CLASSES: Record<AccordionVariant, string> = {
  default:
    'flex w-full min-w-0 flex-col divide-y divide-border rounded-xl border border-border bg-surface text-ink',
  separated: 'flex w-full min-w-0 flex-col gap-3',
};

const ITEM_BASE_CLASSES = 'min-w-0';

const ITEM_VARIANT_CLASSES: Record<AccordionVariant, string> = {
  default: '',
  separated:
    'rounded-xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[14px] overflow-hidden',
};

const HEADER_CLASSES = 'flex min-w-0';

const TRIGGER_CLASSES =
  'group flex w-full min-w-0 cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left text-sm font-medium text-ink transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const PANEL_CLASSES =
  'overflow-hidden text-sm leading-6 text-ink-muted h-[var(--accordion-panel-height)] transition-[height,opacity] duration-200 ease-out data-[open]:opacity-100 data-[starting-style]:h-0 data-[starting-style]:opacity-0 data-[ending-style]:h-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

function ChevronIcon() {
  return (
    <svg
      aria-hidden="true"
      className="size-4 shrink-0 text-ink-muted transition-transform duration-200 ease-out group-data-[panel-open]:rotate-180 motion-reduce:transition-none"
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

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function AccordionRoot({ variant = 'default', className, ...props }: AccordionRootProps) {
  return (
    <AccordionVariantContext.Provider value={variant}>
      <BaseAccordion.Root
        data-variant={variant}
        className={mergeClassName(ROOT_VARIANT_CLASSES[variant], className)}
        {...props}
      />
    </AccordionVariantContext.Provider>
  );
}

function AccordionItem({ className, ...props }: AccordionItemProps) {
  const variant = useContext(AccordionVariantContext);
  const itemClasses = cn(ITEM_BASE_CLASSES, ITEM_VARIANT_CLASSES[variant]);
  return (
    <BaseAccordion.Item
      data-variant={variant}
      className={mergeClassName(itemClasses, className)}
      {...props}
    />
  );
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

function AccordionPanel({ className, children, ...props }: AccordionPanelProps) {
  return (
    <BaseAccordion.Panel className={mergeClassName(PANEL_CLASSES, className)} {...props}>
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
