import { cn, Drawer as UiDrawer } from '@aerial/ui';
import {
  type ComponentType,
  Suspense,
  type TransitionEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import type { BuildDetailAPIResponse, DocketTaskLookup } from '../api/types';
import { taskDrawerTitle } from '../features/docket/model';
import { buildDrawerLabel } from '../store/selectors';
import { type ConsoleState, type DrawerState, useConsoleStore } from '../store/store';
import { Icon, type IconName } from './Icon';

export type OpenDrawer = Exclude<DrawerState, { readonly kind: 'closed' }>;

/** Body component per drawer kind; each receives its own narrowed target. */
export type DrawerPanels = {
  readonly [K in OpenDrawer['kind']]: ComponentType<{ readonly target: Extract<OpenDrawer, { readonly kind: K }> }>;
};

const DRAWER_ICON: Readonly<Record<OpenDrawer['kind'], IconName>> = {
  service: 'bolt',
  build: 'wrench',
  task: 'checklist',
};

/**
 * Drawer header text. A build or task drawer
 * shows its id until that target's detail payload arrives, then its title too.
 */
export function drawerTitle(
  drawer: OpenDrawer,
  buildDetail: BuildDetailAPIResponse | null,
  taskDetail: DocketTaskLookup | null,
): string {
  switch (drawer.kind) {
    case 'service':
      return `Diagnostics · ${drawer.name}`;
    case 'build':
      return `Build · ${buildDrawerLabel(buildDetail, drawer.id)}`;
    case 'task':
      return taskDrawerTitle(drawer.id, taskDetail);
  }
}

const TITLE_CLASS =
  'min-w-0 font-[family-name:var(--font-heading)] text-[1.2rem] font-bold tracking-normal text-ink';

/** The header reads only the open target's detail slice, so only it re-renders when a poll lands. */
function DrawerHeading({ drawer, id }: { readonly drawer: OpenDrawer; readonly id: string }) {
  const title = useConsoleStore((s: ConsoleState) =>
    drawerTitle(
      drawer,
      drawer.kind === 'build' ? s.builds.detail.data : null,
      drawer.kind === 'task' ? s.docket.detail.data : null,
    ),
  );
  return (
    <UiDrawer.Title render={<h3 id={id} />} className={TITLE_CLASS}>
      {title}
    </UiDrawer.Title>
  );
}

const closeDrawer = (): void => useConsoleStore.getState().closeDrawer();

function DrawerBody({ drawer, panels }: { readonly drawer: OpenDrawer; readonly panels: DrawerPanels }) {
  switch (drawer.kind) {
    case 'service': {
      const Panel = panels.service;
      return <Panel target={drawer} />;
    }
    case 'build': {
      const Panel = panels.build;
      return <Panel target={drawer} />;
    }
    case 'task': {
      const Panel = panels.task;
      return <Panel target={drawer} />;
    }
  }
}

const REDUCED_MOTION = '(prefers-reduced-motion: reduce)';
const prefersReducedMotion = (): boolean => window.matchMedia?.(REDUCED_MOTION).matches === true;

const BACKDROP_CLASS =
  'drawer-overlay fixed inset-0 z-[200] bg-[rgba(20,20,19,0.4)] backdrop-blur-[4px] transition-opacity duration-300 ease-out motion-reduce:transition-none';

const POPUP_CLASS =
  'diagnostic-drawer fixed inset-y-0 right-0 left-auto z-[201] flex w-[min(640px,92vw)] flex-col rounded-l-[var(--card-radius)] border-[0.5px] border-r-0 border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] backdrop-blur-[16px] overscroll-contain outline-none transition-[translate,opacity,visibility] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] max-md:inset-x-0 max-md:top-auto max-md:bottom-0 max-md:h-auto max-md:max-h-[82vh] max-md:w-full max-md:max-w-full max-md:rounded-t-[18px] max-md:rounded-b-none max-md:border-r-[0.5px] max-md:data-[starting-style]:translate-x-0 max-md:data-[ending-style]:translate-x-0 max-md:data-[closed]:translate-x-0 max-md:data-[starting-style]:translate-y-6 max-md:data-[ending-style]:translate-y-6 max-md:data-[closed]:translate-y-6 max-md:data-[open]:translate-y-0 motion-reduce:transition-none';

function DrawerPanel({
  drawer,
  open,
  panels,
  onClosed,
}: {
  readonly drawer: OpenDrawer | null;
  readonly open: boolean;
  readonly panels: DrawerPanels;
  readonly onClosed: () => void;
}) {
  const titleId = useId();
  const [panelEl, setPanelEl] = useState<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLElement | null>(null);

  // Focus moves into the dialog on open and returns to whatever opened it on close, without
  // scrolling the page: closing leaves the page where the user left it. Tracking the portaled
  // element in state ensures focus still applies when the drawer mounts already open (after
  // Base UI's Portal commits). The restore runs as a layout effect, not a cleanup: cleanups run
  // before React's own post-commit focus restore.
  useLayoutEffect(() => {
    if (open) {
      if (panelEl === null) return;
      // StrictMode re-runs this on mount with the panel already focused; keep the real trigger.
      const active = document.activeElement;
      if (active !== panelEl) triggerRef.current = active instanceof HTMLElement ? active : null;
      panelEl.focus();
      return;
    }
    // The shell stays mounted, so let go of focus even when there is no trigger to return to.
    panelEl?.blur();
    triggerRef.current?.focus({ preventScroll: true });
    triggerRef.current = null;
  }, [open, panelEl]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      closeDrawer();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);

  // The close transition has finished (or was cut short) once the panel's own opacity settles.
  // React only gives transitionend a TransitionEvent interface, so read the native property name.
  const onTransitionDone = (event: TransitionEvent<HTMLDivElement>): void => {
    if (event.target === event.currentTarget && event.nativeEvent.propertyName === 'opacity') onClosed();
  };

  return (
    <UiDrawer.Root
      open={open}
      modal={false}
      // Also disables Base UI's closeOnFocusOut handler for non-modal dialogs.
      disablePointerDismissal
      onOpenChange={(nextOpen) => {
        if (!nextOpen) closeDrawer();
      }}
    >
      <UiDrawer.Portal keepMounted>
        <UiDrawer.Backdrop
          className={cn(
            BACKDROP_CLASS,
            open ? 'active pointer-events-auto opacity-100' : 'pointer-events-none opacity-0',
          )}
          aria-hidden="true"
          hidden={!open && drawer === null}
          onClick={closeDrawer}
        />
        <UiDrawer.Popup
          ref={setPanelEl}
          side="right"
          size="md"
          initialFocus={false}
          finalFocus={false}
          className={cn(
            POPUP_CLASS,
            open
              ? 'active pointer-events-auto visible translate-x-0 opacity-100 max-md:translate-y-0'
              : 'pointer-events-none invisible translate-x-full opacity-0 max-md:translate-x-0 max-md:translate-y-6',
          )}
          aria-modal="true"
          aria-labelledby={titleId}
          aria-hidden={open ? undefined : true}
          hidden={!open && drawer === null}
          tabIndex={-1}
          onTransitionEnd={onTransitionDone}
          onTransitionCancel={onTransitionDone}
        >
          <div
            className="sheet-handle hidden max-md:mx-auto max-md:mt-[10px] max-md:mb-1 max-md:block max-md:h-1 max-md:w-[38px] max-md:shrink-0 max-md:rounded-full max-md:bg-[var(--card-border-hover)]"
            aria-hidden="true"
          />
          <UiDrawer.Header className="drawer-header shrink-0 justify-between border-b-[0.5px] border-[var(--ae-glass-hairline)] px-6 py-5">
            <div className="drawer-title flex min-w-0 items-center gap-[0.8rem]">
              <span className="drawer-icon inline-flex text-accent">
                <Icon name={drawer ? DRAWER_ICON[drawer.kind] : 'bolt'} size={16} />
              </span>
              {drawer ? (
                <DrawerHeading drawer={drawer} id={titleId} />
              ) : (
                <UiDrawer.Title render={<h3 id={titleId} />} className={TITLE_CLASS} />
              )}
            </div>
            <UiDrawer.Close
              aria-label="Close drawer"
              className="drawer-close inline-flex cursor-pointer border-none bg-transparent text-[1.8rem] text-ink-muted transition-colors duration-200 hover:text-ink motion-reduce:transition-none"
              onClick={closeDrawer}
            >
              <Icon name="x" size={22} />
            </UiDrawer.Close>
          </UiDrawer.Header>
          <UiDrawer.Body className="drawer-body min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-5 text-[0.85rem] leading-[1.6] text-ink-muted">
            {drawer && (
              <Suspense fallback={null}>
                <DrawerBody drawer={drawer} panels={panels} />
              </Suspense>
            )}
          </UiDrawer.Body>
        </UiDrawer.Popup>
      </UiDrawer.Portal>
    </UiDrawer.Root>
  );
}

const selectDrawer = (s: ConsoleState): DrawerState => s.drawer;

/**
 * The single drawer host: built on @aerial/ui Drawer with keepMounted so open and close are a
 * compositor-only transition. Opening renders the new target's body at once; closing keeps the
 * last body painted until the panel's fade ends, then drops it, so a closed drawer renders no
 * body and costs nothing while hidden.
 */
export function Drawer({ panels }: { readonly panels: DrawerPanels }) {
  const drawer = useConsoleStore(selectDrawer);
  const [prev, setPrev] = useState(drawer);
  const [closing, setClosing] = useState<OpenDrawer | null>(null);
  if (drawer !== prev) {
    setPrev(drawer);
    // Reopening while the close transition runs drops the outgoing body for the new one.
    setClosing(drawer.kind === 'closed' && prev.kind !== 'closed' ? prev : null);
  }

  // Reduced motion turns the transition off, so no transitionend would ever arrive.
  useLayoutEffect(() => {
    if (closing && prefersReducedMotion()) setClosing(null);
  }, [closing]);

  const open = drawer.kind !== 'closed';
  return (
    <DrawerPanel
      drawer={open ? drawer : closing}
      open={open}
      panels={panels}
      onClosed={() => setClosing(null)}
    />
  );
}
