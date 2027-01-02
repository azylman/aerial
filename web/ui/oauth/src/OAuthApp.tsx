import { type FormEvent, type ReactNode, useEffect, useState } from 'react';
import { Badge } from '../../src/components/Badge/Badge';
import { Banner } from '../../src/components/Banner/Banner';
import { BrandMark } from '../../src/components/BrandMark/BrandMark';
import { Button } from '../../src/components/Button/Button';
import { Card } from '../../src/components/Card/Card';
import { InlineCode } from '../../src/components/CodeBlock/CodeBlock';
import { Accordion } from '../../src/components/Accordion/Accordion';
import { Heading } from '../../src/components/Heading/Heading';
import { Icon, type IconName, MaskIcon } from '../../src/components/Icon/Icon';
import { IconBadge } from '../../src/components/IconBadge/IconBadge';
import { Text } from '../../src/components/Text/Text';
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
    <Text as="span" size="sm" weight="bold" aria-hidden="true">
      {getProviderInitial(label)}
    </Text>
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
      <Icon name={name} size={16} />
    </span>
  );
}

export interface OAuthAppProps {
  readonly state: OAuthPageState;
}

export function OAuthApp({ state }: OAuthAppProps) {
  const [submitting, setSubmitting] = useState(false);
  const [closeHint, setCloseHint] = useState(() =>
    state.popupMode ? 'Closing this window automatically…' : 'You can safely close this tab now.',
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
    <div className="flex min-h-dvh w-full flex-col bg-canvas font-sans text-ink antialiased ae-ambient-backdrop">
      <div className="flex w-full shrink-0 justify-end safe-px-4 safe-pt">
        <div className="py-3">
          <ThemeToggle aria-label="Toggle color theme" />
        </div>
      </div>

      <main className="flex w-full min-w-0 flex-1 items-center justify-center safe-px-4 safe-py-6">
        <div className="w-full min-w-0 max-w-md">
          <Card>
          <section className="flex flex-col items-center gap-3 text-center">
            {state.variant === 'start' ? (
              <div className="mb-1 inline-flex items-center justify-center gap-2.5" aria-hidden="true">
                <IconBadge tone="neutral" size="md">
                  <BrandMark variant="monochrome" size="sm" />
                </IconBadge>
                <span className="inline-flex text-ink-muted">
                  <Icon name="arrow-left-right" size={16} />
                </span>
                <IconBadge tone="neutral" size="md">
                  <span className="inline-flex text-ink">
                    <ProviderMark providerKey={state.providerKey} label={state.providerLabel} />
                  </span>
                </IconBadge>
              </div>
            ) : state.variant === 'success' ? (
              <IconBadge tone="ok" size="md" className="mb-1">
                <Icon name="check" size={24} />
              </IconBadge>
            ) : (
              <IconBadge tone="danger" size="md" className="mb-1">
                <Icon name="alert" size={24} />
              </IconBadge>
            )}

            <div className="flex min-w-0 max-w-full flex-wrap items-center justify-center gap-2">
              <Badge tone="accent" className="shrink-0">
                {state.providerLabel}
              </Badge>
              {state.account ? (
                <Badge tone="neutral" title={state.account} className="max-w-full">
                  <span className="min-w-0 truncate">{state.account}</span>
                </Badge>
              ) : null}
            </div>

            <div className="min-w-0 max-w-full [overflow-wrap:anywhere]">
              <Heading level={1} size="xl">
                {state.heading}
              </Heading>
            </div>

            {state.variant === 'start' ? (
              <div className="min-w-0 max-w-[34ch] [overflow-wrap:anywhere]">
                <Text size="sm" tone="muted">
                  {state.message}
                </Text>
              </div>
            ) : state.variant === 'success' ? (
              <Banner tone="ok" className="text-left">
                <span className="[overflow-wrap:anywhere]">{state.message}</span>
              </Banner>
            ) : (
              <Banner tone="danger" className="text-left">
                <span className="[overflow-wrap:anywhere]">{state.message}</span>
              </Banner>
            )}
          </section>

          {state.variant === 'start' && state.scopeRows.length > 0 ? (
            <Card
              variant="recessed"
              render={<section aria-label="Permissions requested" />}
              className="gap-2 text-left"
            >
              <Text as="span" size="xs" weight="semibold" tone="muted">
                Aerial will be able to
              </Text>
              <ul className="divide-y divide-border">
                {state.scopeRows.map((row) => (
                  <li key={row.label} className="flex min-w-0 items-center gap-2.5 py-2">
                    <ScopeIcon iconKey={row.iconKey} />
                    <span className="min-w-0 [overflow-wrap:anywhere]">
                      <Text as="span" size="sm">
                        {row.label}
                      </Text>
                    </span>
                  </li>
                ))}
              </ul>
              {state.rawScopes.length > 0 ? (
                <div className="pt-1">
                  <Accordion.Root>
                    <Accordion.Item value="technical-details">
                      <Accordion.Header>
                        <Accordion.Trigger>Technical details</Accordion.Trigger>
                      </Accordion.Header>
                      <Accordion.Panel keepMounted>
                        <ul className="flex flex-wrap gap-1.5 border-t border-border pt-2">
                          {state.rawScopes.map((scope) => (
                            <li key={scope} className="min-w-0 [overflow-wrap:anywhere]">
                              <InlineCode>{scope}</InlineCode>
                            </li>
                          ))}
                        </ul>
                      </Accordion.Panel>
                    </Accordion.Item>
                  </Accordion.Root>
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
                  size="md"
                  touchTarget
                  loading={submitting}
                  className="w-full"
                >
                  {submitting ? 'Redirecting…' : state.buttonLabel}
                </Button>
              </form>
            ) : state.variant === 'success' ? (
              <>
                {state.returnUrl ? (
                  <Button
                    nativeButton={false}
                    render={<a href={state.returnUrl} />}
                    variant="primary"
                    size="md"
                    touchTarget
                    className="w-full"
                  >
                    {state.returnLabel}
                  </Button>
                ) : null}
                <Text size="xs" tone="muted" align="center" aria-live="polite">
                  {closeHint}
                </Text>
              </>
            ) : (
              <>
                {state.tryAgainUrl ? (
                  <Button
                    nativeButton={false}
                    render={<a href={state.tryAgainUrl} />}
                    variant="primary"
                    size="md"
                    touchTarget
                    className="w-full"
                  >
                    Try Again
                  </Button>
                ) : null}
                <Text size="xs" tone="muted" align="center">
                  You can close this tab or retry from Aerial.
                </Text>
              </>
            )}
          </div>
          </Card>
        </div>
      </main>
    </div>
  );
}
