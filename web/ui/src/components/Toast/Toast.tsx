import { Toast as BaseToast } from '@base-ui/react/toast';
import { cn } from '../../lib/cn';
import { usePortalContainer } from '../../lib/PortalContainer';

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
export type ToastActionProps = BaseToast.Action.Props;
export type ToastCloseProps = BaseToast.Close.Props;

const VIEWPORT_CLASSES =
  'fixed right-4 bottom-4 z-[var(--ae-z-toast)] flex w-[min(24rem,calc(100vw-2rem))] flex-col gap-2 outline-none safe-pb';

const ROOT_BASE_CLASSES =
  'relative flex flex-col gap-1 rounded-xl border bg-surface px-4 py-3 text-ink select-none outline-none transition-[transform,opacity] duration-200 ease-out data-[limited]:hidden data-[starting-style]:translate-y-2 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const ROOT_TONE_CLASSES: Record<ToastTone, string> = {
  neutral: 'border-border shadow-[var(--ae-glass-shadow-sm)]',
  info: 'border-info-border shadow-[inset_3px_0_0_var(--ae-info),var(--ae-glass-shadow-sm)]',
  ok: 'border-ok-border shadow-[inset_3px_0_0_var(--ae-ok),var(--ae-glass-shadow-sm)]',
  warn: 'border-warn-border shadow-[inset_3px_0_0_var(--ae-warn),var(--ae-glass-shadow-sm)]',
  danger: 'border-danger-border shadow-[inset_3px_0_0_var(--ae-danger),var(--ae-glass-shadow-sm)]',
};

const CONTENT_CLASSES = 'flex min-w-0 items-start gap-3';

const TITLE_CLASSES = 'text-sm font-semibold leading-5 text-ink';

const DESCRIPTION_CLASSES = 'text-xs leading-5 text-ink-muted';

const ACTION_CLASSES =
  'inline-flex h-8 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-border bg-surface-elevated px-3 text-xs font-medium text-ink transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const CLOSE_ICON_CLASSES =
  'inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const VALID_TONES = new Set<string>(['neutral', 'info', 'ok', 'warn', 'danger']);

function resolveTone(tone: ToastTone | undefined, type: string | undefined): ToastTone {
  if (tone !== undefined) return tone;
  if (type !== undefined && VALID_TONES.has(type)) return type as ToastTone;
  return 'neutral';
}

function CloseIcon() {
  return (
    <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
      <path
        d="m18 6-12 12M6 6l12 12"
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

function ToastAction({ className, render, ...props }: ToastActionProps) {
  const baseClasses = render !== undefined ? '' : ACTION_CLASSES;
  return (
    <BaseToast.Action
      render={render}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToastClose({
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: ToastCloseProps) {
  const isIconOnly = children === undefined && render === undefined;
  const baseClasses = isIconOnly
    ? CLOSE_ICON_CLASSES
    : render !== undefined
      ? ''
      : ACTION_CLASSES;
  return (
    <BaseToast.Close
      render={render}
      aria-label={ariaLabel ?? (isIconOnly ? 'Close notification' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isIconOnly ? <CloseIcon /> : children}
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
