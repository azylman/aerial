import { useEffect, useState } from 'react';
import { isRecord, type AddonCatalogEntry, type StatusResponse } from '../api/schemas';
import { ADDON_LOGOS, DEFAULT_ADDON_LOGO } from '../components/AddonIcons';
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
  twilio: 'Phone calls & SMS',
};

const APPS_HERO_ICON = (
  <svg width="30" height="30" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
  </svg>
);

const CHECK_ICON = (
  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

function hasOAuthEntry(oauthStatus: unknown, provider: string): boolean {
  if (!isRecord(oauthStatus)) return false;
  const direct = oauthStatus[provider];
  if (isRecord(direct) && (direct['configured'] === true || direct['connected'] === true)) {
    return true;
  }
  const providers = oauthStatus['providers'];
  if (Array.isArray(providers)) {
    return providers.some(
      (item) =>
        isRecord(item) &&
        typeof item['provider'] === 'string' &&
        item['provider'].trim().toLowerCase() === provider &&
        (item['configured'] === true || item['connected'] === true),
    );
  }
  if (isRecord(providers)) {
    const entry = providers[provider];
    if (isRecord(entry) && (entry['configured'] === true || entry['connected'] === true)) {
      return true;
    }
  }
  return false;
}

export function isAddonConfigured(
  name: string,
  status: StatusResponse | null,
  savedAddons?: Readonly<Record<string, boolean>>,
): boolean {
  if (savedAddons?.[name]) return true;
  if (!status) return false;
  const keys = status.configured_keys ?? {};
  switch (name) {
    case 'google':
      return Boolean(
        keys['GOOGLE_OAUTH_CLIENT_SECRET'] ||
          status.google_oauth_connected ||
          hasOAuthEntry(status.oauth_status, 'google'),
      );
    case 'bluesky':
      return Object.entries(keys).some(([k, v]) => v && k.startsWith('BSKY_') && k.endsWith('_APP_PASSWORD'));
    case 'x':
      return Boolean(keys['X_OAUTH_CLIENT_SECRET'] || hasOAuthEntry(status.oauth_status, 'x'));
    case 'homeassistant':
      return Boolean(keys['HA_TOKEN']);
    case 'cloudflare':
      return Boolean(keys['CLOUDFLARE_MCP_TOKEN']);
    case 'twilio':
      return Boolean(keys['TWILIO_AUTH_TOKEN']);
    default:
      return false;
  }
}

export default function AddonsPickerStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const assistantName = useWizardStore((s) => s.assistantName);
  const selectedAddons = useWizardStore((s) => s.selectedAddons);
  const savedAddons = useWizardStore((s) => s.savedAddons);
  const setSelectedAddons = useWizardStore((s) => s.setSelectedAddons);
  const setStep = useWizardStore((s) => s.setStep);
  const refreshStatus = useWizardStore((s) => s.refreshStatus);

  const [loadView, setLoadView] = useState<AddonsLoadView>({ kind: 'loading' });

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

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

  const selectedCount = selectedAddons.length;
  const primaryActionLabel =
    selectedCount === 0
      ? 'Skip for now'
      : selectedCount === 1
        ? 'Connect 1 app'
        : `Connect ${selectedCount} apps`;

  function handlePrimaryAction(): void {
    if (selectedAddons.length > 0) {
      void apiClient.prepullAddons(selectedAddons).catch(() => {});
    }
    setStep(selectedCount === 0 ? 8 : 7);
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
          Select any apps you want to set up now — you can change this at any time, or ask{' '}
          {assistantName.trim() || 'Aerial'} to set it up for you when we finish. We&apos;ll walk
          through them one by one.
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
        <div className="connector-picker-stack" role="group" aria-label="Available integrations">
          <div className="connector-grid">
            {loadView.addons.map((addon) => {
              const selected = selectedAddons.includes(addon.name);
              const configured = isAddonConfigured(addon.name, status, savedAddons);
              const sub = ADDON_SUBTITLES[addon.name] ?? 'Integration';
              const icon = ADDON_LOGOS[addon.name] ?? DEFAULT_ADDON_LOGO;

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
          <button
            type="button"
            className={
              selectedAddons.includes('custom')
                ? 'connector-tile connector-custom-row selected'
                : 'connector-tile connector-custom-row'
            }
            aria-pressed={selectedAddons.includes('custom')}
            onClick={() => handleToggle('custom')}
          >
            <span className="tile-check" aria-hidden="true">
              {CHECK_ICON}
            </span>
            <span className="connector-tile-icon" aria-hidden="true">
              {ADDON_LOGOS['custom']}
            </span>
            <span className="connector-custom-copy">
              <span className="connector-tile-name">Add your own</span>
              <span className="connector-tile-sub">Custom app or integration</span>
            </span>
          </button>
        </div>
      ) : null}

      <div className="screen-footer">
        <button type="button" className="btn btn-ghost" onClick={() => setStep(5)}>
          ← Back
        </button>
        <div className="footer-right">
          <button
            type="button"
            className={selectedCount === 0 ? 'btn btn-secondary' : 'btn btn-primary'}
            onClick={handlePrimaryAction}
          >
            {primaryActionLabel}
          </button>
        </div>
      </div>
    </section>
  );
}
