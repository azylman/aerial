import type { ReactElement } from 'react';

export const ADDON_LOGOS: Readonly<Record<string, ReactElement>> = {
  google: (
    <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="#4285F4"
        d="M23.49 12.27c0-.79-.07-1.54-.19-2.27H12v4.51h6.47a5.53 5.53 0 0 1-2.4 3.63v3.02h3.88c2.27-2.09 3.54-5.17 3.54-8.89Z"
      />
      <path
        fill="#34A853"
        d="M12 24c3.24 0 5.95-1.08 7.93-2.91l-3.88-3.02c-1.08.72-2.45 1.16-4.05 1.16-3.12 0-5.77-2.11-6.72-4.96H1.29v3.12A11.99 11.99 0 0 0 12 24Z"
      />
      <path
        fill="#FBBC05"
        d="M5.28 14.27a7.2 7.2 0 0 1 0-4.54V6.61H1.29a11.99 11.99 0 0 0 0 10.78l3.99-3.12Z"
      />
      <path
        fill="#EA4335"
        d="M12 4.77c1.77 0 3.35.61 4.6 1.8l3.42-3.42C17.95 1.19 15.24 0 12 0 7.31 0 3.26 2.69 1.29 6.61l3.99 3.12c.95-2.85 3.6-4.96 6.72-4.96Z"
      />
    </svg>
  ),
  bluesky: (
    <svg width="24" height="24" viewBox="0 0 600 530" aria-hidden="true">
      <path
        fill="#0085FF"
        d="m135.72 44.03c66.496 49.921 138.02 151.14 164.28 205.46 26.262-54.316 97.782-155.54 164.28-205.46 47.98-36.021 125.72-63.892 125.72 24.795 0 17.712-10.155 148.79-16.111 170.07-20.703 73.984-96.144 92.854-163.25 81.433 117.3 19.964 147.14 86.092 82.697 152.22-122.39 125.59-175.91-31.511-189.63-71.766-2.514-7.3797-3.6904-10.832-3.7077-7.8964-0.0174-2.9357-1.1937 0.51669-3.7077 7.8964-13.714 40.255-67.233 197.36-189.63 71.766-64.444-66.128-34.605-132.26 82.697-152.22-67.108 11.421-142.55-7.4491-163.25-81.433-5.9562-21.282-16.111-152.36-16.111-170.07 0-88.687 77.742-60.816 125.72-24.795z"
      />
    </svg>
  ),
  x: (
    <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true">
      <rect
        x="0.5"
        y="0.5"
        width="23"
        height="23"
        rx="5.5"
        fill="#000000"
        stroke="rgba(255,255,255,0.16)"
        strokeWidth="0.75"
      />
      <path
        fill="#FFFFFF"
        transform="translate(4.08 4.08) scale(0.66)"
        d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z"
      />
    </svg>
  ),
  homeassistant: (
    <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="#18BCF2"
        d="M11.47 2.22a.75.75 0 0 1 1.06 0l9.25 9.25a.75.75 0 0 1-.53 1.28H19.5v7.5A1.75 1.75 0 0 1 17.75 22h-4.5v-4.63l2.44-2.44a1.5 1.5 0 1 0-1.06-1.06l-1.88 1.88V10.9a1.5 1.5 0 1 0-1.5 0v4.85l-1.88-1.88a1.5 1.5 0 1 0-1.06 1.06l2.44 2.44V22h-4.5A1.75 1.75 0 0 1 4.5 20.25v-7.5H2.75a.75.75 0 0 1-.53-1.28l9.25-9.25Z"
      />
    </svg>
  ),
  cloudflare: (
    <svg width="26" height="24" viewBox="0 0 32 24" aria-hidden="true">
      <path
        fill="#F38020"
        d="M22.7 19.5H7.2a4.6 4.6 0 0 1-.7-9.15A6.5 6.5 0 0 1 19 8.1a5.4 5.4 0 0 1 3.7 1.45 4.8 4.8 0 0 1 0 9.95Z"
      />
      <path
        fill="#FAAE40"
        d="M24.2 12.1a3.9 3.9 0 0 0-1.35.24 4.8 4.8 0 0 1-.15 7.16h3.2a3.7 3.7 0 0 0-1.7-7.4Z"
      />
    </svg>
  ),
  twilio: (
    <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true">
      <circle cx="12" cy="12" r="11" fill="#F22F46" />
      <circle cx="12" cy="12" r="8.2" fill="none" stroke="#FFFFFF" strokeWidth="1.9" />
      <circle cx="9.4" cy="9.4" r="1.7" fill="#FFFFFF" />
      <circle cx="14.6" cy="9.4" r="1.7" fill="#FFFFFF" />
      <circle cx="9.4" cy="14.6" r="1.7" fill="#FFFFFF" />
      <circle cx="14.6" cy="14.6" r="1.7" fill="#FFFFFF" />
    </svg>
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
    <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true">
      <defs>
        <linearGradient id="ae-gemini-grad" x1="0%" y1="0%" x2="100%" y2="100%">
          <stop offset="0%" stopColor="#4285F4" />
          <stop offset="55%" stopColor="#9B72CB" />
          <stop offset="100%" stopColor="#D96570" />
        </linearGradient>
      </defs>
      <path
        fill="url(#ae-gemini-grad)"
        d="M12 1.5c.4 5.7 4.8 10.1 10.5 10.5-5.7.4-10.1 4.8-10.5 10.5-.4-5.7-4.8-10.1-10.5-10.5C7.2 11.6 11.6 7.2 12 1.5Z"
      />
    </svg>
  ),
  claude: (
    <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true">
      <g stroke="#D97757" strokeWidth="2.1" strokeLinecap="round">
        <line x1="12" y1="2.2" x2="12" y2="9.2" />
        <line x1="12" y1="14.8" x2="12" y2="21.8" />
        <line x1="2.2" y1="12" x2="9.2" y2="12" />
        <line x1="14.8" y1="12" x2="21.8" y2="12" />
        <line x1="5.1" y1="5.1" x2="9.9" y2="9.9" />
        <line x1="14.1" y1="14.1" x2="18.9" y2="18.9" />
        <line x1="18.9" y1="5.1" x2="14.1" y2="9.9" />
        <line x1="9.9" y1="14.1" x2="5.1" y2="18.9" />
      </g>
    </svg>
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
    <svg width="22" height="20" viewBox="0 0 28 18" fill="none" aria-hidden="true">
      <path
        d="M6.8 3.2c-2.8 0-4.8 2.5-4.8 5.8s2 5.8 4.8 5.8c2.6 0 4.5-2.1 7.2-5.8 2.7-3.7 4.6-5.8 7.2-5.8 2.8 0 4.8 2.5 4.8 5.8s-2 5.8-4.8 5.8c-2.6 0-4.5-2.1-7.2-5.8C11.3 5.3 9.4 3.2 6.8 3.2Z"
        stroke="#0081FB"
        strokeWidth="2.4"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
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
