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
  left: 'border-r border-[var(--ae-border)]',
  right: 'border-l border-[var(--ae-border)]',
};

const WIDTH_CLASSES: Record<SidebarWidth, string> = {
  sm: 'w-56',
  md: 'w-64',
  lg: 'w-72',
};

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
        'flex shrink-0 flex-col overflow-y-auto overscroll-contain bg-[var(--ae-glass-card)] text-[var(--ae-ink)] transition-[width] duration-200 ease-out [contain:layout_style] motion-reduce:transition-none',
        sticky && 'sticky top-0 z-[var(--ae-z-sticky)] h-dvh',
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
