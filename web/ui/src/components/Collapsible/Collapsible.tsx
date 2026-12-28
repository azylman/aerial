import { Collapsible as BaseCollapsible } from '@base-ui/react/collapsible';
import { cn } from '../../lib/cn';

export type CollapsibleRootProps = BaseCollapsible.Root.Props;
export type CollapsibleTriggerProps = BaseCollapsible.Trigger.Props;
export type CollapsiblePanelProps = BaseCollapsible.Panel.Props;

const ROOT_CLASSES = 'flex w-full min-w-0 flex-col';

const TRIGGER_CLASSES =
  'group inline-flex cursor-pointer items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-left text-sm font-medium text-ink transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const PANEL_CLASSES =
  'overflow-hidden text-sm leading-6 text-ink-muted h-[var(--collapsible-panel-height)] transition-[height,opacity] duration-200 ease-out data-[open]:opacity-100 data-[starting-style]:h-0 data-[starting-style]:opacity-0 data-[ending-style]:h-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function CollapsibleRoot({ className, ...props }: CollapsibleRootProps) {
  return <BaseCollapsible.Root className={mergeClassName(ROOT_CLASSES, className)} {...props} />;
}

function CollapsibleTrigger({ className, ...props }: CollapsibleTriggerProps) {
  return (
    <BaseCollapsible.Trigger className={mergeClassName(TRIGGER_CLASSES, className)} {...props} />
  );
}

function CollapsiblePanel({ className, ...props }: CollapsiblePanelProps) {
  return <BaseCollapsible.Panel className={mergeClassName(PANEL_CLASSES, className)} {...props} />;
}

export const Collapsible = {
  Root: CollapsibleRoot,
  Trigger: CollapsibleTrigger,
  Panel: CollapsiblePanel,
};
