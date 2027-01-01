import { Drawer as UiDrawer, Icon, IconBadge, type IconName } from '@aerial/ui';
import { type ComponentType, Suspense, useState } from 'react';
import type { BuildDetailAPIResponse, DocketTaskLookup } from '../api/types';
import { taskDrawerTitle } from '../features/docket/model';
import { buildDrawerLabel } from '../store/selectors';
import { type ConsoleState, type DrawerState, useConsoleStore } from '../store/store';
import { useIsDesktop } from './Header';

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

/** The header reads only the open target's detail slice, so only it re-renders when a poll lands. */
function DrawerHeading({ drawer }: { readonly drawer: OpenDrawer }) {
  const title = useConsoleStore((s: ConsoleState) =>
    drawerTitle(
      drawer,
      drawer.kind === 'build' ? s.builds.detail.data : null,
      drawer.kind === 'task' ? s.docket.detail.data : null,
    ),
  );
  return <UiDrawer.Title>{title}</UiDrawer.Title>;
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

const selectDrawer = (s: ConsoleState): DrawerState => s.drawer;

/**
 * The single drawer host built directly on unmodified @aerial/ui Drawer primitives,
 * relying on Base UI Dialog for modal behavior, focus management, and dismissal.
 */
export function ConsoleDrawer({ panels }: { readonly panels: DrawerPanels }) {
  const isDesktop = useIsDesktop();
  const drawer = useConsoleStore(selectDrawer);
  const [lastOpen, setLastOpen] = useState<OpenDrawer | null>(
    drawer.kind !== 'closed' ? drawer : null,
  );
  if (drawer.kind !== 'closed' && drawer !== lastOpen) {
    setLastOpen(drawer);
  }

  const open = drawer.kind !== 'closed';
  const active = open ? drawer : lastOpen;

  return (
    <UiDrawer.Root
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) closeDrawer();
      }}
      onOpenChangeComplete={(nextOpen) => {
        if (!nextOpen) setLastOpen(null);
      }}
    >
      <UiDrawer.Portal>
        <UiDrawer.Backdrop />
        <UiDrawer.Popup
          side={isDesktop ? 'right' : 'bottom'}
          size="md"
          showHandle
        >
          <UiDrawer.Header>
            <div className="flex min-w-0 items-center gap-3">
              <IconBadge tone="accent" size="sm">
                <Icon name={active ? DRAWER_ICON[active.kind] : 'bolt'} size={16} />
              </IconBadge>
              {active ? <DrawerHeading drawer={active} /> : <UiDrawer.Title />}
            </div>
            <UiDrawer.Close aria-label="Close drawer" />
          </UiDrawer.Header>
          <UiDrawer.Body>
            {active ? (
              <Suspense fallback={null}>
                <DrawerBody drawer={active} panels={panels} />
              </Suspense>
            ) : null}
          </UiDrawer.Body>
        </UiDrawer.Popup>
      </UiDrawer.Portal>
    </UiDrawer.Root>
  );
}
