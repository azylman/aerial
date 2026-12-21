import { type ComponentType, lazy, startTransition, Suspense, useEffect, useRef, useState } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from './components/StatusBanner';
import { TopChrome } from './components/TopChrome';
import { useWebhookSync } from './hooks/useWebhookSync';
import { parseStepFromSearch, useWizardStore, type WizardStepId } from './store/wizardStore';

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
      banner: s.banner,
      hydrate: s.hydrate,
      setBanner: s.setBanner,
    })),
  );
  const [displayedStep, setDisplayedStep] = useState<WizardStepId>(currentStep);
  const prepulledRef = useRef(false);
  const hasTailscaleOrFunnel = Boolean(
    status?.configured_keys?.['TAILSCALE_AUTHKEY'] || status?.funnel_fqdn?.trim(),
  );
  const shouldContinueWebhookSync =
    view.kind === 'ready' &&
    activeView === 'step' &&
    currentStep >= 6 &&
    hasTailscaleOrFunnel &&
    !funnelPrSkipped;
  // Keep webhook sync running after leaving Step 5 so GitHub App webhook URLs finish wiring.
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
    window.scrollTo({ top: 0, behavior: 'instant' });
  }, [view.kind, activeView, displayedStep]);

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
    <div className="wizard-shell">
      <TopChrome />
      <main className="wizard-main">
        {banner ? (
          <StatusBanner
            variant={banner.variant}
            message={banner.message}
            onDismiss={() => setBanner(null)}
          />
        ) : null}

        {view.kind === 'loading' ? (
          <div className="loading-state" role="status">
            Loading setup status…
          </div>
        ) : view.kind === 'error' ? (
          <section className="screen-card">
            <h1 className="wizard-heading">Connection Error</h1>
            <StatusBanner variant="error" message={view.message} />
            <div className="btn-row">
              <button
                type="button"
                className="btn-primary"
                onClick={() => void hydrate({ respectQueryStep: true })}
              >
                Retry
              </button>
            </div>
          </section>
        ) : (
          <Suspense fallback={null}>
            <div
              key={activeView === 'hub' ? 'hub' : displayedStep}
              className="step-transition-stage"
              data-direction={navigationDirection}
            >
              {activeView === 'hub' ? <Day2HubView /> : renderStep(displayedStep)}
            </div>
          </Suspense>
        )}
      </main>
    </div>
  );
}

export default App;
