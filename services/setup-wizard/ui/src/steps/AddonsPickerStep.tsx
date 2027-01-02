import { Badge, Button, Card, Heading, Icon, IconBadge, Spinner, Text } from '@aerial/ui';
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

const CARD_SHELL_CLASS = 'w-full';

const APPS_HERO_ICON = <Icon name="package" size={18} />;

const CHECK_ICON = <Icon name="check" size={12} />;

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
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          <IconBadge size="md" tone="info" className="mx-auto mb-4 flex" aria-hidden="true">
            {APPS_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-addons-picker-heading" className="mb-3">
            Connect Your Apps
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            Select any apps you want to set up now — you can change this at any time, or ask{' '}
            {assistantName.trim() || 'Aerial'} to set it up for you when we finish. We&apos;ll walk
            through them one by one.
          </Text>
        </div>

        {loadView.kind === 'loading' ? (
          <div
            className="flex items-center justify-center gap-2.5 px-4 py-12"
            role="status"
            aria-live="polite"
            aria-busy="true"
          >
            <Spinner size="sm" />
            <Text size="base" tone="muted">
              Loading available integrations…
            </Text>
          </div>
        ) : null}

        {loadView.kind === 'error' ? (
          <StatusBanner variant="error" message={loadView.message} />
        ) : null}

        {loadView.kind === 'ready' ? (
          <div className="flex flex-col gap-2.5" role="group" aria-label="Available integrations">
            <div className="grid grid-cols-1 gap-2.5 min-[360px]:grid-cols-2 sm:grid-cols-3">
              {loadView.addons.map((addon) => {
                const selected = selectedAddons.includes(addon.name);
                const configured = isAddonConfigured(addon.name, status, savedAddons);
                const sub = ADDON_SUBTITLES[addon.name] ?? 'Integration';
                const icon = ADDON_LOGOS[addon.name] ?? DEFAULT_ADDON_LOGO;

                return (
                  <Card
                    key={addon.name}
                    interactive
                    variant="recessed"
                    selected={selected}
                    className="group touch-manipulation items-center gap-1.5 text-center"
                    render={
                      <button
                        type="button"
                        aria-pressed={selected}
                        onClick={() => handleToggle(addon.name)}
                      />
                    }
                  >
                    <span
                      className={`absolute top-2 right-2 transition-[opacity,transform] ease-out motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none ${
                        selected ? 'scale-100 opacity-100' : 'scale-75 opacity-0'
                      }`}
                      aria-hidden="true"
                    >
                      <IconBadge size="sm" tone="accent">
                        {CHECK_ICON}
                      </IconBadge>
                    </span>
                    <span
                      className="mb-0.5 grid size-11 shrink-0 place-items-center text-accent"
                      aria-hidden="true"
                    >
                      {icon}
                    </span>
                    <Text as="span" weight="semibold" className="min-w-0 break-words">
                      {addon.display_name}
                    </Text>
                    <Text as="span" size="xs" tone="muted" className="min-w-0 break-words">{sub}</Text>
                    {configured ? (
                      <Badge tone="ok" dot>
                        Configured
                      </Badge>
                    ) : null}
                  </Card>
                );
              })}
            </div>
            <Card
              interactive
              variant="recessed"
              selected={customSelected}
              className="group touch-manipulation flex-row items-center justify-start gap-3 text-left"
              render={
                <button
                  type="button"
                  aria-pressed={customSelected}
                  onClick={() => handleToggle('custom')}
                />
              }
            >
              <span
                className={`absolute top-2 right-2 transition-[opacity,transform] ease-out motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none ${
                  customSelected ? 'scale-100 opacity-100' : 'scale-75 opacity-0'
                }`}
                aria-hidden="true"
              >
                <IconBadge size="sm" tone="accent">
                  {CHECK_ICON}
                </IconBadge>
              </span>
              <span
                className="grid size-11 shrink-0 place-items-center text-accent"
                aria-hidden="true"
              >
                {ADDON_LOGOS['custom']}
              </span>
              <span className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">
                  Add your own
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  Custom app or integration
                </Text>
              </span>
            </Card>
          </div>
        ) : null}

        <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
          <Button
            variant="ghost"
            touchTarget
            onClick={() => setStep(5)}
          >
            <Icon name="arrow-left" size={14} />
            Back
          </Button>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant={selectedCount === 0 ? 'secondary' : 'primary'}
              touchTarget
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
