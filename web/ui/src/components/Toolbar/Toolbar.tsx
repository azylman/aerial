import { Toolbar as BaseToolbar } from '@base-ui/react/toolbar';
import { cn, mergeClassName } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';
import {
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SEGMENT_PRESSED_CLASSES,
  CONTROL_SPECULAR_CLASS,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
} from '../../lib/styles/buttonStyles';

export type ToolbarRootProps = BaseToolbar.Root.Props;
export type ToolbarGroupProps = BaseToolbar.Group.Props;
export type ToolbarButtonProps = BaseToolbar.Button.Props;
export type ToolbarLinkProps = BaseToolbar.Link.Props;
export type ToolbarInputProps = BaseToolbar.Input.Props;
export type ToolbarSeparatorProps = BaseToolbar.Separator.Props;

const ROOT_CLASSES = cn(
  CONTROL_SPECULAR_CLASS,
  'flex min-w-0 items-center gap-1 rounded-full border border-[var(--ae-glass-toolbar-border)] bg-[image:var(--ae-glass-toolbar-bg)] px-2 py-1.5 text-ink shadow-[var(--ae-glass-toolbar-shadow)] backdrop-blur-[24px] backdrop-saturate-[185%] backdrop-brightness-105 data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[orientation=vertical]:rounded-2xl data-[disabled]:pointer-events-none',
);

const GROUP_CLASSES =
  'flex min-w-0 items-center gap-1 data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch';

const BUTTON_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
  CONTROL_SEGMENT_PRESSED_CLASSES,
  'h-8 gap-1.5 rounded-full border border-transparent bg-transparent px-3 text-sm font-medium whitespace-nowrap text-ink-muted transition-[background-color,border-color,color,opacity] duration-150 ease-out hover:bg-surface-muted hover:text-ink',
);

const LINK_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
  'h-8 gap-1.5 rounded-full border border-transparent px-3 text-sm font-medium whitespace-nowrap text-ink-muted no-underline transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-muted hover:text-ink',
);

const INPUT_CLASSES =
  'h-8 min-w-0 rounded-full border border-border bg-scrim px-3 text-sm text-ink placeholder:text-ink-muted transition-[border-color,background-color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const SEPARATOR_CLASSES =
  'shrink-0 bg-border data-[orientation=vertical]:mx-1 data-[orientation=vertical]:h-5 data-[orientation=vertical]:w-px data-[orientation=horizontal]:my-1 data-[orientation=horizontal]:h-px data-[orientation=horizontal]:w-full';

function ToolbarRoot({ className, onPointerMove, ...props }: ToolbarRootProps) {
  return (
    <BaseToolbar.Root
      onPointerMove={(event) => {
        if (!props.disabled) {
          handleSpecularPointerMove(event);
        }
        onPointerMove?.(event);
      }}
      className={mergeClassName(ROOT_CLASSES, className)}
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
