import type { BannerVariant } from '../store/wizardStore';

export interface StatusBannerProps {
  variant: BannerVariant;
  message: string;
  onDismiss?: () => void;
}

const SUCCESS_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="banner-icon">
    <circle cx="12" cy="12" r="9.5" />
    <path d="M8 12.3L10.8 15.1L16.5 9" />
  </svg>
);

const INFO_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="banner-icon">
    <circle cx="12" cy="12" r="9.5" />
    <path d="M12 16v-4M12 8h.01" />
  </svg>
);

const ERROR_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="banner-icon">
    <circle cx="12" cy="12" r="9.5" />
    <path d="M12 8v4M12 16h.01" />
  </svg>
);

const DISMISS_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M18 6L6 18M6 6l12 12" />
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
