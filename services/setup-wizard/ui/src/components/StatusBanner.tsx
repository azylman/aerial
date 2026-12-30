import { Banner, type BannerTone } from '@aerial/ui';
import type { BannerVariant } from '../store/wizardStore';

export interface StatusBannerProps {
  variant: BannerVariant;
  message: string;
  onDismiss?: () => void;
}

const VARIANT_TO_TONE: Record<BannerVariant, BannerTone> = {
  success: 'ok',
  info: 'info',
  error: 'danger',
};

export function StatusBanner({ variant, message, onDismiss }: StatusBannerProps) {
  return (
    <Banner
      tone={VARIANT_TO_TONE[variant]}
      data-variant={variant}
      {...(onDismiss ? { onDismiss } : {})}
    >
      <span className="break-words">{message}</span>
    </Banner>
  );
}
