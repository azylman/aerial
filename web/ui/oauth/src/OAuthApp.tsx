import { type FormEvent, type ReactNode, useEffect, useState } from 'react';
import { Badge } from '../../src/components/Badge/Badge';
import { Banner } from '../../src/components/Banner/Banner';
import { BrandMark } from '../../src/components/BrandMark/BrandMark';
import { Button } from '../../src/components/Button/Button';
import { Card } from '../../src/components/Card/Card';
import { IconBadge } from '../../src/components/IconBadge/IconBadge';
import { ThemeToggle } from '../../src/components/ThemeToggle/ThemeToggle';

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

function ProviderMark({ providerKey, label }: { providerKey: string; label: string }): ReactNode {
  switch (providerKey) {
    case 'x':
    case 'twitter':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z" />
        </svg>
      );
    case 'google':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M21.35 11.1h-9.18v2.98h5.27c-.23 1.38-1.56 4.05-5.27 4.05-3.17 0-5.76-2.63-5.76-5.88s2.59-5.88 5.76-5.88c1.81 0 3.02.77 3.71 1.43l2.53-2.44C16.79 3.85 14.69 3 12.17 3 7.21 3 3.2 7.03 3.2 12.25s4.01 9.25 8.97 9.25c5.18 0 8.62-3.64 8.62-8.77 0-.59-.07-1.04-.14-1.63z" />
        </svg>
      );
    case 'github':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2z" />
        </svg>
      );
    case 'discord':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M20.317 4.37a19.79 19.79 0 0 0-4.885-1.515.074.074 0 0 0-.079.037c-.21.375-.444.864-.608 1.25a18.27 18.27 0 0 0-5.487 0 12.64 12.64 0 0 0-.617-1.25.077.077 0 0 0-.079-.037A19.74 19.74 0 0 0 3.677 4.37a.07.07 0 0 0-.032.027C.533 9.046-.32 13.58.099 18.057a.082.082 0 0 0 .031.057 19.9 19.9 0 0 0 5.993 3.03.078.078 0 0 0 .084-.028c.462-.63.874-1.295 1.226-1.994a.076.076 0 0 0-.041-.106 13.1 13.1 0 0 1-1.872-.892.077.077 0 0 1-.008-.128c.126-.094.252-.192.372-.292a.074.074 0 0 1 .077-.01c3.928 1.793 8.18 1.793 12.062 0a.074.074 0 0 1 .078.01c.12.098.246.198.373.292a.077.077 0 0 1-.006.127 12.3 12.3 0 0 1-1.873.892.077.077 0 0 0-.041.107c.36.698.772 1.362 1.225 1.993a.076.076 0 0 0 .084.028 19.84 19.84 0 0 0 6.002-3.03.077.077 0 0 0 .032-.054c.5-5.177-.838-9.674-3.549-13.66a.061.061 0 0 0-.031-.028zM8.02 15.33c-1.183 0-2.157-1.085-2.157-2.419 0-1.333.956-2.419 2.157-2.419 1.21 0 2.176 1.096 2.157 2.42 0 1.333-.956 2.418-2.157 2.418zm7.975 0c-1.183 0-2.157-1.085-2.157-2.419 0-1.333.955-2.419 2.157-2.419 1.21 0 2.176 1.096 2.157 2.42 0 1.333-.946 2.418-2.157 2.418z" />
        </svg>
      );
    case 'bsky':
    case 'bluesky':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M5.202 3.857C7.954 5.922 10.913 10.11 12 12.357c1.087-2.247 4.046-6.435 6.798-8.5 1.986-1.491 5.202-2.644 5.202 1.024 0 .732-.42 6.153-.666 7.033-.856 3.061-3.978 3.842-6.754 3.37 4.854.826 6.089 3.562 3.422 6.299-5.065 5.196-7.28-1.304-7.847-2.97-.104-.305-.152-.448-.155-.327-.003-.121-.051.022-.155.327-.567 1.666-2.782 8.166-7.847 2.97-2.667-2.737-1.432-5.473 3.422-6.299-2.776.472-5.898-.309-6.754-3.37C.42 11.034 0 5.613 0 4.881 0 1.213 3.216 2.366 5.202 3.857z" />
        </svg>
      );
    case 'openai':
      return (
        <svg
          className="size-5"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <circle cx="12" cy="12" r="4" />
          <path d="M12 2a5 5 0 0 1 4.33 7.5" />
          <path d="M20.66 7a5 5 0 0 1-4.33 7.5" />
          <path d="M20.66 17a5 5 0 0 1-8.66 0" />
          <path d="M12 22a5 5 0 0 1-4.33-7.5" />
          <path d="M3.34 17a5 5 0 0 1 4.33-7.5" />
          <path d="M3.34 7a5 5 0 0 1 8.66 0" />
        </svg>
      );
    case 'anthropic':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M14.3 4h2.9l5.3 16h-3l-1.1-3.5h-4.6L12.7 20H9.8L14.3 4zm.3 10h3.1l-1.5-5.1L14.6 14zM6.8 4h2.9L15 20h-2.9L8.2 8.1 4.4 20H1.5L6.8 4z" />
        </svg>
      );
    case 'stripe':
      return (
        <svg className="size-5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M13.98 10.64c0-.88.72-1.22 1.91-1.22 1.71 0 3.87.52 5.58 1.44V5.58A14.8 14.8 0 0 0 15.89 4.5C11.33 4.5 8.3 6.88 8.3 10.86c0 6.2 8.54 5.21 8.54 7.88 0 1.04-.91 1.38-2.18 1.38-1.88 0-4.29-.78-6.2-1.82v5.35c2.11.91 4.24 1.3 6.2 1.3 4.67 0 7.88-2.31 7.88-6.34-.02-6.69-8.56-5.51-8.56-7.97z" />
        </svg>
      );
    default:
      return (
        <span className="font-sans text-sm font-bold text-ink" aria-hidden="true">
          {getProviderInitial(label)}
        </span>
      );
  }
}

function ScopeIcon({ iconKey }: { iconKey: string }): ReactNode {
  const cls = 'size-4 shrink-0 text-accent';
  switch (iconKey) {
    case 'refresh':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
          <path d="M3 3v5h5" />
          <path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16" />
          <path d="M16 16h5v5" />
        </svg>
      );
    case 'mail':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <rect width="20" height="16" x="2" y="4" rx="2" />
          <path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" />
        </svg>
      );
    case 'message':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
        </svg>
      );
    case 'calendar':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <rect width="18" height="18" x="3" y="4" rx="2" />
          <line x1="16" x2="16" y1="2" y2="6" />
          <line x1="8" x2="8" y1="2" y2="6" />
          <line x1="3" x2="21" y1="10" y2="10" />
        </svg>
      );
    case 'folder':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
        </svg>
      );
    case 'user':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2" />
          <circle cx="12" cy="7" r="4" />
        </svg>
      );
    case 'check':
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M20 6 9 17l-5-5" />
        </svg>
      );
    default:
      return (
        <svg
          className={cls}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10" />
        </svg>
      );
  }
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
        <Card className="gap-5 rounded-3xl p-7 shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)]">
          <section className="flex flex-col items-center gap-3 text-center">
            {state.variant === 'start' ? (
              <div className="mb-1 inline-flex items-center justify-center gap-2.5" aria-hidden="true">
                <IconBadge tone="neutral" size="lg" className="rounded-2xl shadow-[var(--ae-glass-highlight)]">
                  <BrandMark variant="flat" size="sm" />
                </IconBadge>
                <svg
                  className="size-4 text-ink-muted opacity-75"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.75"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="m8 7-5 5 5 5" />
                  <path d="m16 7 5 5-5 5" />
                  <path d="M3 12h18" />
                </svg>
                <IconBadge tone="neutral" size="lg" className="rounded-2xl text-ink shadow-[var(--ae-glass-highlight)]">
                  <ProviderMark providerKey={state.providerKey} label={state.providerLabel} />
                </IconBadge>
              </div>
            ) : state.variant === 'success' ? (
              <IconBadge tone="ok" size="lg" className="mb-1 size-14 rounded-2xl">
                <svg
                  className="size-6"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.75"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <path d="M20 6 9 17l-5-5" />
                </svg>
              </IconBadge>
            ) : (
              <IconBadge tone="danger" size="lg" className="mb-1 size-14 rounded-2xl">
                <svg
                  className="size-6"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.75"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <circle cx="12" cy="12" r="10" />
                  <line x1="12" x2="12" y1="8" y2="12" />
                  <line x1="12" x2="12.01" y1="16" y2="16" />
                </svg>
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

            <h1 className="text-[1.4rem] leading-tight font-semibold tracking-tight text-ink">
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
            <section
              aria-label="Permissions requested"
              className="flex flex-col gap-2 rounded-2xl border border-border bg-surface-elevated/70 p-4 text-left"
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
                <details className="group pt-1">
                  <summary className="cursor-pointer list-none rounded px-1 py-0.5 text-xs font-medium text-ink-muted hover:text-ink focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none">
                    Technical details
                  </summary>
                  <ul className="mt-2 flex flex-wrap gap-1.5 border-t border-border pt-2">
                    {state.rawScopes.map((scope) => (
                      <li
                        key={scope}
                        className="font-mono text-xs text-ink-muted [overflow-wrap:anywhere]"
                      >
                        {scope}
                      </li>
                    ))}
                  </ul>
                </details>
              ) : null}
            </section>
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
