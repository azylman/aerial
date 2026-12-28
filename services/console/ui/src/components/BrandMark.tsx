import { memo } from 'react';

/** Aerial tile mark shared by the standalone Startpage shell and the Console header. */
export const BrandMark = memo(function BrandMark() {
  return (
    <div className="brand-badge inline-flex size-6 shrink-0 items-center justify-center leading-none">
      <svg
        xmlns="http://www.w3.org/2000/svg"
        viewBox="0 0 128 128"
        fill="none"
        aria-hidden="true"
        className="block size-full"
      >
        <defs>
          <linearGradient id="aerial-tile-bg" x1="0" y1="0" x2="0" y2="128" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#181825" />
            <stop offset="100%" stopColor="#1e1e2e" />
          </linearGradient>
          <linearGradient id="aerial-tile-accent" x1="8" y1="0" x2="120" y2="0" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#cba6f7" />
            <stop offset="100%" stopColor="#89b4fa" />
          </linearGradient>
        </defs>
        <rect
          x="2"
          y="2"
          width="124"
          height="124"
          rx="24"
          fill="url(#aerial-tile-bg)"
          stroke="#313244"
          strokeWidth="1.5"
        />
        <rect x="42" y="12" width="44" height="3.5" rx="1.75" fill="url(#aerial-tile-accent)" />
        <g transform="translate(6, 24) scale(0.90625)" fill="url(#aerial-tile-accent)">
          <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
          <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
          <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
          <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
        </g>
      </svg>
    </div>
  );
});
