import { useEffect, useState, type ReactElement } from 'react';
import { isRecord, type AddonCatalogEntry, type StatusResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import './addon-ready-steps.css';

type AddonsLoadView =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; addons: AddonCatalogEntry[] };

const ADDON_SUBTITLES: Readonly<Record<string, string>> = {
  google: 'Gmail & Calendar',
  homeassistant: 'Smart home',
  cloudflare: 'DNS & Tunnels',
  bluesky: 'Posts & DMs',
  x: 'Posts & mentions',
};

const APPS_HERO_ICON = (
  <svg width="30" height="30" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
  </svg>
);

const CHECK_ICON = (
  <svg width="12" height="12" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path d="M2.5 7.2L5.5 10.2L11.5 3.8" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const ADDON_ICONS: Readonly<Record<string, ReactElement>> = {
  google: (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <rect x="2" y="4" width="20" height="16" rx="2" />
      <path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" />
    </svg>
  ),
  homeassistant: (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
      <polyline points="9 22 9 12 15 12 15 22" />
    </svg>
  ),
  cloudflare: (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" />
    </svg>
  ),
  bluesky: (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M12 10.8c-1.1-2.3-4.1-6.5-7-8.2C2.3 1 1 2.2 1 5.2c0 2.9 1.1 7.3 2.5 8.9 1.5 1.7 3.8 1.5 5.4.8-2.4.7-4.5 2.4-2.8 5.2 1.7 2.7 4.9.5 5.9-2.2 1 2.7 4.2 4.9 5.9 2.2 1.7-2.8-.4-4.5-2.8-5.2 1.6.7 3.9.9 5.4-.8 1.4-1.6 2.5-6 2.5-8.9 0-3-1.3-4.2-4-2.6-2.9 1.7-5.9 5.9-7 8.2Z" />
    </svg>
  ),
  x: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <path d="M4 4l16 16M20 4L4 20" />
    </svg>
  ),
};

const DEFAULT_ADDON_ICON = (
  <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
  </svg>
);

function hasOAuthEntry(oauthStatus: unknown, provider: string): boolean {
  if (!isRecord(oauthStatus)) return false;
  const direct = oauthStatus[provider];
  if (isRecord(direct) && (direct['configured'] === true || direct['connected'] === true)) {
    return true;
  }
  const providers = oauthStatus['providers'];
  if (isRecord(providers)) {
    const entry = providers[provider];
    if (isRecord(entry) && (entry['configured'] === true || entry['connected'] === true)) {
      return true;
    }
  }
  return false;
}

export function isAddonConfigured(name: string, status: StatusResponse | null): boolean {
  if (!status) return false;
  const keys = status.configured_keys ?? {};
  switch (name) {
    case 'google':
      return Boolean(keys['GOOGLE_OAUTH_CLIENT_ID'] || keys['GOOGLE_OAUTH_CLIENT_SECRET'] || hasOAuthEntry(status.oauth_status, 'google'));
    case 'bluesky':
      return Object.entries(keys).some(([k, v]) => v && k.startsWith('BSKY_') && k.endsWith('_APP_PASSWORD'));
    case 'x':
      return Boolean(keys['X_OAUTH_CLIENT_SECRET'] || hasOAuthEntry(status.oauth_status, 'x'));
    case 'homeassistant':
      return Boolean(keys['HA_TOKEN'] || keys['HA_URL']);
    case 'cloudflare':
      return Boolean(keys['CLOUDFLARE_MCP_TOKEN']);
    default:
      return false;
  }
}

export default function AddonsPickerStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const selectedAddons = useWizardStore((s) => s.selectedAddons);
  const setSelectedAddons = useWizardStore((s) => s.setSelectedAddons);
  const setStep = useWizardStore((s) => s.setStep);

  const [loadView, setLoadView] = useState<AddonsLoadView>({ kind: 'loading' });

  useEffect(() => {
    let cancelled = false;
    async function fetchAddons(): Promise<void> {
      setLoadView({ kind: 'loading' });
      try {
        const res = await apiClient.listAddons();
        if (!cancelled) {
          setLoadView({ kind: 'ready', addons: res.addons });
        }
      } catch (err: unknown) {
        if (!cancelled) {
          const message = err instanceof Error ? err.message : 'Unable to load available add-ons';
          setLoadView({ kind: 'error', message });
        }
      }
    }
    void fetchAddons();
    return () => {
      cancelled = true;
    };
  }, [apiClient]);

  function handleToggle(addonName: string): void {
    const exists = selectedAddons.includes(addonName);
    if (exists) {
      setSelectedAddons(selectedAddons.filter((name) => name !== addonName));
    } else {
      setSelectedAddons([...selectedAddons, addonName]);
    }
  }

  return (
    <section className="screen-card" aria-labelledby="step-addons-picker-heading">
      <div className="screen-hero">
        <div className="hero-badge hero-badge-info" aria-hidden="true">
          {APPS_HERO_ICON}
        </div>
        <h1 id="step-addons-picker-heading" className="screen-title">
          Connect Your Apps
        </h1>
        <p className="screen-subtitle">
          Select any apps you want to set up now. We&apos;ll walk through them one by one.
        </p>
      </div>

      {loadView.kind === 'loading' ? (
        <div className="loading-state" role="status">
          Loading available integrations...
        </div>
      ) : null}

      {loadView.kind === 'error' ? (
        <StatusBanner variant="error" message={loadView.message} />
      ) : null}

      {loadView.kind === 'ready' ? (
        <div className="connector-grid" role="group" aria-label="Available integrations">
          {loadView.addons.map((addon) => {
            const selected = selectedAddons.includes(addon.name);
            const configured = isAddonConfigured(addon.name, status);
            const sub = ADDON_SUBTITLES[addon.name] ?? 'Integration';
            const icon = ADDON_ICONS[addon.name] ?? DEFAULT_ADDON_ICON;

            return (
              <button
                key={addon.name}
                type="button"
                className={selected ? 'connector-tile selected' : 'connector-tile'}
                aria-pressed={selected}
                onClick={() => handleToggle(addon.name)}
              >
                <span className="tile-check" aria-hidden="true">
                  {CHECK_ICON}
                </span>
                <span className="connector-tile-icon" aria-hidden="true">
                  {icon}
                </span>
                <span className="connector-tile-name">{addon.display_name}</span>
                <span className="connector-tile-sub">{sub}</span>
                {configured ? (
                  <span className="badge badge-ok">
                    {CHECK_ICON}
                    Configured
                  </span>
                ) : null}
              </button>
            );
          })}
        </div>
      ) : null}

      <div className="screen-footer">
        <button type="button" className="btn btn-ghost" onClick={() => setStep(4)}>
          ← Back
        </button>
        <div className="footer-right">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(7)}>
            Skip for now
          </button>
          <button
            type="button"
            className="btn btn-primary"
            disabled={selectedAddons.length === 0}
            onClick={() => setStep(6)}
          >
            Continue →
          </button>
        </div>
      </div>
    </section>
  );
}
