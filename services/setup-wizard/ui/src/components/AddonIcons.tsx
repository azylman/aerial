import { Icon } from '@aerial/ui';
import type { ReactElement } from 'react';
import agyIcon from '../assets/icons/agy.svg';
import blueskyIcon from '../assets/icons/bluesky.svg';
import claudeIcon from '../assets/icons/claude.svg';
import cloudflareIcon from '../assets/icons/cloudflare.svg';
import codexIcon from '../assets/icons/codex.svg';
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
  custom: <Icon name="plus" size={24} strokeWidth={1.75} />,
};

export const ENGINE_LOGOS: Readonly<Record<string, ReactElement>> = {
  agy: (
    <img src={agyIcon} alt="" width={20} height={20} aria-hidden="true" className="shrink-0" />
  ),
  claude: (
    <img src={claudeIcon} alt="" width={20} height={20} aria-hidden="true" className="shrink-0" />
  ),
  codex: (
    <img src={codexIcon} alt="" width={20} height={20} aria-hidden="true" className="shrink-0" />
  ),
  muse: (
    <img src={museIcon} alt="" width={22} height={20} aria-hidden="true" className="shrink-0" />
  ),
};

export const DEFAULT_ADDON_LOGO: ReactElement = (
  <Icon name="package" size={24} strokeWidth={1.75} />
);
