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
  return /mac|iphone|ipad|ipod/i.test(navigator.platform) ? '⌘K' : 'Ctrl K';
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
              <div className="px-2.5 pb-1">
                <Text as="div" size="xs" weight="semibold" tone="muted" uppercase>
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
              className="flex w-full items-center justify-between gap-2"
            >
              <span className="min-w-0 truncate">{node.title}</span>
              {node.external ? (
                <span className="inline-flex shrink-0 opacity-70">
                  <Icon name="external-link" size={12} strokeWidth={1.75} />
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
          className="mb-3 flex w-full items-center gap-2"
        >
          <BrandMark size="sm" />
          <Text as="span" size="sm" weight="semibold" truncate>
            Aerial Docs
          </Text>
        </Link>

        <Button
          variant="secondary"
          size="md"
          aria-label="Search docs"
          onClick={onOpenSearch}
          className="w-full justify-between"
        >
          <span className="flex items-center gap-2 text-ink-muted">
            <Icon name="search" size={16} strokeWidth={1.75} />
            <span>Search docs...</span>
          </span>
          <Kbd>{shortcut}</Kbd>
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

export function Sidebar({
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
        aria-label="Sidebar"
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
          <Drawer.Popup side="left" size="sm" aria-label="Documentation navigation drawer">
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
