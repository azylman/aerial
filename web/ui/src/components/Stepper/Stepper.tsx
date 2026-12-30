import type { ComponentPropsWithRef, ReactNode } from 'react';
import { cn } from '../../lib/cn';

export type StepStatus = 'done' | 'active' | 'pending' | 'blocked';
export type StepperOrientation = 'horizontal' | 'vertical';
export type StepperVariant = 'default' | 'pills';
export type StepperSize = 'sm' | 'md';

export interface StepperItem {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  status: StepStatus;
  icon?: ReactNode;
  reachable?: boolean;
}

export interface StepperProps extends Omit<ComponentPropsWithRef<'nav'>, 'children'> {
  steps: readonly StepperItem[];
  orientation?: StepperOrientation;
  variant?: StepperVariant;
  size?: StepperSize;
  onStepSelect?: (stepId: string, step: StepperItem, index: number) => void;
}

const INDICATOR_STATUS_CLASSES: Record<StepStatus, string> = {
  done: 'border-ok-border bg-ok-soft text-ok',
  active: 'border-transparent bg-accent-solid text-accent-fg',
  pending: 'border-border bg-surface-elevated text-ink-muted',
  blocked: 'border-danger-border bg-danger-soft text-danger',
};

const PILL_STATUS_CLASSES: Record<StepStatus, string> = {
  done: 'border-ok-border bg-ok-soft text-ink',
  active: 'border-accent-border bg-accent-soft text-ink',
  pending: 'border-border bg-surface-elevated text-ink-muted',
  blocked: 'border-danger-border bg-danger-soft text-ink',
};

const STEP_SR_STATUS: Record<StepStatus, string | null> = {
  done: ' (completed)',
  active: null,
  pending: ' (pending)',
  blocked: ' (blocked)',
};

const LABEL_STATUS_CLASSES: Record<StepStatus, string> = {
  done: 'text-ink',
  active: 'font-semibold text-ink',
  pending: 'text-ink-muted',
  blocked: 'text-danger',
};

function DoneIcon({ small }: { small: boolean }) {
  return (
    <svg
      aria-hidden="true"
      className={cn('shrink-0', small ? 'size-3' : 'size-3.5')}
      viewBox="0 0 24 24"
      fill="none"
    >
      <path
        d="m5 12.5 4.5 4.5L19 7"
        stroke="currentColor"
        strokeWidth="2.25"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function BlockedIcon({ small }: { small: boolean }) {
  return (
    <svg
      aria-hidden="true"
      className={cn('shrink-0', small ? 'size-3' : 'size-3.5')}
      viewBox="0 0 24 24"
      fill="none"
    >
      <path
        d="m15 9-6 6m0-6 6 6"
        stroke="currentColor"
        strokeWidth="2.25"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

const MARKER_SIZE_CLASSES: Record<'pills' | 'default', Record<StepperSize, string>> = {
  pills: {
    sm: 'size-4 text-[10px]',
    md: 'size-5 text-[11px]',
  },
  default: {
    sm: 'size-6 text-[11px]',
    md: 'size-7 text-xs',
  },
};

function StepMarker({
  step,
  index,
  isPills,
  size,
}: {
  step: StepperItem;
  index: number;
  isPills: boolean;
  size: StepperSize;
}) {
  const smallIcon = isPills && size === 'sm';
  return (
    <span
      aria-hidden="true"
      data-slot="step-indicator"
      className={cn(
        'inline-flex shrink-0 items-center justify-center rounded-full border font-mono font-semibold tabular-nums',
        MARKER_SIZE_CLASSES[isPills ? 'pills' : 'default'][size],
        INDICATOR_STATUS_CLASSES[step.status],
      )}
    >
      {step.icon !== undefined ? (
        step.icon
      ) : step.status === 'done' ? (
        <DoneIcon small={smallIcon} />
      ) : step.status === 'blocked' ? (
        <BlockedIcon small={smallIcon} />
      ) : (
        index + 1
      )}
    </span>
  );
}

export function Stepper({
  steps,
  orientation = 'horizontal',
  variant = 'default',
  size = 'md',
  onStepSelect,
  className,
  'aria-label': ariaLabel = 'Progress',
  ...props
}: StepperProps) {
  const isVertical = orientation === 'vertical';
  const isPills = variant === 'pills';
  const isSmall = size === 'sm';
  const isInteractive = onStepSelect !== undefined;
  const labelSizeClass = isSmall ? 'text-xs leading-4' : 'text-sm leading-5';
  const descriptionSizeClass = isSmall ? 'text-[11px] leading-4' : 'text-xs leading-4';

  return (
    <nav
      aria-label={ariaLabel}
      data-slot="stepper"
      data-orientation={orientation}
      data-variant={variant}
      data-size={size}
      className={cn('min-w-0', className)}
      {...props}
    >
      <ol
        className={cn(
          'm-0 list-none p-0',
          isPills
            ? isVertical
              ? cn('flex flex-col items-stretch', isSmall ? 'gap-1.5' : 'gap-2')
              : cn('flex flex-wrap items-center', isSmall ? 'gap-1.5' : 'gap-2')
            : isVertical
              ? 'flex flex-col'
              : 'flex w-full items-start',
        )}
      >
        {steps.map((step, index) => {
          const isLast = index === steps.length - 1;
          const isActive = step.status === 'active';
          const isReachable = step.reachable ?? (step.status === 'done' || step.status === 'active');
          const hasDescription =
            step.description !== undefined && step.description !== null && step.description !== '';
          const connectorDone = step.status === 'done';
          const srStatus = STEP_SR_STATUS[step.status];
          const srStatusNode = srStatus !== null ? <span className="sr-only">{srStatus}</span> : null;

          const body = isPills ? (
            <>
              <StepMarker step={step} index={index} isPills size={size} />
              <span className="min-w-0">
                <span className={cn('block font-medium', labelSizeClass, isActive && 'font-semibold')}>
                  {step.label}
                </span>
                {srStatusNode}
                {hasDescription ? (
                  <span className={cn('block text-ink-muted', descriptionSizeClass)}>
                    {step.description}
                  </span>
                ) : null}
              </span>
            </>
          ) : isVertical ? (
            <>
              <div className="flex flex-col items-center self-stretch">
                <StepMarker step={step} index={index} isPills={false} size={size} />
                {!isLast ? (
                  <span
                    aria-hidden="true"
                    data-slot="step-connector"
                    className={cn(
                      'my-1 w-0.5 flex-1 min-h-4 rounded-full',
                      connectorDone ? 'bg-ok-border' : 'bg-border',
                    )}
                  />
                ) : null}
              </div>
              <div
                className={cn(
                  'min-w-0 flex-1 pt-0.5',
                  !isLast && (isSmall ? 'pb-3.5' : 'pb-5'),
                )}
              >
                <span
                  className={cn('block font-medium', labelSizeClass, LABEL_STATUS_CLASSES[step.status])}
                >
                  {step.label}
                </span>
                {srStatusNode}
                {hasDescription ? (
                  <span className={cn('mt-0.5 block text-ink-muted', descriptionSizeClass)}>
                    {step.description}
                  </span>
                ) : null}
              </div>
            </>
          ) : (
            <>
              <div className="flex w-full items-center gap-2">
                <StepMarker step={step} index={index} isPills={false} size={size} />
                {!isLast ? (
                  <span
                    aria-hidden="true"
                    data-slot="step-connector"
                    className={cn(
                      'h-0.5 flex-1 rounded-full',
                      connectorDone ? 'bg-ok-border' : 'bg-border',
                    )}
                  />
                ) : null}
              </div>
              <div className={cn('min-w-0', isSmall ? 'mt-1.5' : 'mt-2', !isLast && 'pr-3')}>
                <span
                  className={cn('block font-medium', labelSizeClass, LABEL_STATUS_CLASSES[step.status])}
                >
                  {step.label}
                </span>
                {srStatusNode}
                {hasDescription ? (
                  <span className={cn('mt-0.5 block text-ink-muted', descriptionSizeClass)}>
                    {step.description}
                  </span>
                ) : null}
              </div>
            </>
          );

          const innerClasses = isPills
            ? cn(
                'inline-flex min-w-0 items-center rounded-full border text-left transition-[background-color,border-color,color,opacity] duration-150 ease-out motion-reduce:transition-none',
                isSmall ? 'gap-1.5 px-2.5 py-1' : 'gap-2 px-3 py-1.5',
                isVertical && 'w-full',
                PILL_STATUS_CLASSES[step.status],
                isInteractive && isReachable && 'cursor-pointer hover:border-accent-border',
                isInteractive &&
                  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas disabled:cursor-not-allowed disabled:opacity-60',
              )
            : cn(
                'flex w-full min-w-0 text-left',
                isVertical ? 'items-start gap-3' : 'flex-col items-start',
                isInteractive &&
                  'rounded-lg transition-[opacity,color] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas disabled:cursor-not-allowed disabled:opacity-60 motion-reduce:transition-none',
                isInteractive && isReachable && 'cursor-pointer hover:opacity-90',
              );

          return (
            <li
              key={step.id}
              data-step-id={step.id}
              data-status={step.status}
              className={cn(
                'min-w-0',
                !isPills && !isVertical && 'flex-1',
              )}
            >
              {isInteractive ? (
                <button
                  type="button"
                  disabled={!isReachable}
                  aria-current={isActive ? 'step' : undefined}
                  onClick={() => onStepSelect(step.id, step, index)}
                  className={innerClasses}
                >
                  {body}
                </button>
              ) : (
                <div aria-current={isActive ? 'step' : undefined} className={innerClasses}>
                  {body}
                </div>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
