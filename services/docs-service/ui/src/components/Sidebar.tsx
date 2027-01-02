import { BrandMark, Button, Drawer, Icon, Kbd, Link, Sidebar as UiSidebar, Text, cn } from '@aerial/ui';
import type { SidebarNode } from '../sidebar';

export interface SidebarProps {
  readonly nodes: readonly SidebarNode[];
  readonly activeFilePath: string;
  readonly mobileOpen: boolean;
  readonly onMobileOpenChange: (open: boolean) => void;
  readonly onOpenSearch: () => void;
  readonly onNavigate: (href: string) => void;
}

function getShortcutHint(): string {
  if (typeof navigator === 'undefined') {
    return 'Ctrl K';
  }
  const platform = navigator.platform || navigator.userAgent;
  return /mac|iphone|ipad|ipod/i.test(platform) ? '⌘K' : 'Ctrl K';
}

interface NavListProps {
  readonly nodes: readonly SidebarNode[];
  readonly activeFilePath: string;
  readonly depth: number;
  readonly onLinkClick: (href: string) => void;
}

function SidebarNavList({ nodes, activeFilePath, depth, onLinkClick }: NavListProps) {
  return (
    <ul className={cn('space-y-0.5', depth > 0 && 'mt-0.5 ml-3 border-l border-border pl-2.5')}>
      {nodes.map((node, index) => {
        if (node.kind === 'section') {
          return (
            <li key={`section-${depth}-${index}-${node.title}`} className={cn(depth === 0 ? 'pt-3 first:pt-0' : 'pt-1.5')}>
              <div className="min-w-0 px-2.5 pb-1">
                <Text as="div" size="xs" weight="semibold" tone="muted" uppercase truncate>
                  {node.title}
                </Text>
              </div>
              {node.children.length > 0 ? (
                <SidebarNavList
                  nodes={node.children}
                  activeFilePath={activeFilePath}
                  depth={depth + 1}
                  onLinkClick={onLinkClick}
                />
              ) : null}
            </li>
          );
        }

        const isActive = !node.external && node.filePath === activeFilePath;
        return (
          <li key={`link-${depth}-${index}-${node.href}`}>
            <Link
              variant="subtle"
              active={isActive}
              external={node.external}
              href={node.href}
              onClick={(event) => {
                if (node.external) {
                  return;
                }
                event.preventDefault();
                onLinkClick(node.href);
              }}
              className="flex w-full min-w-0 items-center justify-between gap-2"
            >
              <span className="min-w-0 truncate">{node.title}</span>
              {node.external ? (
                <span className="inline-flex shrink-0" aria-hidden="true">
                  <Icon name="external-link" size={12} />
                </span>
              ) : null}
            </Link>
            {node.children.length > 0 ? (
              <SidebarNavList
                nodes={node.children}
                activeFilePath={activeFilePath}
                depth={depth + 1}
                onLinkClick={onLinkClick}
              />
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

interface SidebarContentProps {
  readonly nodes: readonly SidebarNode[];
  readonly activeFilePath: string;
  readonly onOpenSearch: () => void;
  readonly onLinkClick: (href: string) => void;
}

function SidebarContent({
  nodes,
  activeFilePath,
  onOpenSearch,
  onLinkClick,
}: SidebarContentProps) {
  const shortcut = getShortcutHint();

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="shrink-0 px-3 pt-4 pb-3">
        <Link
          variant="subtle"
          href="#/"
          onClick={(event) => {
            event.preventDefault();
            onLinkClick('#/');
          }}
          className="mb-3 flex w-full min-w-0 items-center gap-2"
        >
          <BrandMark size="sm" />
          <Text as="span" size="sm" weight="semibold" truncate className="min-w-0">
            Aerial Docs
          </Text>
        </Link>

        <Button
          variant="secondary"
          size="md"
          aria-label="Search docs"
          aria-keyshortcuts="Control+K Meta+K /"
          onClick={onOpenSearch}
          className="w-full min-w-0 justify-between"
        >
          <span className="flex min-w-0 items-center gap-2 text-ink-muted">
            <Icon name="search" size={16} />
            <span className="truncate">Search docs…</span>
          </span>
          <span className="shrink-0">
            <Kbd>{shortcut}</Kbd>
          </span>
        </Button>
      </div>

      <nav
        aria-label="Documentation navigation"
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-3 pb-6"
      >
        {nodes.length > 0 ? (
          <SidebarNavList
            nodes={nodes}
            activeFilePath={activeFilePath}
            depth={0}
            onLinkClick={onLinkClick}
          />
        ) : (
          <div className="px-2.5 py-2">
            <Text size="xs" tone="muted">
              No sidebar index found.
            </Text>
          </div>
        )}
      </nav>
    </div>
  );
}

export function DocsSidebar({
  nodes,
  activeFilePath,
  mobileOpen,
  onMobileOpenChange,
  onOpenSearch,
  onNavigate,
}: SidebarProps) {
  const handleLinkClick = (href: string) => {
    onNavigate(href);
    onMobileOpenChange(false);
  };

  return (
    <>
      <UiSidebar
        side="left"
        width="lg"
        sticky
        aria-label="Documentation sidebar"
        className="hidden lg:flex"
      >
        <SidebarContent
          nodes={nodes}
          activeFilePath={activeFilePath}
          onOpenSearch={onOpenSearch}
          onLinkClick={handleLinkClick}
        />
      </UiSidebar>

      <Drawer.Root open={mobileOpen} onOpenChange={onMobileOpenChange}>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup side="left" size="sm">
            <Drawer.Header>
              <Drawer.Title>Aerial Docs</Drawer.Title>
              <Drawer.Close aria-label="Close navigation menu" />
            </Drawer.Header>
            <Drawer.Body>
              <SidebarContent
                nodes={nodes}
                activeFilePath={activeFilePath}
                onOpenSearch={() => {
                  onMobileOpenChange(false);
                  onOpenSearch();
                }}
                onLinkClick={handleLinkClick}
              />
            </Drawer.Body>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>
    </>
  );
}
