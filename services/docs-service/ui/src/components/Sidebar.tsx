import { BrandMark, Button, Drawer, Kbd, cn } from '@aerial/ui';
import type { SidebarNode } from '../sidebar';

export interface SidebarProps {
  readonly nodes: readonly SidebarNode[];
  readonly activeFilePath: string;
  readonly mobileOpen: boolean;
  readonly onMobileOpenChange: (open: boolean) => void;
  readonly onOpenSearch: () => void;
  readonly onNavigate: (href: string) => void;
}

const SEARCH_ICON = (
  <svg aria-hidden="true" className="size-4 shrink-0 text-ink-muted" viewBox="0 0 24 24" fill="none">
    <circle cx="11" cy="11" r="7" stroke="currentColor" strokeWidth="1.75" />
    <path d="m20 20-3.5-3.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
  </svg>
);

const EXTERNAL_ICON = (
  <svg aria-hidden="true" className="size-3 shrink-0 opacity-70" viewBox="0 0 24 24" fill="none">
    <path
      d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6m4-3h6v6m-11 5L21 3"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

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
              <div className="px-2.5 pb-1 text-[11px] font-semibold tracking-wider text-ink-muted uppercase">
                {node.title}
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
            <a
              href={node.href}
              aria-current={isActive ? 'page' : undefined}
              target={node.external ? '_blank' : undefined}
              rel={node.external ? 'noopener noreferrer' : undefined}
              onClick={(event) => {
                if (node.external) {
                  return;
                }
                event.preventDefault();
                onLinkClick(node.href);
              }}
              className={cn(
                'flex items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-sm leading-5 transition-[background-color,color] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none',
                isActive
                  ? 'bg-accent/15 font-medium text-accent'
                  : 'text-ink-muted hover:bg-surface-elevated hover:text-ink',
              )}
            >
              <span className="min-w-0 truncate">{node.title}</span>
              {node.external ? EXTERNAL_ICON : null}
            </a>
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
        <a
          href="#/"
          onClick={(event) => {
            event.preventDefault();
            onLinkClick('#/');
          }}
          className="mb-3 flex items-center gap-2.5 rounded-lg px-2 py-1 text-base font-semibold text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent"
        >
          <BrandMark size="sm" />
          <span className="truncate">Aerial Docs</span>
        </a>

        <Button
          variant="secondary"
          size="sm"
          aria-label="Search docs"
          onClick={onOpenSearch}
          className="h-9 w-full justify-between px-3 font-normal text-ink-muted"
        >
          <span className="flex items-center gap-2">
            {SEARCH_ICON}
            <span>Search docs...</span>
          </span>
          <Kbd size="sm">{shortcut}</Kbd>
        </Button>
      </div>

      <nav
        aria-label="Documentation navigation"
        className="docs-scroll-pane min-h-0 flex-1 overflow-y-auto px-3 pb-6"
      >
        {nodes.length > 0 ? (
          <SidebarNavList
            nodes={nodes}
            activeFilePath={activeFilePath}
            depth={0}
            onLinkClick={onLinkClick}
          />
        ) : (
          <p className="px-2.5 py-2 text-xs text-ink-muted">
            No sidebar index found.
          </p>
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
      <aside
        aria-label="Sidebar"
        className="sticky top-0 hidden h-screen w-72 shrink-0 border-r border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] lg:block"
      >
        <SidebarContent
          nodes={nodes}
          activeFilePath={activeFilePath}
          onOpenSearch={onOpenSearch}
          onLinkClick={handleLinkClick}
        />
      </aside>

      <Drawer.Root open={mobileOpen} onOpenChange={onMobileOpenChange}>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup side="left" size="sm" aria-label="Documentation navigation drawer">
            <Drawer.Header className="py-3">
              <Drawer.Title>Aerial Docs</Drawer.Title>
              <Drawer.Close aria-label="Close navigation menu" />
            </Drawer.Header>
            <Drawer.Body className="p-0">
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
