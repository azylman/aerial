import { type ComponentType, startTransition, StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './index.css';
import { initRouteFromLocation, isConsoleRoute } from './hooks/useHashRoute';
import { afterNextPaint } from './lib/afterPaint';

const root = document.getElementById('root');
if (root === null) throw new Error('console: #root mount point missing from index.html');

const startMotionAfterTwoPaints = (open: () => void): void => {
  afterNextPaint(() => afterNextPaint(open));
};

function bootStartpage(mount: HTMLElement): void {
  const signal = new AbortController().signal;
  // Fetch Startpage data in parallel with the standalone shell chunk; never touch Console boot,
  // hash routing, or Console APIs on root Homepage routes.
  void import('./features/startpage/data').then(({ syncStartpageConfig, syncStartpageWidgets }) => {
    void Promise.allSettled([syncStartpageConfig(signal), syncStartpageWidgets(signal)]);
  });
  void import('./features/startpage/StartpageApp').then(({ StartpageApp }: { readonly StartpageApp: ComponentType }) => {
    createRoot(mount).render(
      <StrictMode>
        <StartpageApp />
      </StrictMode>,
    );
    startMotionAfterTwoPaints(() => document.documentElement.classList.add('motion-ready'));
  });
}

function bootConsole(mount: HTMLElement): void {
  // Read the route synchronously and start boot as soon as ./boot resolves (without waiting
  // for ./App or ./lib/motionGate), so the view chunk and initial API fetches run in parallel.
  const initialTab = initRouteFromLocation();
  const bootPromise = import('./boot');
  void bootPromise.then(({ startBoot }) => startBoot(initialTab));

  void Promise.all([
    import('./App'),
    bootPromise,
    import('./lib/motionGate'),
  ]).then(([{ App }, { VIEW_LOADERS }, { createMotionGate, MotionGateContext }]) => {

    // Every infinite CSS animation is scoped under html.motion-ready: any loop running while the first
    // screen renders cost about 30-40ms at 4x CPU throttle. Adding the class two paints in used to land
    // on the same frame as the first-pass lists' fill-in commit, so Chrome recalculated style for every
    // newly animated element and every new card together: 46ms on schedules at 4x throttle. The gate
    // opens two paints in, then also waits for every first-pass list to fill in and paint.
    const motionGate = createMotionGate(() => document.documentElement.classList.add('motion-ready'));

    const tree = (
      <StrictMode>
        <MotionGateContext value={motionGate}>
          <App />
        </MotionGateContext>
      </StrictMode>
    );

    // Normal path: the view's module is recorded, so the first commit never suspends. Render it at
    // default priority in one uninterrupted pass; inside a transition React time-slices it into 5ms
    // chunks with yields between them, which cost about 280ms of screen-ready time at 4x CPU throttle.
    const renderNow = (): void => {
      createRoot(mount).render(tree);
      startMotionAfterTwoPaints(motionGate.open);
    };

    // Failed import: the panel falls back to React.lazy, which suspends and surfaces the error. Only
    // here is the transition needed, so the suspended first paint never commits the empty fallback.
    const renderInTransition = (): void => {
      startTransition(() => {
        createRoot(mount).render(tree);
      });
      startMotionAfterTwoPaints(motionGate.open);
    };

    // Render once the active view's module is here (boot already started this same download), so the
    // first commit renders it directly via loadedView instead of suspending in React.lazy.
    VIEW_LOADERS[initialTab]().then(renderNow, renderInTransition);
  });
}

if (isConsoleRoute()) {
  bootConsole(root);
} else {
  bootStartpage(root);
}
