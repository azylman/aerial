import type { ComponentPropsWithRef, ReactNode } from 'react';
import { cn } from '../../lib/cn';

export type EmptyStateVariant = 'card' | 'inline' | 'dashed';
export type EmptyStateSize = 'sm' | 'md';
export type EmptyStateLayout = 'vertical' | 'horizontal';

export interface EmptyStateProps extends Omit<ComponentPropsWithRef<'div'>, 'title'> {
  variant?: EmptyStateVariant;
  size?: EmptyStateSize;
  layout?: EmptyStateLayout;
  icon?: ReactNode;
  title?: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  pulse?: boolean;
  live?: boolean;
}

const VARIANT_CLASSES: Record<EmptyStateVariant, string> = {
  card: 'rounded-xl border border-border bg-surface text-ink',
  dashed:
    'rounded-xl border border-dashed border-border bg-[var(--ae-glass-card)] text-ink backdrop-blur-md',
  inline: 'rounded-lg border border-transparent bg-transparent text-ink-muted',
};

const LAYOUT_CLASSES: Record<EmptyStateLayout, string> = {
  vertical: 'flex flex-col items-center justify-center text-center',
  horizontal: 'flex flex-row items-center justify-between text-left',
};

const SIZE_CLASSES: Record<EmptyStateLayout, Record<EmptyStateSize, string>> = {
  vertical: {
    sm: 'gap-2 px-4 py-6 text-xs',
    md: 'gap-3 px-6 py-10 text-sm',
  },
  horizontal: {
    sm: 'gap-2.5 px-3 py-2.5 text-xs',
    md: 'gap-3.5 px-4 py-3.5 text-sm',
  },
};

const TITLE_SIZE_CLASSES: Record<EmptyStateSize, string> = {
  sm: 'text-xs font-semibold text-ink',
  md: 'text-sm font-semibold text-ink',
};

const DESCRIPTION_SIZE_CLASSES: Record<EmptyStateSize, string> = {
  sm: 'text-xs leading-5 text-ink-muted',
  md: 'text-sm leading-5 text-ink-muted',
};

function hasRenderableNode(node: ReactNode): boolean {
  return node !== undefined && node !== null && typeof node !== 'boolean' && node !== '';
}

export function EmptyState({
  variant = 'card',
  size = 'md',
  layout,
  icon,
  title,
  description,
  action,
  pulse = false,
  live = false,
  role,
  className,
  children,
  ...props
}: EmptyStateProps) {
  const resolvedLayout: EmptyStateLayout =
    layout ?? (variant === 'inline' ? 'horizontal' : 'vertical');
  const computedRole = role ?? (live ? 'status' : undefined);
  const hasIcon = hasRenderableNode(icon);
  const hasTitle = hasRenderableNode(title);
  const hasDescription = hasRenderableNode(description);
  const hasChildren = hasRenderableNode(children);
  const hasAction = hasRenderableNode(action);
  const hasIndicator = pulse || hasIcon;
  const hasContent = hasTitle || hasDescription || hasChildren;

  const indicatorNode = hasIndicator ? (
    <div aria-hidden="true" className="flex shrink-0 items-center gap-2 text-ink-muted">
      {pulse ? (
        <span
          data-slot="pulse-dot"
          className="size-2 shrink-0 animate-pulse rounded-full bg-accent motion-reduce:animate-none"
        />
      ) : null}
      {hasIcon ? <span className="inline-flex shrink-0">{icon}</span> : null}
    </div>
  ) : null;

  const contentNode = hasContent ? (
    <div
      className={cn(
        'min-w-0 space-y-1',
        resolvedLayout === 'vertical' ? 'max-w-md' : 'flex-1',
      )}
    >
      {hasTitle ? <div className={TITLE_SIZE_CLASSES[size]}>{title}</div> : null}
      {hasDescription ? (
        <p className={DESCRIPTION_SIZE_CLASSES[size]}>{description}</p>
      ) : null}
      {hasChildren ? children : null}
    </div>
  ) : null;

  const actionNode = hasAction ? (
    <div
      className={cn(
        'flex shrink-0 items-center gap-2',
        resolvedLayout === 'vertical' ? 'mt-1' : undefined,
      )}
    >
      {action}
    </div>
  ) : null;

  return (
    <div
      role={computedRole}
      data-variant={variant}
      data-size={size}
      data-layout={resolvedLayout}
      data-live={live ? 'true' : undefined}
      className={cn(
        'min-w-0',
        VARIANT_CLASSES[variant],
        LAYOUT_CLASSES[resolvedLayout],
        SIZE_CLASSES[resolvedLayout][size],
        className,
      )}
      {...props}
    >
      {resolvedLayout === 'horizontal' ? (
        <>
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            {indicatorNode}
            {contentNode}
          </div>
          {actionNode}
        </>
      ) : (
        <>
          {indicatorNode}
          {contentNode}
          {actionNode}
        </>
      )}
    </div>
  );
}
