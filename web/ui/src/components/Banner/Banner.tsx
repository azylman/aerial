import type { ComponentPropsWithRef, ReactNode } from 'react';
import { cn } from '../../lib/cn';
import { Button } from '../Button/Button';
import { Icon, type IconName } from '../Icon/Icon';

export type BannerTone = 'accent' | 'info' | 'ok' | 'warn' | 'danger';

export interface BannerProps extends Omit<ComponentPropsWithRef<'div'>, 'title'> {
  tone?: BannerTone;
  title?: ReactNode;
  icon?: ReactNode;
  action?: ReactNode;
  onDismiss?: () => void;
  dismissLabel?: string;
}

const BASE_CLASSES = 'flex w-full items-start gap-3 rounded-lg border px-4 py-3 text-sm leading-5 text-ink';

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

const TONE_ICONS: Record<BannerTone, IconName> = {
  accent: 'info',
  info: 'info',
  ok: 'check-circle',
  warn: 'alert-triangle',
  danger: 'x-circle',
};

export function Banner({
  tone = 'info',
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
      className={cn(BASE_CLASSES, TONE_CLASSES[tone], className)}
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
        <Icon name={TONE_ICONS[tone]} size={16} className={cn('mt-0.5', ICON_TONE_CLASSES[tone])} />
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
              touchTarget
              variant="ghost"
              size="sm"
              aria-label={dismissLabel}
              onClick={onDismiss}
              className="-my-1 -mr-1.5"
            >
              <Icon name="x" size={16} />
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
