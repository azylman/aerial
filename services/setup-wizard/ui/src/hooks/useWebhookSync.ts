import { useCallback, useEffect, useRef, useState } from 'react';
import type { SetupApiClient } from '../api/client';
import type { WebhookSyncStatusResponse } from '../api/schemas';
import { useWizardStore } from '../store/wizardStore';

export type WebhookSyncViewState =
  | { kind: 'idle' }
  | { kind: 'waiting_for_funnel'; funnelReady: boolean; funnelStage?: string; funnelStageMessage?: string }
  | { kind: 'synced'; webhookUrl: string; funnelFqdn?: string; synapseSyncPending: boolean }
  | { kind: 'needs_events'; webhookUrl?: string; settingsUrl?: string; synapseSyncPending: boolean }
  | { kind: 'github_app_not_configured'; funnelReady: boolean; funnelFqdn?: string }
  | { kind: 'funnel_error'; code?: string; message: string; enableUrl?: string }
  | { kind: 'timed_out' }
  | { kind: 'error'; message: string };

const FAST_POLL_MS = 4_000;
const SLOW_POLL_MS = 10_000;
const FAST_PHASE_MS = 60_000;
const MAX_WAIT_MS = 180_000;

function isAbortError(err: unknown): boolean {
  return (err instanceof DOMException || err instanceof Error) && err.name === 'AbortError';
}

export function mapWebhookResponseToState(res: WebhookSyncStatusResponse): WebhookSyncViewState {
  if (res.status === 'wired') {
    if (!res.github_events_configured) {
      const out: WebhookSyncViewState = {
        kind: 'needs_events',
        synapseSyncPending: Boolean(res.synapse_sync_pending),
      };
      if (res.webhook_url !== undefined) out.webhookUrl = res.webhook_url;
      if (res.github_app_settings_url !== undefined) out.settingsUrl = res.github_app_settings_url;
      return out;
    }
    const webhookUrl =
      res.webhook_url ?? (res.funnel_fqdn ? `https://${res.funnel_fqdn}/webhooks/github` : '');
    const out: WebhookSyncViewState = {
      kind: 'synced',
      webhookUrl,
      synapseSyncPending: Boolean(res.synapse_sync_pending),
    };
    if (res.funnel_fqdn !== undefined) out.funnelFqdn = res.funnel_fqdn;
    return out;
  }

  if (res.status === 'github_app_not_configured') {
    const out: WebhookSyncViewState = {
      kind: 'github_app_not_configured',
      funnelReady: res.funnel_ready,
    };
    if (res.funnel_fqdn !== undefined) out.funnelFqdn = res.funnel_fqdn;
    return out;
  }

  if (res.status === 'funnel_error') {
    const out: WebhookSyncViewState = {
      kind: 'funnel_error',
      message: res.funnel_error ?? 'Tailscale Funnel failed to start.',
    };
    if (res.funnel_error_code !== undefined) out.code = res.funnel_error_code;
    if (res.funnel_enable_url !== undefined) out.enableUrl = res.funnel_enable_url;
    return out;
  }

  const out: WebhookSyncViewState = { kind: 'waiting_for_funnel', funnelReady: res.funnel_ready };
  if (res.funnel_stage !== undefined) out.funnelStage = res.funnel_stage;
  if (res.funnel_stage_message !== undefined) out.funnelStageMessage = res.funnel_stage_message;
  return out;
}

export interface UseWebhookSyncResult {
  state: WebhookSyncViewState;
  triggerSync: () => void;
  cancel: () => void;
}

export function useWebhookSync(
  apiClient: SetupApiClient,
  enabled: boolean,
): UseWebhookSyncResult {
  const [state, setState] = useState<WebhookSyncViewState>({ kind: 'idle' });
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pollStartedAtRef = useRef<number | null>(null);
  const pollingActiveRef = useRef(false);
  const mountedRef = useRef(true);

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const cancel = useCallback(() => {
    clearTimer();
    pollingActiveRef.current = false;
    pollStartedAtRef.current = null;
    if (abortRef.current !== null) {
      abortRef.current.abort();
      abortRef.current = null;
    }
  }, [clearTimer]);

  const runSyncCycle = useCallback(
    async () => {
      if (!mountedRef.current) return;
      clearTimer();
      if (abortRef.current !== null) {
        abortRef.current.abort();
      }
      const controller = new AbortController();
      abortRef.current = controller;

      try {
        const res = await apiClient.syncWebhooks({ signal: controller.signal });
        if (!mountedRef.current || controller.signal.aborted) return;

        if (res.funnel_fqdn?.trim()) {
          useWizardStore.getState().setFunnelFqdn(res.funnel_fqdn);
        }

        const next = mapWebhookResponseToState(res);
        if (next.kind !== 'waiting_for_funnel') {
          pollingActiveRef.current = false;
          pollStartedAtRef.current = null;
          setState(next);
          return;
        }

        setState(next);
        const startedAt = pollStartedAtRef.current ?? Date.now();
        pollStartedAtRef.current = startedAt;
        const elapsed = Date.now() - startedAt;
        if (elapsed >= MAX_WAIT_MS) {
          pollingActiveRef.current = false;
          setState({ kind: 'timed_out' });
          return;
        }

        pollingActiveRef.current = true;
        if (document.hidden) {
          return;
        }

        const delay = elapsed < FAST_PHASE_MS ? FAST_POLL_MS : SLOW_POLL_MS;
        timerRef.current = setTimeout(() => {
          void runSyncCycle();
        }, delay);
      } catch (err: unknown) {
        if (controller.signal.aborted || isAbortError(err)) {
          return;
        }
        pollingActiveRef.current = false;
        setState({
          kind: 'error',
          message: err instanceof Error ? err.message : 'Unable to check webhook sync status.',
        });
      }
    },
    [apiClient, clearTimer],
  );

  const triggerSync = useCallback(() => {
    cancel();
    pollStartedAtRef.current = Date.now();
    pollingActiveRef.current = true;
    setState({ kind: 'waiting_for_funnel', funnelReady: false });
    void runSyncCycle();
  }, [cancel, runSyncCycle]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      cancel();
    };
  }, [cancel]);

  useEffect(() => {
    if (!enabled) {
      cancel();
      setState({ kind: 'idle' });
      return;
    }

    // If a manual triggerSync already started polling for this save, don't clobber it with a read-only GET.
    if (pollingActiveRef.current) {
      return;
    }

    const controller = new AbortController();
    abortRef.current = controller;

    void (async () => {
      try {
        const res = await apiClient.getWebhookStatus(controller.signal);
        if (!mountedRef.current || controller.signal.aborted) return;

        if (res.funnel_fqdn?.trim()) {
          useWizardStore.getState().setFunnelFqdn(res.funnel_fqdn);
        }

        const next = mapWebhookResponseToState(res);
        if (next.kind === 'waiting_for_funnel') {
          pollStartedAtRef.current = Date.now();
          pollingActiveRef.current = true;
          setState(next);
          if (res.funnel_ready) {
            void runSyncCycle();
          } else if (!document.hidden) {
            timerRef.current = setTimeout(() => {
              void runSyncCycle();
            }, FAST_POLL_MS);
          }
          return;
        }

        setState(next);
      } catch (err: unknown) {
        if (controller.signal.aborted || isAbortError(err)) {
          return;
        }
        setState({
          kind: 'error',
          message: err instanceof Error ? err.message : 'Unable to check webhook status.',
        });
      }
    })();

    return () => {
      if (abortRef.current === controller) {
        controller.abort();
        abortRef.current = null;
      }
    };
  }, [apiClient, cancel, enabled, runSyncCycle]);

  useEffect(() => {
    function handleVisibilityChange(): void {
      if (!pollingActiveRef.current) return;
      if (document.hidden) {
        clearTimer();
        return;
      }
      const startedAt = pollStartedAtRef.current ?? Date.now();
      if (Date.now() - startedAt >= MAX_WAIT_MS) {
        pollingActiveRef.current = false;
        setState({ kind: 'timed_out' });
        return;
      }
      clearTimer();
      void runSyncCycle();
    }

    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [clearTimer, runSyncCycle]);

  return { state, triggerSync, cancel };
}
