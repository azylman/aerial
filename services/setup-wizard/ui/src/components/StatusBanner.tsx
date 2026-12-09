import type { BannerVariant } from '../store/wizardStore';

export interface StatusBannerProps {
  variant: BannerVariant;
  message: string;
  onDismiss?: () => void;
}

const SUCCESS_ICON = (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" className="banner-icon">
    <circle cx="8" cy="8" r="7" stroke="currentColor" strokeWidth="1.5" />
    <path d="M5 8.2L7.1 10.3L11.2 6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const INFO_ICON = (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" className="banner-icon">
    <circle cx="8" cy="8" r="7" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 7.2V11.2M8 4.8H8.01" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

const ERROR_ICON = (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" className="banner-icon">
    <circle cx="8" cy="8" r="7" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 4.6V8.6M8 11.2H8.01" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

const DISMISS_ICON = (
  <svg width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path d="M3.5 3.5L10.5 10.5M10.5 3.5L3.5 10.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

export function StatusBanner({ variant, message, onDismiss }: StatusBannerProps) {
  const icon = variant === 'success' ? SUCCESS_ICON : variant === 'error' ? ERROR_ICON : INFO_ICON;
  const role = variant === 'error' ? 'alert' : 'status';

  return (
    <div className="status-banner" data-variant={variant} role={role}>
      <div className="status-banner-content">
        {icon}
        <span>{message}</span>
      </div>
      {onDismiss ? (
        <button
          type="button"
          className="banner-dismiss"
          aria-label="Dismiss notification"
          onClick={onDismiss}
        >
          {DISMISS_ICON}
        </button>
      ) : null}
    </div>
  );
}
