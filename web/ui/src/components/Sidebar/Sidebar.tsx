import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type SidebarSide = 'left' | 'right';
export type SidebarWidth = 'sm' | 'md' | 'lg';

export interface SidebarProps extends ComponentPropsWithRef<'aside'> {
  side?: SidebarSide;
  width?: SidebarWidth;
  collapsed?: boolean;
  sticky?: boolean;
}

const SIDE_BORDER_CLASSES: Record<SidebarSide, string> = {
  left: 'border-r border-border',
  right: 'border-l border-border',
};

const WIDTH_CLASSES: Record<SidebarWidth, string> = {
  sm: 'w-56',
  md: 'w-64',
  lg: 'w-72',
};

/**
 * App sidebar landmark (`<aside>`).
 *
 * When sticky and placed below a full-width sticky `<AppHeader />`, set
 * `--ae-sidebar-offset` on the sidebar or an ancestor (for example `3.5rem`)
 * so the sticky top position and viewport height clear the header.
 */
export function Sidebar({
  side = 'left',
  width = 'md',
  collapsed = false,
  sticky = true,
  className,
  children,
  ...props
}: SidebarProps) {
  return (
    <aside
      data-slot="sidebar"
      data-side={side}
      data-width={width}
      data-collapsed={collapsed ? 'true' : 'false'}
      data-sticky={sticky ? 'true' : undefined}
      className={cn(
        'flex shrink-0 flex-col overflow-y-auto overscroll-contain bg-[var(--ae-glass-card)] text-ink transition-[width] duration-250 ease-out [contain:layout_style] motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
        sticky &&
          'sticky top-[var(--ae-sidebar-offset,0px)] z-[var(--ae-z-sticky)] h-[calc(100dvh-var(--ae-sidebar-offset,0px))]',
        SIDE_BORDER_CLASSES[side],
        collapsed ? 'w-16' : WIDTH_CLASSES[width],
        className,
      )}
      {...props}
    >
      {children}
    </aside>
  );
}
