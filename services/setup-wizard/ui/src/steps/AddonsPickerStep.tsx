import { useEffect, useState } from 'react';
import { isRecord, type AddonCatalogEntry, type StatusResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import './addon-ready-steps.css';

type AddonsLoadView =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; addons: AddonCatalogEntry[] };

const ADDON_DESCRIPTIONS: Readonly<Record<string, string>> = {
  google: 'Connect Gmail and Google Calendar for inbox triage and scheduling.',
  bluesky: 'Manage one or more Bluesky accounts with optional approval gates.',
  x: 'Connect X (Twitter) accounts via OAuth with mention watches.',
  homeassistant: 'Control lights, sensors, and smart home automations.',
  cloudflare: 'Inspect DNS, tunnels, and Workers via Cloudflare MCP.',
};

const CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path d="M2.5 7.2L5.5 10.2L11.5 3.8" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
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
    <section className="wizard-card" aria-labelledby="step-addons-picker-heading">
      <div>
        <h1 id="step-addons-picker-heading" className="wizard-heading">
          Add-ons
        </h1>
        <p className="wizard-subtitle">
          Select any integrations you want to configure now. You can always return later to add or update them.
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
        <div className="addon-grid" role="group" aria-label="Available integrations">
          {loadView.addons.map((addon) => {
            const selected = selectedAddons.includes(addon.name);
            const configured = isAddonConfigured(addon.name, status);
            const desc = ADDON_DESCRIPTIONS[addon.name] ?? `Connect ${addon.display_name} to your assistant.`;

            return (
              <button
                key={addon.name}
                type="button"
                className="addon-card"
                aria-pressed={selected}
                onClick={() => handleToggle(addon.name)}
              >
                <div className="addon-card-header">
                  <span className="addon-card-title">{addon.display_name}</span>
                  <div className="addon-badges">
                    {configured ? (
                      <span className="addon-badge" data-state="configured">
                        {CHECK_ICON}
                        Configured
                      </span>
                    ) : null}
                    {selected ? (
                      <span className="addon-badge" data-state="selected">
                        Selected
                      </span>
                    ) : null}
                  </div>
                </div>
                <p className="addon-card-desc">{desc}</p>
              </button>
            );
          })}
        </div>
      ) : null}

      <div className="step-footer">
        <button type="button" className="btn-secondary" onClick={() => setStep(4)}>
          Back
        </button>
        <div className="btn-row">
          <button type="button" className="btn-secondary" onClick={() => setStep(7)}>
            Skip to Finish
          </button>
          <button
            type="button"
            className="btn-primary"
            disabled={selectedAddons.length === 0}
            onClick={() => setStep(6)}
          >
            Configure Selected →
          </button>
        </div>
      </div>
    </section>
  );
}
