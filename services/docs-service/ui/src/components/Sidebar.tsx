import { Button, Drawer, cn } from '@aerial/ui';
import type { SidebarNode } from '../sidebar';

export interface SidebarProps {
  readonly nodes: readonly SidebarNode[];
  readonly activeFilePath: string;
  readonly mobileOpen: boolean;
  readonly onMobileOpenChange: (open: boolean) => void;
  readonly onOpenSearch: () => void;
  readonly onNavigate: (href: string) => void;
}

const BRAND_MARK = (
  <svg aria-hidden="true" className="size-6 shrink-0" viewBox="0 0 64 64" fill="none">
    <rect width="64" height="64" rx="14" className="fill-surface-elevated" />
    <rect x="20" y="8" width="24" height="3" rx="1.5" className="fill-accent" />
    <path
      d="M8 24l14 7 4 6v4l10 14-8-4-2-3-4 6L8 58l12-18L8 24zm48 0l-14 7-4 6v4L28 55l8-4 2-3 4 6 14 4-12-18 12-16z"
      className="fill-info"
    />
    <path d="M22 28l10 18 10-18v10L32 56 22 38V28z" className="fill-accent" />
  </svg>
);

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
          {BRAND_MARK}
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
          <kbd className="rounded border border-border bg-surface px-1.5 py-0.5 font-mono text-[10px] font-medium text-ink-muted">
            {shortcut}
          </kbd>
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
        className="docs-recessed sticky top-0 hidden h-screen w-72 shrink-0 border-r lg:block"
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
