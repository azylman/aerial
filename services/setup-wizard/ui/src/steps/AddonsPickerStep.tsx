import { Badge, Button, Card, cn } from '@aerial/ui';
import { useEffect, useState } from 'react';
import { isRecord, type AddonCatalogEntry, type StatusResponse } from '../api/schemas';
import { ADDON_LOGOS, DEFAULT_ADDON_LOGO } from '../components/AddonIcons';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';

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

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';

const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";

const TILE_BASE_CLASS =
  'group relative flex cursor-pointer appearance-none rounded-2xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] text-ink shadow-[var(--ae-card-highlight)] transition-[border-color,background-color,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:border-accent/55 active:not-disabled:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100';

const TILE_SELECTED_CLASS = 'border-accent bg-accent/12';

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

  const customSelected = selectedAddons.includes('custom');

  return (
    <section aria-labelledby="step-addons-picker-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <div
            className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-info/14 text-info"
            aria-hidden="true"
          >
            {APPS_HERO_ICON}
          </div>
          <h1 id="step-addons-picker-heading" className={HERO_TITLE_CLASS}>
            Connect Your Apps
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            Select any apps you want to set up now — you can change this at any time, or ask{' '}
            {assistantName.trim() || 'Aerial'} to set it up for you when we finish. We&apos;ll walk
            through them one by one.
          </p>
        </div>

        {loadView.kind === 'loading' ? (
          <div
            className="flex items-center justify-center px-4 py-12 text-[0.9375rem] text-ink-muted"
            role="status"
          >
            Loading available integrations...
          </div>
        ) : null}

        {loadView.kind === 'error' ? (
          <StatusBanner variant="error" message={loadView.message} />
        ) : null}

        {loadView.kind === 'ready' ? (
          <div className="flex flex-col gap-2.5" role="group" aria-label="Available integrations">
            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
              {loadView.addons.map((addon) => {
                const selected = selectedAddons.includes(addon.name);
                const configured = isAddonConfigured(addon.name, status, savedAddons);
                const sub = ADDON_SUBTITLES[addon.name] ?? 'Integration';
                const icon = ADDON_LOGOS[addon.name] ?? DEFAULT_ADDON_LOGO;

                return (
                  <button
                    key={addon.name}
                    type="button"
                    className={cn(
                      TILE_BASE_CLASS,
                      'flex-col items-center gap-1.5 px-3 py-4 text-center',
                      selected && TILE_SELECTED_CLASS,
                    )}
                    aria-pressed={selected}
                    onClick={() => handleToggle(addon.name)}
                  >
                    <span
                      className={`absolute top-2 right-2 grid size-5 place-items-center rounded-full bg-accent text-canvas transition-[opacity,transform] duration-150 ease-out motion-reduce:transition-none ${
                        selected ? 'scale-100 opacity-100' : 'scale-80 opacity-0'
                      }`}
                      aria-hidden="true"
                    >
                      {CHECK_ICON}
                    </span>
                    <span
                      className="mb-0.5 grid size-[42px] shrink-0 place-items-center rounded-xl bg-transparent text-accent"
                      aria-hidden="true"
                    >
                      {icon}
                    </span>
                    <span className="text-[0.9rem] font-semibold tracking-[-0.015em]">
                      {addon.display_name}
                    </span>
                    <span className="text-[0.75rem] text-[var(--ae-subtle-ink)]">{sub}</span>
                    {configured ? (
                      <Badge
                        tone="ok"
                        size="sm"
                        className="gap-[5px] border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-ok before:size-1.5 before:shrink-0 before:rounded-full before:bg-ok before:content-['']"
                      >
                        Configured
                      </Badge>
                    ) : null}
                  </button>
                );
              })}
            </div>
            <button
              type="button"
              className={cn(
                TILE_BASE_CLASS,
                'flex-row justify-start gap-3 px-4 py-3 text-left',
                customSelected && TILE_SELECTED_CLASS,
              )}
              aria-pressed={customSelected}
              onClick={() => handleToggle('custom')}
            >
              <span
                className={`absolute top-2 right-2 grid size-5 place-items-center rounded-full bg-accent text-canvas transition-[opacity,transform] duration-150 ease-out motion-reduce:transition-none ${
                  customSelected ? 'scale-100 opacity-100' : 'scale-80 opacity-0'
                }`}
                aria-hidden="true"
              >
                {CHECK_ICON}
              </span>
              <span
                className="grid size-[42px] shrink-0 place-items-center rounded-xl bg-transparent text-accent"
                aria-hidden="true"
              >
                {ADDON_LOGOS['custom']}
              </span>
              <span className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.9rem] font-semibold tracking-[-0.015em]">
                  Add your own
                </span>
                <span className="text-[0.75rem] text-[var(--ae-subtle-ink)]">
                  Custom app or integration
                </span>
              </span>
            </button>
          </div>
        ) : null}

        <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
          <Button
            variant="ghost"
            className="h-auto rounded-full px-5 py-2.5 text-[0.9rem] font-semibold text-ink-muted hover:border-[var(--ae-hairline)] hover:bg-transparent hover:text-ink"
            onClick={() => setStep(5)}
          >
            ← Back
          </Button>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant={selectedCount === 0 ? 'secondary' : 'primary'}
              className={
                selectedCount === 0
                  ? 'h-auto rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-5 py-2.5 text-[0.9rem] font-semibold text-ink hover:border-accent/60'
                  : 'h-auto rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-94 hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]'
              }
              onClick={handlePrimaryAction}
            >
              {primaryActionLabel}
            </Button>
          </div>
        </div>
      </Card>
    </section>
  );
}
