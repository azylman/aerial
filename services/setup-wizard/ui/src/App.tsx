import { type ComponentType, lazy, startTransition, Suspense, useEffect, useRef, useState } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from './components/StatusBanner';
import { TopChrome } from './components/TopChrome';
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
  const { view, status, apiClient, currentStep, navigationDirection, banner, hydrate, setBanner } =
    useWizardStore(
      useShallow((s) => ({
        view: s.view,
        status: s.status,
        apiClient: s.apiClient,
        currentStep: s.currentStep,
        navigationDirection: s.navigationDirection,
        banner: s.banner,
        hydrate: s.hydrate,
        setBanner: s.setBanner,
      })),
    );
  const [displayedStep, setDisplayedStep] = useState<WizardStepId>(currentStep);
  const prepulledFunnelRef = useRef(false);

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
  }, [view.kind, displayedStep]);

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
    if (
      !prepulledFunnelRef.current &&
      view.kind === 'ready' &&
      status?.mode === 'first_boot' &&
      !status?.configured_keys?.['TAILSCALE_AUTHKEY']
    ) {
      prepulledFunnelRef.current = true;
      void apiClient.prepullAddons(['tailscale-funnel']).catch(() => {});
    }
  }, [view.kind, status, apiClient]);

  useEffect(() => {
    const handlePopState = () => {
      const step = parseStepFromSearch(window.location.search);
      if (step !== null) {
        useWizardStore.setState((prev) =>
          prev.currentStep === step
            ? prev
            : {
                currentStep: step,
                navigationDirection: step < prev.currentStep ? 'backward' : 'forward',
                banner: null,
              },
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
              key={displayedStep}
              className="step-transition-stage"
              data-direction={navigationDirection}
            >
              {renderStep(displayedStep)}
            </div>
          </Suspense>
        )}
      </main>
    </div>
  );
}

export default App;
