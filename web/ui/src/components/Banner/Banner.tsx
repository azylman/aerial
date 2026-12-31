import type { ComponentPropsWithRef, ReactNode } from 'react';
import { cn } from '../../lib/cn';
import { Button } from '../Button/Button';

export type BannerTone = 'accent' | 'info' | 'ok' | 'warn' | 'danger';
export type BannerSize = 'sm' | 'md';

export interface BannerProps extends Omit<ComponentPropsWithRef<'div'>, 'title'> {
  tone?: BannerTone;
  size?: BannerSize;
  title?: ReactNode;
  icon?: ReactNode;
  action?: ReactNode;
  onDismiss?: () => void;
  dismissLabel?: string;
}

const BASE_CLASSES = 'flex w-full items-start rounded-xl border text-ink';

const TONE_CLASSES: Record<BannerTone, string> = {
  accent: 'border-accent-border bg-accent-soft',
  info: 'border-info-border bg-info-soft',
  ok: 'border-ok-border bg-ok-soft',
  warn: 'border-warn-border bg-warn-soft',
  danger: 'border-danger-border bg-danger-soft',
};

const ICON_TONE_CLASSES: Record<BannerTone, string> = {
  accent: 'text-accent',
  info: 'text-info',
  ok: 'text-ok',
  warn: 'text-warn',
  danger: 'text-danger',
};

const SIZE_CLASSES: Record<BannerSize, string> = {
  sm: 'gap-2.5 px-3 py-2 text-xs leading-5',
  md: 'gap-3 px-4 py-3 text-sm leading-5',
};

function ToneIconPaths({ tone }: { tone: BannerTone }) {
  switch (tone) {
    case 'accent':
    case 'info':
      return (
        <>
          <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="1.75" />
          <path
            d="M12 11v5m0-8h.01"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      );
    case 'ok':
      return (
        <>
          <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="1.75" />
          <path
            d="m8.5 12.5 2.25 2.25L15.5 9.5"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      );
    case 'warn':
      return (
        <>
          <path
            d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path
            d="M12 9v4m0 4h.01"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      );
    case 'danger':
      return (
        <>
          <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="1.75" />
          <path
            d="m15 9-6 6m0-6 6 6"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      );
  }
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

export function Banner({
  tone = 'info',
  size = 'md',
  title,
  icon,
  action,
  onDismiss,
  dismissLabel = 'Dismiss notification',
  role,
  className,
  children,
  ...props
}: BannerProps) {
  const computedRole = role ?? (tone === 'danger' || tone === 'warn' ? 'alert' : 'status');

  return (
    <div
      role={computedRole}
      data-tone={tone}
      data-size={size}
      className={cn(BASE_CLASSES, TONE_CLASSES[tone], SIZE_CLASSES[size], className)}
      {...props}
    >
      {icon === null ? null : icon !== undefined ? (
        <span
          aria-hidden="true"
          className={cn('mt-0.5 flex size-4 shrink-0 items-center justify-center', ICON_TONE_CLASSES[tone])}
        >
          {icon}
        </span>
      ) : (
        <svg
          aria-hidden="true"
          className={cn('mt-0.5 size-4 shrink-0', ICON_TONE_CLASSES[tone])}
          viewBox="0 0 24 24"
          fill="none"
        >
          <ToneIconPaths tone={tone} />
        </svg>
      )}
      <div className="min-w-0 flex-1 space-y-0.5">
        {title !== undefined ? <div className="font-semibold text-ink">{title}</div> : null}
        {children !== undefined ? <div className="text-ink">{children}</div> : null}
      </div>
      {action !== undefined || onDismiss !== undefined ? (
        <div className="flex shrink-0 items-center gap-1.5">
          {action}
          {onDismiss !== undefined ? (
            <Button
              iconOnly
              variant="ghost"
              size="sm"
              aria-label={dismissLabel}
              onClick={onDismiss}
              className="-my-1 -mr-1.5"
            >
              <CloseIcon />
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
