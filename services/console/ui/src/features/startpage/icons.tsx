// Local bundled 24x24 SVG icon registry for Startpage cards and bookmarks.
// Zero external CDN requests, keeping Content-Security-Policy img-src 'self' data: clean.

const DEFAULT_ICON_PATH = 'M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z';

const ICON_PATHS: Readonly<Record<string, string>> = {
  aerial: 'M12 3l8 16-8-4.5L4 19 12 3zM12 3v11.5',
  alert: 'M12 9v4M12 17h.01M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z',
  backup: 'M12 3v12M7 10l5 5 5-5M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2',
  bookmark: 'M6 3h12a1 1 0 0 1 1 1v17l-7-4-7 4V4a1 1 0 0 1 1-1z',
  books: 'M4 5a2 2 0 0 1 2-2h6v18H6a2 2 0 0 1-2-2V5zM12 3h6a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-6V3z',
  calendar: 'M5 4h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM16 2v4M8 2v4M3 10h18',
  camera: 'M4 8a2 2 0 0 1 2-2h2l1.5-2h5L16 6h2a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8zM12 16a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z',
  chat: 'M21 12a8 8 0 0 1-11.6 7.1L4 20l1-4.6A8 8 0 1 1 21 12z',
  cloud: 'M7 18h10a4 4 0 0 0 .8-7.9A5.5 5.5 0 0 0 7.2 8.7 3.5 3.5 0 0 0 7 18z',
  code: 'M8 9l-4 3 4 3M16 9l4 3-4 3M14 5l-4 14',
  console: 'M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6zM8 10l2.5 2L8 14M13 14h3',
  database: 'M4 6c0 1.66 3.58 3 8 3s8-1.34 8-3-3.58-3-8-3-8 1.34-8 3zM4 6v6c0 1.66 3.58 3 8 3s8-1.34 8-3V6M4 12v6c0 1.66 3.58 3 8 3s8-1.34 8-3v-6',
  default: DEFAULT_ICON_PATH,
  docs: 'M6 3h9l4 4v14H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM14 3v5h5M8 12h8M8 16h6',
  download: 'M12 3v12M7 10l5 5 5-5M5 21h14',
  git: 'M6 3v12M18 9a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM6 21a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM18 9a9 9 0 0 1-9 9',
  globe: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18',
  home: 'M3 10.5 12 3l9 7.5M5 9.5V20a1 1 0 0 0 1 1h4v-6h4v6h4a1 1 0 0 0 1-1V9.5',
  kubernetes: 'M12 2l8.5 4.9v9.8L12 21.6l-8.5-4.9V6.9L12 2zM12 7v10M7.5 9.5l9 5M16.5 9.5l-9 5',
  link: 'M10 13a5 5 0 0 0 7.1 0l2.8-2.8a5 5 0 0 0-7.1-7.1L11.3 4.6M14 11a5 5 0 0 0-7.1 0l-2.8 2.8a5 5 0 0 0 7.1 7.1l1.5-1.5',
  lock: 'M6 11h12a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2zM8 11V7a4 4 0 0 1 8 0v4',
  logs: 'M4 6h16M4 11h12M4 16h16M4 21h9',
  mail: 'M4 6h16a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1zM3 7l9 6 9-6',
  media: 'M4 5a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V5zM10 9l5 3-5 3V9z',
  metrics: 'M4 19h16M6 16v-5M11 16V8M16 16v-3M20 16V6',
  music: 'M9 18V5l12-2v13M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0zM21 16a3 3 0 1 1-6 0 3 3 0 0 1 6 0z',
  network: 'M12 12a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM5 19a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM19 19a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM12 12v3M6.6 15.8 10.4 11.4M17.4 15.8 13.6 11.4',
  photos: 'M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6zM8.5 10a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3zM20 16l-5-5-6 6-2-2-3 3',
  server: 'M4 5a1 1 0 0 1 1-1h14a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5zM4 15a1 1 0 0 1 1-1h14a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1v-4zM8 7h.01M8 17h.01',
  shield: 'M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z',
  status: 'M22 12h-4l-3 9L9 3l-3 9H2',
  storage: 'M4 6h16v4H4zM4 14h16v4H4zM7 8h.01M7 16h.01M11 8h6M11 16h6',
  sun: 'M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4',
  tasks: 'M10 6h11M10 12h11M10 18h11M3 6l1.5 1.5L7 5M3 12l1.5 1.5L7 11M3 18l1.5 1.5L7 17',
  traces: 'M4 6h6v4H4zM14 14h6v4h-6zM10 8h2a2 2 0 0 1 2 2v6',
  wrench: 'M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.8-3.8a6 6 0 0 1-7.9 7.9l-6.9 6.9a2.1 2.1 0 0 1-3-3l6.9-6.9a6 6 0 0 1 7.9-7.9z',
};

const ICON_ALIASES: Readonly<Record<string, string>> = {
  adguard: 'shield',
  'adguard-home': 'shield',
  arr: 'media',
  chart: 'metrics',
  cloudflare: 'cloud',
  dashboard: 'metrics',
  docker: 'server',
  document: 'docs',
  documentation: 'docs',
  dns: 'network',
  gatus: 'status',
  github: 'git',
  grafana: 'metrics',
  ha: 'home',
  homeassistant: 'home',
  'home-assistant': 'home',
  immich: 'photos',
  jellyfin: 'media',
  k3s: 'kubernetes',
  k8s: 'kubernetes',
  nas: 'storage',
  perses: 'metrics',
  pihole: 'shield',
  'pi-hole': 'shield',
  plex: 'media',
  prometheus: 'metrics',
  protect: 'camera',
  qnap: 'storage',
  radarr: 'media',
  router: 'network',
  sonarr: 'media',
  terminal: 'console',
  unifi: 'network',
  'unifi-protect': 'camera',
  uptime: 'status',
  victorialogs: 'logs',
  victoriametrics: 'metrics',
  victoriatraces: 'traces',
  vpn: 'lock',
  weather: 'sun',
};

/** Resolves a declarative icon name (tolerating Homepage-style suffixes/prefixes) to a local SVG path. */
export function resolveStartpageIconPath(iconName?: string): string {
  if (iconName === undefined) return DEFAULT_ICON_PATH;
  const cleaned = iconName
    .trim()
    .toLowerCase()
    .replace(/\.(svg|png|webp|jpg|jpeg)$/i, '')
    .replace(/^(mdi|si|sh)-/, '');
  const key = ICON_ALIASES[cleaned] ?? cleaned;
  return ICON_PATHS[key] ?? DEFAULT_ICON_PATH;
}

export interface StartpageIconProps {
  readonly name?: string | undefined;
  readonly size?: number;
  readonly className?: string | undefined;
}

/** Decorative local SVG icon for Startpage cards and bookmarks. */
export function StartpageIcon({ name, size = 18, className }: StartpageIconProps) {
  const d = resolveStartpageIconPath(name);
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      className={className}
    >
      <path d={d} />
    </svg>
  );
}
