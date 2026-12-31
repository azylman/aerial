// Declarative icon alias resolver backed by the shared @aerial/ui <Icon> registry.
// Zero external CDN requests, keeping Content-Security-Policy img-src 'self' data: clean.

import { Icon, type IconName } from '@aerial/ui';

const DEFAULT_ICON_NAME: IconName = 'circle';

const ICON_MAP: Readonly<Record<string, IconName>> = {
  aerial: 'rocket',
  alert: 'alert',
  backup: 'download',
  bookmark: 'clipboard',
  books: 'clipboard',
  calendar: 'calendar',
  camera: 'eye',
  chat: 'chat',
  cloud: 'circle',
  code: 'code',
  console: 'terminal',
  database: 'package',
  default: DEFAULT_ICON_NAME,
  docs: 'clipboard',
  download: 'download',
  git: 'code',
  globe: 'circle',
  home: 'home',
  kubernetes: 'package',
  link: 'link',
  lock: 'lock',
  logs: 'checklist',
  mail: 'chat',
  media: 'sparkle',
  metrics: 'pulse',
  music: 'sparkle',
  network: 'target',
  photos: 'eye',
  server: 'package',
  shield: 'shield',
  status: 'pulse',
  storage: 'package',
  sun: 'sun',
  tasks: 'checklist',
  traces: 'pulse',
  wrench: 'wrench',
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

/** Resolves a declarative icon name (tolerating Homepage-style suffixes/prefixes) to an @aerial/ui IconName. */
export function resolveStartpageIconName(iconName?: string): IconName {
  if (iconName === undefined) return DEFAULT_ICON_NAME;
  const cleaned = iconName
    .trim()
    .toLowerCase()
    .replace(/\.(svg|png|webp|jpg|jpeg)$/i, '')
    .replace(/^(mdi|si|sh)-/, '');
  const key = ICON_ALIASES[cleaned] ?? cleaned;
  return ICON_MAP[key] ?? DEFAULT_ICON_NAME;
}

export interface StartpageIconProps {
  readonly name?: string | undefined;
  readonly size?: number;
  readonly className?: string | undefined;
}

/** Decorative local SVG icon for Startpage cards and bookmarks backed by @aerial/ui <Icon>. */
export function StartpageIcon({ name, size = 18, className }: StartpageIconProps) {
  return <Icon name={resolveStartpageIconName(name)} size={size} className={className} />;
}
