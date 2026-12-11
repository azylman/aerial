import { lazy, Suspense, useEffect, useRef } from 'react';
import { useShallow } from 'zustand/react/shallow';
import { StatusBanner } from './components/StatusBanner';
import { TopChrome } from './components/TopChrome';
import { parseStepFromSearch, useWizardStore, type WizardStepId } from './store/wizardStore';

const WelcomeStep = lazy(() => import('./steps/WelcomeStep'));
const DiscordStep = lazy(() => import('./steps/DiscordStep'));
const RepoStep = lazy(() => import('./steps/RepoStep'));
const EnginesStep = lazy(() => import('./steps/EnginesStep'));
const FunnelStep = lazy(() => import('./steps/FunnelStep'));
const AddonsPickerStep = lazy(() => import('./steps/AddonsPickerStep'));
const AddonConfigStep = lazy(() => import('./steps/AddonConfigStep'));
const ReadyStep = lazy(() => import('./steps/ReadyStep'));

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
  const { view, status, apiClient, currentStep, banner, hydrate, setBanner } = useWizardStore(
    useShallow((s) => ({
      view: s.view,
      status: s.status,
      apiClient: s.apiClient,
      currentStep: s.currentStep,
      banner: s.banner,
      hydrate: s.hydrate,
      setBanner: s.setBanner,
    })),
  );
  const prepulledFunnelRef = useRef(false);

  useEffect(() => {
    void hydrate({ respectQueryStep: true });
  }, [hydrate]);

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
          prev.currentStep === step ? prev : { currentStep: step, banner: null },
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
          <section className="wizard-card">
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
          <Suspense fallback={<div className="loading-state" role="status">Loading step…</div>}>
            {renderStep(currentStep)}
          </Suspense>
        )}
      </main>
    </div>
  );
}

export default App;
