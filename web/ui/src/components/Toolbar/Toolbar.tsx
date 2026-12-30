import { Toolbar as BaseToolbar } from '@base-ui/react/toolbar';
import { cn } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';

export type ToolbarVariant = 'glass' | 'plain';
export interface ToolbarRootProps extends BaseToolbar.Root.Props {
  variant?: ToolbarVariant;
}
export type ToolbarGroupProps = BaseToolbar.Group.Props;
export type ToolbarButtonProps = BaseToolbar.Button.Props;
export type ToolbarLinkProps = BaseToolbar.Link.Props;
export type ToolbarInputProps = BaseToolbar.Input.Props;
export type ToolbarSeparatorProps = BaseToolbar.Separator.Props;

const ROOT_BASE_CLASSES =
  'flex min-w-0 items-center gap-1 text-ink data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[disabled]:pointer-events-none';

const ROOT_VARIANT_CLASSES: Record<ToolbarVariant, string> = {
  glass:
    'ae-glass-specular rounded-full border border-[var(--ae-glass-toolbar-border)] bg-[image:var(--ae-glass-toolbar-bg)] px-2 py-1.5 shadow-[var(--ae-glass-toolbar-shadow)] backdrop-blur-[24px] backdrop-saturate-[185%] backdrop-brightness-105 data-[orientation=vertical]:rounded-2xl',
  plain: '',
};

const GROUP_CLASSES =
  'flex min-w-0 items-center gap-1 data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch';

const BUTTON_CLASSES =
  'inline-flex h-8 shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-full border border-transparent bg-transparent px-3 text-sm font-medium whitespace-nowrap text-ink-muted select-none transition-[background-color,border-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated/70 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-surface data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)] data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const LINK_CLASSES =
  'inline-flex h-8 shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-full border border-transparent px-3 text-sm font-medium whitespace-nowrap text-ink-muted no-underline transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated/70 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-1 focus-visible:ring-offset-surface data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const INPUT_CLASSES =
  'h-8 min-w-0 rounded-full border border-border bg-canvas/80 px-3 text-sm text-ink placeholder:text-ink-muted transition-[border-color,background-color,opacity] duration-150 ease-out hover:border-accent/50 focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/40 data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const SEPARATOR_CLASSES =
  'shrink-0 bg-border data-[orientation=vertical]:mx-1 data-[orientation=vertical]:h-5 data-[orientation=vertical]:w-px data-[orientation=horizontal]:my-1 data-[orientation=horizontal]:h-px data-[orientation=horizontal]:w-full';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function ToolbarRoot({ variant = 'glass', className, onPointerMove, ...props }: ToolbarRootProps) {
  const baseClasses = cn(ROOT_BASE_CLASSES, ROOT_VARIANT_CLASSES[variant]);
  return (
    <BaseToolbar.Root
      data-variant={variant}
      onPointerMove={(event) => {
        if (variant === 'glass' && !props.disabled) {
          handleSpecularPointerMove(event);
        }
        onPointerMove?.(event);
      }}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToolbarGroup({ className, ...props }: ToolbarGroupProps) {
  return <BaseToolbar.Group className={mergeClassName(GROUP_CLASSES, className)} {...props} />;
}

function ToolbarButton({ className, ...props }: ToolbarButtonProps) {
  return <BaseToolbar.Button className={mergeClassName(BUTTON_CLASSES, className)} {...props} />;
}

function ToolbarLink({ className, ...props }: ToolbarLinkProps) {
  return <BaseToolbar.Link className={mergeClassName(LINK_CLASSES, className)} {...props} />;
}

function ToolbarInput({ className, ...props }: ToolbarInputProps) {
  return <BaseToolbar.Input className={mergeClassName(INPUT_CLASSES, className)} {...props} />;
}

function ToolbarSeparator({ className, ...props }: ToolbarSeparatorProps) {
  return (
    <BaseToolbar.Separator className={mergeClassName(SEPARATOR_CLASSES, className)} {...props} />
  );
}

export const Toolbar = {
  Root: ToolbarRoot,
  Group: ToolbarGroup,
  Button: ToolbarButton,
  Link: ToolbarLink,
  Input: ToolbarInput,
  Separator: ToolbarSeparator,
};
