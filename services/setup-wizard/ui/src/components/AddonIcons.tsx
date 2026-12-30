import type { ReactElement } from 'react';
import agyIcon from '../assets/icons/agy.svg';
import blueskyIcon from '../assets/icons/bluesky.svg';
import claudeIcon from '../assets/icons/claude.svg';
import cloudflareIcon from '../assets/icons/cloudflare.svg';
import googleIcon from '../assets/icons/google.svg';
import homeassistantIcon from '../assets/icons/homeassistant.svg';
import museIcon from '../assets/icons/muse.svg';
import twilioIcon from '../assets/icons/twilio.svg';
import xIcon from '../assets/icons/x.svg';

export const ADDON_LOGOS: Readonly<Record<string, ReactElement>> = {
  google: (
    <img src={googleIcon} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
  ),
  bluesky: (
    <img src={blueskyIcon} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
  ),
  x: (
    <img src={xIcon} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
  ),
  homeassistant: (
    <img src={homeassistantIcon} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
  ),
  cloudflare: (
    <img src={cloudflareIcon} alt="" width={26} height={24} aria-hidden="true" className="shrink-0" />
  ),
  twilio: (
    <img src={twilioIcon} alt="" width={24} height={24} aria-hidden="true" className="shrink-0" />
  ),
  custom: (
    <svg
      width="24"
      height="24"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <line x1="12" y1="5" x2="12" y2="19" />
      <line x1="5" y1="12" x2="19" y2="12" />
    </svg>
  ),
};

export const ENGINE_LOGOS: Readonly<Record<string, ReactElement>> = {
  agy: (
    <img src={agyIcon} alt="" width={20} height={20} aria-hidden="true" className="shrink-0" />
  ),
  claude: (
    <img src={claudeIcon} alt="" width={20} height={20} aria-hidden="true" className="shrink-0" />
  ),
  codex: (
    <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="currentColor"
        d="M22.28 9.82a5.98 5.98 0 0 0-.52-4.91 6.05 6.05 0 0 0-6.51-2.9A6.07 6.07 0 0 0 4.98 4.18a5.98 5.98 0 0 0-4 2.9 6.05 6.05 0 0 0 .74 7.1 5.98 5.98 0 0 0 .51 4.91 6.05 6.05 0 0 0 6.51 2.9 5.98 5.98 0 0 0 4.5 2.01 6.06 6.06 0 0 0 5.77-4.21 5.99 5.99 0 0 0 4-2.9 6.06 6.06 0 0 0-.73-7.07ZM13.26 22.43a4.48 4.48 0 0 1-2.88-1.04l.14-.08 4.78-2.76a.8.8 0 0 0 .39-.68v-6.74l2.02 1.17a.07.07 0 0 1 .04.05v5.58a4.5 4.5 0 0 1-4.49 4.5ZM3.6 18.3a4.47 4.47 0 0 1-.53-3.01l.14.08 4.78 2.76a.77.77 0 0 0 .78 0l5.84-3.37v2.33a.08.08 0 0 1-.03.06l-4.84 2.79a4.5 4.5 0 0 1-6.14-1.64ZM2.34 7.9a4.49 4.49 0 0 1 2.37-1.97V11.6a.77.77 0 0 0 .39.68l5.81 3.35-2.02 1.17a.08.08 0 0 1-.07 0l-4.83-2.79A4.5 4.5 0 0 1 2.34 7.9Zm16.6 3.86-5.84-3.37 2.02-1.16a.08.08 0 0 1 .07 0l4.83 2.79a4.5 4.5 0 0 1-.68 8.11v-5.68a.79.79 0 0 0-.4-.69Zm2.01-3.02-.14-.09-4.77-2.78a.78.78 0 0 0-.79 0L9.41 9.23V6.9a.07.07 0 0 1 .03-.06l4.83-2.79a4.5 4.5 0 0 1 6.68 4.66ZM8.31 12.86l-2.02-1.16a.08.08 0 0 1-.04-.06V6.07a4.5 4.5 0 0 1 7.38-3.45l-.14.08-4.78 2.76a.8.8 0 0 0-.39.68l-.01 6.72Zm1.1-2.37 2.6-1.5 2.6 1.5v3l-2.6 1.5-2.6-1.5v-3Z"
      />
    </svg>
  ),
  muse: (
    <img src={museIcon} alt="" width={22} height={20} aria-hidden="true" className="shrink-0" />
  ),
};

export const DEFAULT_ADDON_LOGO: ReactElement = (
  <svg
    width="24"
    height="24"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
  </svg>
);
