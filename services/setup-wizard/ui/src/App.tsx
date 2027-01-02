import { Button, Card, Heading, Spinner, Text, Tooltip } from '@aerial/ui';
import { type ComponentType, lazy, startTransition, Suspense, useEffect, useRef, useState } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from './components/StatusBanner';
import { TopChrome } from './components/TopChrome';
import { useWebhookSync } from './hooks/useWebhookSync';
import {
  parseStepFromSearch,
  resolveActiveWebhookProvider,
  useWizardStore,
  type WizardStepId,
} from './store/wizardStore';

const stepLoaders: Record<WizardStepId, () => Promise<{ default: ComponentType }>> = {
  1: () => import('./steps/WelcomeStep'),
  2: () => import('./steps/DiscordStep'),
  3: () => import('./steps/RepoStep'),
  4: () => import('./steps/EnginesStep'),
  5: () => import('./steps/FunnelStep'),
  6: () => import('./steps/AddonsPickerStep'),
  7: () => import('./steps/AddonConfigStep'),
  8: () => import('./steps/ReadyStep'),
};

const WelcomeStep = lazy(stepLoaders[1]);
const DiscordStep = lazy(stepLoaders[2]);
const RepoStep = lazy(stepLoaders[3]);
const EnginesStep = lazy(stepLoaders[4]);
const FunnelStep = lazy(stepLoaders[5]);
const AddonsPickerStep = lazy(stepLoaders[6]);
const AddonConfigStep = lazy(stepLoaders[7]);
const ReadyStep = lazy(stepLoaders[8]);
const Day2HubView = lazy(() => import('./steps/Day2HubView'));

function renderStep(step: WizardStepId) {
  switch (step) {
    case 1:
      return <WelcomeStep />;
    case 2:
      return <DiscordStep />;
    case 3:
      return <RepoStep />;
    case 4:
      return <EnginesStep />;
    case 5:
      return <FunnelStep />;
    case 6:
      return <AddonsPickerStep />;
    case 7:
      return <AddonConfigStep />;
    case 8:
      return <ReadyStep />;
  }
}

export function App() {
  const {
    view,
    activeView,
    status,
    apiClient,
    currentStep,
    navigationDirection,
    funnelPrSkipped,
    webhookProvider,
    banner,
    hydrate,
    setBanner,
  } = useWizardStore(
    useShallow((s) => ({
      view: s.view,
      activeView: s.activeView,
      status: s.status,
      apiClient: s.apiClient,
      currentStep: s.currentStep,
      navigationDirection: s.navigationDirection,
      funnelPrSkipped: s.funnelPrSkipped,
      webhookProvider: s.webhookProvider,
      banner: s.banner,
      hydrate: s.hydrate,
      setBanner: s.setBanner,
    })),
  );
  const [displayedStep, setDisplayedStep] = useState<WizardStepId>(currentStep);
  const prepulledRef = useRef(false);
  const mainRef = useRef<HTMLElement | null>(null);
  const lastFocusKeyRef = useRef<string | null>(null);
  const activeWebhookProvider = resolveActiveWebhookProvider(status, webhookProvider);
  const shouldContinueWebhookSync =
    view.kind === 'ready' &&
    activeView === 'step' &&
    currentStep >= 6 &&
    activeWebhookProvider === 'tailscale' &&
    !funnelPrSkipped;
  // Keep webhook sync running after leaving Step 5 so GitHub App webhook URLs finish wiring
  // whenever Tailscale Funnel is the active provider (Cloudflare webhooks are managed manually).
  useWebhookSync(apiClient, shouldContinueWebhookSync);

  useEffect(() => {
    void hydrate({ respectQueryStep: true });
  }, [hydrate]);

  useEffect(() => {
    if (currentStep === displayedStep) return;
    startTransition(() => {
      setDisplayedStep(currentStep);
    });
  }, [currentStep, displayedStep]);

  useEffect(() => {
    if (view.kind !== 'ready') return;
    if (activeView === 'step' && displayedStep !== currentStep) return;
    window.scrollTo({ top: 0, behavior: 'instant' });
    const focusKey = activeView === 'hub' ? 'hub' : `step-${displayedStep}`;
    if (lastFocusKeyRef.current === null) {
      lastFocusKeyRef.current = focusKey;
      return;
    }
    if (lastFocusKeyRef.current === focusKey) return;
    lastFocusKeyRef.current = focusKey;

    const main = mainRef.current;
    if (!main) return;
    const focusHeading = (): boolean => {
      const heading = main.querySelector('h1');
      if (!(heading instanceof HTMLElement)) return false;
      if (!heading.hasAttribute('tabindex')) {
        heading.setAttribute('tabindex', '-1');
      }
      heading.focus({ preventScroll: true });
      return true;
    };
    if (focusHeading()) return;
    const observer = new MutationObserver(() => {
      if (focusHeading()) {
        observer.disconnect();
      }
    });
    observer.observe(main, { childList: true, subtree: true });
    return () => {
      observer.disconnect();
    };
  }, [view.kind, activeView, currentStep, displayedStep]);

  useEffect(() => {
    if (view.kind !== 'ready') return;
    const adjacent: WizardStepId[] = [];
    if (currentStep < 8) adjacent.push((currentStep + 1) as WizardStepId);
    if (currentStep > 1) adjacent.push((currentStep - 1) as WizardStepId);

    const prefetch = () => {
      for (const id of adjacent) {
        void stepLoaders[id]().catch(() => {});
      }
    };

    if (typeof window !== 'undefined' && typeof window.requestIdleCallback === 'function') {
      const handle = window.requestIdleCallback(prefetch, { timeout: 1500 });
      return () => {
        window.cancelIdleCallback(handle);
      };
    }
    const timer = window.setTimeout(prefetch, 150);
    return () => {
      window.clearTimeout(timer);
    };
  }, [view.kind, currentStep]);

  useEffect(() => {
    if (!prepulledRef.current && view.kind === 'ready' && status?.mode === 'first_boot') {
      const toPrepull: string[] = [];
      if (!status.configured_keys?.['TAILSCALE_AUTHKEY']) {
        toPrepull.push('tailscale-funnel');
      }
      if (!status.configured_keys?.['GOOGLE_OAUTH_CLIENT_SECRET']) {
        toPrepull.push('google');
      }
      if (toPrepull.length > 0) {
        prepulledRef.current = true;
        void apiClient.prepullAddons(toPrepull).catch(() => {});
      }
    }
  }, [view.kind, status, apiClient]);

  useEffect(() => {
    const handlePopState = () => {
      const step = parseStepFromSearch(window.location.search);
      if (step !== null) {
        useWizardStore.setState((prev) =>
          prev.activeView === 'step' && prev.currentStep === step
            ? prev
            : {
                activeView: 'step',
                currentStep: step,
                navigationDirection:
                  prev.activeView === 'step' && step < prev.currentStep ? 'backward' : 'forward',
                banner: null,
              },
        );
      } else {
        useWizardStore.setState((prev) =>
          prev.status?.mode === 'day2' && prev.activeView !== 'hub'
            ? {
                activeView: 'hub',
                navigationDirection: 'backward',
                banner: null,
              }
            : prev,
        );
      }
    };
    window.addEventListener('popstate', handlePopState);
    return () => {
      window.removeEventListener('popstate', handlePopState);
    };
  }, []);

  return (
    <Tooltip.Provider>
    <div className="safe-px-4 safe-py-6 flex min-h-dvh flex-col overflow-x-clip">
      <TopChrome />
      <main
        ref={mainRef}
        className="mx-auto flex w-full max-w-2xl min-w-0 flex-1 flex-col items-center justify-center gap-4 [&>*]:w-full"
      >
        {banner ? (
          <StatusBanner
            variant={banner.variant}
            message={banner.message}
            onDismiss={() => setBanner(null)}
          />
        ) : null}

        {view.kind === 'loading' ? (
          <div
            className="flex items-center justify-center gap-2.5 px-4 py-12"
            role="status"
            aria-live="polite"
            aria-busy="true"
          >
            <Spinner size="sm" />
            <Text size="base" tone="muted">
              Loading setup status…
            </Text>
          </div>
        ) : view.kind === 'error' ? (
          <Card className="w-full">
            <Heading level={1}>
              Connection Error
            </Heading>
            <StatusBanner variant="error" message={view.message} />
            <div className="flex flex-wrap items-center gap-2.5">
              <Button
                variant="primary"
                touchTarget
                onClick={() => void hydrate({ respectQueryStep: true })}
              >
                Retry
              </Button>
            </div>
          </Card>
        ) : (
          <Suspense fallback={null}>
            <div
              key={activeView === 'hub' ? 'hub' : displayedStep}
              className="step-enter-forward data-[direction=backward]:step-enter-backward w-full motion-reduce:animate-none [[data-motion=reduced]_&]:animate-none data-[motion=reduced]:animate-none"
              data-direction={navigationDirection}
            >
              {activeView === 'hub' ? <Day2HubView /> : renderStep(displayedStep)}
            </div>
          </Suspense>
        )}
      </main>
    </div>
    </Tooltip.Provider>
  );
}

export default App;
