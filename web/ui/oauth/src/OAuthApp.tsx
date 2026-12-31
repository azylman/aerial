import { type FormEvent, type ReactNode, useEffect, useState } from 'react';
import { Badge } from '../../src/components/Badge/Badge';
import { Banner } from '../../src/components/Banner/Banner';
import { BrandMark } from '../../src/components/BrandMark/BrandMark';
import { Button } from '../../src/components/Button/Button';
import { Card } from '../../src/components/Card/Card';
import { InlineCode } from '../../src/components/CodeBlock/CodeBlock';
import { Collapsible } from '../../src/components/Collapsible/Collapsible';
import { Icon, type IconName, MaskIcon } from '../../src/components/Icon/Icon';
import { IconBadge } from '../../src/components/IconBadge/IconBadge';
import { ThemeToggle } from '../../src/components/ThemeToggle/ThemeToggle';
import anthropicLogo from './assets/anthropic.svg';
import blueskyLogo from './assets/bluesky.svg';
import discordLogo from './assets/discord.svg';
import githubLogo from './assets/github.svg';
import googleLogo from './assets/google.svg';
import openaiLogo from './assets/openai.svg';
import stripeLogo from './assets/stripe.svg';
import xLogo from './assets/x.svg';

export type OAuthVariant = 'start' | 'success' | 'error';

export interface OAuthScopeRow {
  readonly label: string;
  readonly iconKey: string;
}

export interface OAuthPageState {
  readonly variant: OAuthVariant;
  readonly heading: string;
  readonly message: string;
  readonly providerKey: string;
  readonly providerLabel: string;
  readonly account: string;
  readonly actionPath: string;
  readonly buttonLabel: string;
  readonly scopeRows: readonly OAuthScopeRow[];
  readonly rawScopes: readonly string[];
  readonly popupMode: boolean;
  readonly returnUrl: string;
  readonly returnLabel: string;
  readonly tryAgainUrl: string;
  readonly scrubQuery: boolean;
}

const DISCORD_CHANNEL_RE = /^discord:\/\/discord\.com\/channels\/\d{17,20}\/\d{17,20}$/;

const FALLBACK_ERROR_STATE: OAuthPageState = {
  variant: 'error',
  heading: 'Authorization Failed',
  message: 'Something went wrong while loading this authorization screen. Please try again.',
  providerKey: '',
  providerLabel: 'Account',
  account: '',
  actionPath: '',
  buttonLabel: '',
  scopeRows: [],
  rawScopes: [],
  popupMode: false,
  returnUrl: '',
  returnLabel: '',
  tryAgainUrl: '',
  scrubQuery: true,
};

function asString(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback;
}

function asBoolean(value: unknown): boolean {
  return value === true;
}

function hasControlOrWhitespace(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 32 || code === 127 || value[i] === '\\') {
      return true;
    }
  }
  return false;
}

export function sanitizeRelativeUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed || !trimmed.startsWith('/') || trimmed.startsWith('//')) {
    return '';
  }
  if (/[\r\n\\]/.test(trimmed)) {
    return '';
  }
  return trimmed;
}

export function sanitizeReturnUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed || hasControlOrWhitespace(trimmed)) {
    return '';
  }
  if (trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    return trimmed;
  }
  if (trimmed.startsWith('./') || trimmed.startsWith('../')) {
    if (!/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed)) {
      return trimmed;
    }
  }
  if (trimmed === 'discord://' || DISCORD_CHANNEL_RE.test(trimmed)) {
    return trimmed;
  }
  return '';
}

function parseScopeRows(value: unknown): OAuthScopeRow[] {
  if (!Array.isArray(value)) return [];
  const rows: OAuthScopeRow[] = [];
  for (const item of value) {
    if (typeof item !== 'object' || item === null) continue;
    const record = item as Record<string, unknown>;
    const label = asString(record.label).trim();
    if (!label) continue;
    rows.push({
      label,
      iconKey: asString(record.icon_key, 'shield').trim() || 'shield',
    });
  }
  return rows;
}

function parseRawScopes(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value
    .filter((item): item is string => typeof item === 'string')
    .map((item) => item.trim())
    .filter((item) => item.length > 0);
}

export function parseOAuthState(raw: string | null | undefined): OAuthPageState {
  if (!raw || !raw.trim()) {
    return FALLBACK_ERROR_STATE;
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return FALLBACK_ERROR_STATE;
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    return FALLBACK_ERROR_STATE;
  }
  const obj = parsed as Record<string, unknown>;
  const rawVariant = asString(obj.variant);
  const variant: OAuthVariant =
    rawVariant === 'start' || rawVariant === 'success' || rawVariant === 'error'
      ? rawVariant
      : 'error';
  const providerLabel = asString(obj.provider_label).trim() || 'Account';
  const defaultHeading =
    variant === 'start'
      ? `Connect ${providerLabel}`
      : variant === 'success'
        ? `${providerLabel} Connected`
        : 'Authorization Failed';
  const defaultMessage =
    variant === 'start'
      ? `Authorize Aerial to connect your ${providerLabel} account.`
      : variant === 'success'
        ? "Authorization complete. You're all set."
        : 'Something went wrong while completing authorization. Please try again.';
  const returnUrl = sanitizeReturnUrl(asString(obj.return_url));
  const rawReturnLabel = asString(obj.return_label).trim();
  const returnLabel =
    returnUrl && !rawReturnLabel
      ? returnUrl.startsWith('discord://')
        ? 'Return to Discord'
        : 'Return to Aerial'
      : rawReturnLabel;

  return {
    variant,
    heading: asString(obj.heading).trim() || defaultHeading,
    message: asString(obj.message).trim() || defaultMessage,
    providerKey: asString(obj.provider_key).trim().toLowerCase(),
    providerLabel,
    account: asString(obj.account).trim(),
    actionPath: sanitizeRelativeUrl(asString(obj.action_path)),
    buttonLabel: asString(obj.button_label).trim() || `Continue with ${providerLabel}`,
    scopeRows: parseScopeRows(obj.scope_rows),
    rawScopes: parseRawScopes(obj.raw_scopes),
    popupMode: asBoolean(obj.popup_mode),
    returnUrl,
    returnLabel,
    tryAgainUrl: sanitizeRelativeUrl(asString(obj.try_again_url)),
    scrubQuery: asBoolean(obj.scrub_query),
  };
}

function getProviderInitial(label: string): string {
  for (const ch of label.trim()) {
    if (/[a-zA-Z0-9]/.test(ch)) {
      return ch.toUpperCase();
    }
  }
  return 'A';
}

const PROVIDER_LOGOS: Readonly<Record<string, { readonly src: string; readonly monochrome: boolean }>> = {
  x: { src: xLogo, monochrome: true },
  twitter: { src: xLogo, monochrome: true },
  google: { src: googleLogo, monochrome: false },
  github: { src: githubLogo, monochrome: true },
  discord: { src: discordLogo, monochrome: false },
  bsky: { src: blueskyLogo, monochrome: false },
  bluesky: { src: blueskyLogo, monochrome: false },
  openai: { src: openaiLogo, monochrome: true },
  anthropic: { src: anthropicLogo, monochrome: true },
  stripe: { src: stripeLogo, monochrome: false },
};

function ProviderMark({ providerKey, label }: { providerKey: string; label: string }): ReactNode {
  const logo = PROVIDER_LOGOS[providerKey];
  if (logo) {
    if (logo.monochrome) {
      return <MaskIcon src={logo.src} size={20} />;
    }
    return <img src={logo.src} alt="" className="size-5" aria-hidden="true" />;
  }
  return (
    <span className="font-sans text-sm font-bold text-ink" aria-hidden="true">
      {getProviderInitial(label)}
    </span>
  );
}

const SCOPE_ICON_NAMES: Readonly<Record<string, IconName>> = {
  refresh: 'refresh',
  mail: 'mail',
  message: 'chat',
  calendar: 'calendar',
  folder: 'folder',
  user: 'user',
  check: 'check',
};

function ScopeIcon({ iconKey }: { iconKey: string }): ReactNode {
  const name = SCOPE_ICON_NAMES[iconKey] ?? 'shield';
  return (
    <span className="inline-flex shrink-0 text-accent">
      <Icon name={name} size={16} strokeWidth={1.75} />
    </span>
  );
}

export interface OAuthAppProps {
  readonly state: OAuthPageState;
}

export function OAuthApp({ state }: OAuthAppProps) {
  const [submitting, setSubmitting] = useState(false);
  const [closeHint, setCloseHint] = useState(() =>
    state.popupMode ? 'Closing this window automatically...' : 'You can safely close this tab now.',
  );

  useEffect(() => {
    if (!state.scrubQuery || !window.location.search) return;
    try {
      window.history.replaceState(null, '', window.location.pathname);
    } catch {
      // Ignore restricted history contexts.
    }
  }, [state.scrubQuery]);

  useEffect(() => {
    if (state.variant !== 'success') return;
    const isPopup = state.popupMode || Boolean(window.opener);
    if (!isPopup) return;

    try {
      if (typeof BroadcastChannel === 'function') {
        const channel = new BroadcastChannel('aerial-oauth');
        channel.postMessage({
          type: 'oauth-complete',
          provider: state.providerKey,
          account: state.account,
        });
        channel.close();
      }
    } catch {
      // BroadcastChannel may be unavailable in restricted contexts.
    }

    const timer = window.setTimeout(() => {
      window.close();
      setCloseHint('You can safely close this tab now.');
    }, 1200);

    return () => {
      window.clearTimeout(timer);
    };
  }, [state.account, state.popupMode, state.providerKey, state.variant]);

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    if (submitting) {
      event.preventDefault();
      return;
    }
    setSubmitting(true);
  };

  return (
    <div className="relative flex min-h-dvh w-full items-center justify-center bg-canvas px-[max(1rem,env(safe-area-inset-left))] py-[max(1.5rem,env(safe-area-inset-top))] font-sans text-ink antialiased ae-ambient-backdrop">
      <ThemeToggle
        variant="icon"
        size="md"
        aria-label="Toggle color theme"
        className="fixed top-[max(1rem,env(safe-area-inset-top))] right-[max(1rem,env(safe-area-inset-right))] z-10"
      />

      <main className="w-full max-w-[420px]">
        <Card padding="lg">
          <section className="flex flex-col items-center gap-3 text-center">
            {state.variant === 'start' ? (
              <div className="mb-1 inline-flex items-center justify-center gap-2.5" aria-hidden="true">
                <IconBadge tone="neutral" size="lg">
                  <BrandMark variant="flat" size="sm" />
                </IconBadge>
                <span className="inline-flex text-ink-muted opacity-75">
                  <Icon name="arrow-left-right" size={16} strokeWidth={1.75} />
                </span>
                <IconBadge tone="neutral" size="lg">
                  <span className="inline-flex text-ink">
                    <ProviderMark providerKey={state.providerKey} label={state.providerLabel} />
                  </span>
                </IconBadge>
              </div>
            ) : state.variant === 'success' ? (
              <IconBadge tone="ok" size="lg" className="mb-1">
                <Icon name="check" size={24} strokeWidth={1.75} />
              </IconBadge>
            ) : (
              <IconBadge tone="danger" size="lg" className="mb-1">
                <Icon name="alert" size={24} strokeWidth={1.75} />
              </IconBadge>
            )}

            <div className="flex flex-wrap items-center justify-center gap-2">
              <Badge tone="accent" size="sm">
                {state.providerLabel}
              </Badge>
              {state.account ? (
                <Badge tone="neutral" size="sm">
                  {state.account}
                </Badge>
              ) : null}
            </div>

            <h1 className="text-xl leading-tight font-semibold tracking-tight text-ink">
              {state.heading}
            </h1>

            {state.variant === 'start' ? (
              <p className="max-w-[34ch] text-sm text-ink-muted [overflow-wrap:anywhere]">
                {state.message}
              </p>
            ) : state.variant === 'success' ? (
              <Banner tone="ok" size="sm" className="text-left">
                <span className="[overflow-wrap:anywhere]">{state.message}</span>
              </Banner>
            ) : (
              <Banner tone="danger" size="sm" className="text-left">
                <span className="[overflow-wrap:anywhere]">{state.message}</span>
              </Banner>
            )}
          </section>

          {state.variant === 'start' && state.scopeRows.length > 0 ? (
            <Card
              variant="inset"
              padding="sm"
              render={<section aria-label="Permissions requested" />}
              className="gap-2 text-left"
            >
              <span className="text-xs font-semibold text-ink-muted">Aerial will be able to</span>
              <ul className="divide-y divide-border">
                {state.scopeRows.map((row) => (
                  <li key={row.label} className="flex items-center gap-2.5 py-2 text-sm text-ink">
                    <ScopeIcon iconKey={row.iconKey} />
                    <span>{row.label}</span>
                  </li>
                ))}
              </ul>
              {state.rawScopes.length > 0 ? (
                <div className="pt-1">
                  <Collapsible.Root>
                    <Collapsible.Trigger className="group">
                      <span>Technical details</span>
                      <span className="inline-flex text-ink-muted transition-transform duration-150 group-data-[panel-open]:rotate-180 motion-reduce:transition-none">
                        <Icon name="chevron-down" size={14} />
                      </span>
                    </Collapsible.Trigger>
                    <Collapsible.Panel keepMounted>
                      <ul className="mt-2 flex flex-wrap gap-1.5 border-t border-border pt-2">
                        {state.rawScopes.map((scope) => (
                          <li key={scope} className="[overflow-wrap:anywhere]">
                            <InlineCode variant="plain">{scope}</InlineCode>
                          </li>
                        ))}
                      </ul>
                    </Collapsible.Panel>
                  </Collapsible.Root>
                </div>
              ) : null}
            </Card>
          ) : null}

          <div className="flex w-full flex-col gap-2.5">
            {state.variant === 'start' ? (
              <form
                method="POST"
                action={state.actionPath || undefined}
                onSubmit={handleSubmit}
              >
                <Button
                  type="submit"
                  variant="primary"
                  size="touch"
                  loading={submitting}
                  className="w-full"
                >
                  {submitting ? 'Redirecting...' : state.buttonLabel}
                </Button>
              </form>
            ) : state.variant === 'success' ? (
              <>
                {state.returnUrl ? (
                  <Button
                    nativeButton={false}
                    render={<a href={state.returnUrl} />}
                    variant="primary"
                    size="touch"
                    className="w-full"
                  >
                    {state.returnLabel}
                  </Button>
                ) : null}
                <p className="text-center text-xs text-ink-muted">{closeHint}</p>
              </>
            ) : (
              <>
                {state.tryAgainUrl ? (
                  <Button
                    nativeButton={false}
                    render={<a href={state.tryAgainUrl} />}
                    variant="primary"
                    size="touch"
                    className="w-full"
                  >
                    Try Again
                  </Button>
                ) : null}
                <p className="text-center text-xs text-ink-muted">
                  You can close this tab or retry from Aerial.
                </p>
              </>
            )}
          </div>
        </Card>
      </main>
    </div>
  );
}
