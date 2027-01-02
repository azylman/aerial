import { Toast as BaseToast } from '@base-ui/react/toast';
import { cn, mergeClassName } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';
import {
  CONTROL_TOUCH_MANIPULATION_CLASSES,
  CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
} from '../../lib/styles/buttonStyles';
import { Icon } from '../Icon/Icon';

export type ToastTone = 'neutral' | 'info' | 'ok' | 'warn' | 'danger';

export type ToastProviderProps = BaseToast.Provider.Props;
export type ToastPortalProps = BaseToast.Portal.Props;
export type ToastViewportProps = BaseToast.Viewport.Props;
export interface ToastRootProps extends BaseToast.Root.Props {
  tone?: ToastTone;
}
export type ToastContentProps = BaseToast.Content.Props;
export type ToastTitleProps = BaseToast.Title.Props;
export type ToastDescriptionProps = BaseToast.Description.Props;
export interface ToastActionProps extends BaseToast.Action.Props {
  touchTarget?: boolean;
}
export interface ToastCloseProps extends BaseToast.Close.Props {
  touchTarget?: boolean;
}

const VIEWPORT_CLASSES =
  'fixed bottom-4 z-[var(--ae-z-toast)] flex w-[min(24rem,calc(100vw-2rem))] flex-col gap-2 safe-pb safe-right-4 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface';

const ROOT_BASE_CLASSES =
  'relative flex flex-col gap-1 rounded-lg border bg-surface px-4 py-3 text-ink shadow-md select-none transition-[transform,opacity] ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[limited]:hidden data-[starting-style]:translate-y-2 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const ROOT_TONE_CLASSES: Record<ToastTone, string> = {
  neutral: 'border-border',
  info: 'border-info-border border-l-4 border-l-info',
  ok: 'border-ok-border border-l-4 border-l-ok',
  warn: 'border-warn-border border-l-4 border-l-warn',
  danger: 'border-danger-border border-l-4 border-l-danger',
};

const CONTENT_CLASSES = 'flex min-w-0 items-start gap-3';

const TITLE_CLASSES = 'min-w-0 break-words text-sm font-semibold leading-5 text-ink';

const DESCRIPTION_CLASSES = 'min-w-0 break-words text-xs leading-5 text-ink-muted';

const COARSE_ACTION_CLASSES = 'pointer-coarse:min-h-11 pointer-coarse:min-w-11';

const COARSE_CLOSE_ICON_TOUCH_TARGET_CLASSES =
  "pointer-coarse:relative pointer-coarse:overflow-visible pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";

const ACTION_CLASSES =
  'inline-flex h-8 shrink-0 cursor-pointer items-center justify-center rounded-md border border-border bg-surface-elevated px-3 text-xs font-medium text-ink transition-[background-color,border-color,opacity] ease-out hover:border-accent-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const CLOSE_ICON_CLASSES =
  'inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full border border-transparent bg-transparent text-ink-muted transition-[background-color,color] ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const VALID_TONES = new Set<string>(['neutral', 'info', 'ok', 'warn', 'danger']);

function resolveTone(tone: ToastTone | undefined, type: string | undefined): ToastTone {
  if (tone !== undefined) return tone;
  if (type !== undefined && VALID_TONES.has(type)) return type as ToastTone;
  return 'neutral';
}

function ToastProvider(props: ToastProviderProps) {
  return <BaseToast.Provider {...props} />;
}

function ToastPortal({ container, ...props }: ToastPortalProps) {
  const resolvedContainer = usePortalContainer(container);
  return (
    <BaseToast.Portal
      {...props}
      {...(resolvedContainer !== undefined ? { container: resolvedContainer } : {})}
    />
  );
}

function ToastViewport({ className, ...props }: ToastViewportProps) {
  return (
    <BaseToast.Viewport className={mergeClassName(VIEWPORT_CLASSES, className)} {...props} />
  );
}

function ToastRoot({ tone, toast, className, ...props }: ToastRootProps) {
  const resolvedTone = resolveTone(tone, toast.type);
  const baseClasses = cn(ROOT_BASE_CLASSES, ROOT_TONE_CLASSES[resolvedTone]);
  return (
    <BaseToast.Root
      toast={toast}
      data-tone={resolvedTone}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToastContent({ className, ...props }: ToastContentProps) {
  return <BaseToast.Content className={mergeClassName(CONTENT_CLASSES, className)} {...props} />;
}

function ToastTitle({ className, ...props }: ToastTitleProps) {
  return <BaseToast.Title className={mergeClassName(TITLE_CLASSES, className)} {...props} />;
}

function ToastDescription({ className, ...props }: ToastDescriptionProps) {
  return (
    <BaseToast.Description className={mergeClassName(DESCRIPTION_CLASSES, className)} {...props} />
  );
}

function ToastAction({ touchTarget = false, className, render, ...props }: ToastActionProps) {
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          ACTION_CLASSES,
          touchTarget
            ? cn('min-h-12 min-w-12', CONTROL_TOUCH_MANIPULATION_CLASSES)
            : COARSE_ACTION_CLASSES,
        );
  return (
    <BaseToast.Action
      {...(touchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToastClose({
  touchTarget = false,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ToastCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? cn(
        CLOSE_ICON_CLASSES,
        touchTarget ? CONTROL_TOUCH_TARGET_CENTERED_CLASSES : COARSE_CLOSE_ICON_TOUCH_TARGET_CLASSES,
      )
    : render !== undefined
      ? ''
      : cn(
          ACTION_CLASSES,
          touchTarget
            ? cn('min-h-12 min-w-12', CONTROL_TOUCH_MANIPULATION_CLASSES)
            : COARSE_ACTION_CLASSES,
        );
  return (
    <BaseToast.Close
      {...(touchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close notification' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? <Icon name="x" /> : children}
    </BaseToast.Close>
  );
}

export const Toast = {
  Provider: ToastProvider,
  Portal: ToastPortal,
  Viewport: ToastViewport,
  Root: ToastRoot,
  Content: ToastContent,
  Title: ToastTitle,
  Description: ToastDescription,
  Action: ToastAction,
  Close: ToastClose,
};

export const createToastManager = BaseToast.createToastManager;
export const useToastManager = BaseToast.useToastManager;
