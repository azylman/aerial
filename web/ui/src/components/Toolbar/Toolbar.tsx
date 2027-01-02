import { createContext, useContext } from 'react';
import { Toolbar as BaseToolbar } from '@base-ui/react/toolbar';
import { cn, mergeClassName } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';
import {
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SEGMENT_PRESSED_CLASSES,
  CONTROL_SPECULAR_CLASS,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
  CONTROL_TOUCH_MANIPULATION_CLASSES,
} from '../../lib/styles/buttonStyles';

interface ToolbarContextValue {
  touchTarget: boolean;
}

const ToolbarContext = createContext<ToolbarContextValue>({ touchTarget: false });

export interface ToolbarRootProps extends BaseToolbar.Root.Props {
  touchTarget?: boolean;
}
export type ToolbarGroupProps = BaseToolbar.Group.Props;
export interface ToolbarButtonProps extends BaseToolbar.Button.Props {
  touchTarget?: boolean;
}
export interface ToolbarLinkProps extends BaseToolbar.Link.Props {
  touchTarget?: boolean;
}
export interface ToolbarInputProps extends BaseToolbar.Input.Props {
  touchTarget?: boolean;
}
export type ToolbarSeparatorProps = BaseToolbar.Separator.Props;

const ROOT_CLASSES = cn(
  CONTROL_SPECULAR_CLASS,
  'flex min-w-0 items-center gap-1 rounded-full border border-[var(--ae-glass-toolbar-border)] bg-[image:var(--ae-glass-toolbar-bg)] px-2 py-1.5 text-ink shadow-lg backdrop-blur-md data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[orientation=vertical]:rounded-lg data-[disabled]:pointer-events-none',
);

const GROUP_CLASSES =
  'flex min-w-0 items-center gap-1 data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch';

const TOUCH_TARGET_CONTROL_CLASSES = cn('min-h-12 min-w-12', CONTROL_TOUCH_MANIPULATION_CLASSES);

const COARSE_CONTROL_CLASSES = 'pointer-coarse:min-h-11 pointer-coarse:min-w-11';

const COARSE_INPUT_CLASSES = 'pointer-coarse:min-h-11';

const BUTTON_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
  CONTROL_SEGMENT_PRESSED_CLASSES,
  'h-8 gap-1.5 rounded-full border border-transparent bg-transparent px-3 text-xs font-medium whitespace-nowrap text-ink-muted transition-[background-color,border-color,color,opacity] ease-out hover:bg-surface-muted hover:text-ink [[data-motion=reduced]_&]:transition-none',
);

const LINK_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_TOOLBAR_FOCUS_RING_CLASSES,
  'h-8 gap-1.5 rounded-full border border-transparent px-3 text-xs font-medium whitespace-nowrap text-ink-muted no-underline transition-[background-color,color,opacity] ease-out hover:bg-surface-muted hover:text-ink [[data-motion=reduced]_&]:transition-none',
);

const INPUT_CLASSES =
  'h-8 min-w-0 rounded-full border border-border bg-scrim px-3 text-xs text-ink placeholder:text-ink-muted transition-[border-color,background-color,opacity] ease-out hover:border-accent-border focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring data-[disabled]:pointer-events-none data-[disabled]:opacity-50 pointer-coarse:text-base motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const SEPARATOR_CLASSES =
  'shrink-0 bg-border data-[orientation=vertical]:mx-1 data-[orientation=vertical]:h-5 data-[orientation=vertical]:w-px data-[orientation=horizontal]:my-1 data-[orientation=horizontal]:h-px data-[orientation=horizontal]:w-full';

function ToolbarRoot({
  touchTarget = false,
  className,
  onPointerMove,
  ...props
}: ToolbarRootProps) {
  return (
    <ToolbarContext.Provider value={{ touchTarget }}>
      <BaseToolbar.Root
        data-touch-target={touchTarget ? 'true' : undefined}
        onPointerMove={(event) => {
          if (!props.disabled) {
            handleSpecularPointerMove(event);
          }
          onPointerMove?.(event);
        }}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </ToolbarContext.Provider>
  );
}

function ToolbarGroup({ className, ...props }: ToolbarGroupProps) {
  return <BaseToolbar.Group className={mergeClassName(GROUP_CLASSES, className)} {...props} />;
}

function ToolbarButton({ touchTarget, className, ...props }: ToolbarButtonProps) {
  const ctx = useContext(ToolbarContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    BUTTON_CLASSES,
    resolvedTouchTarget ? TOUCH_TARGET_CONTROL_CLASSES : COARSE_CONTROL_CLASSES,
  );
  return (
    <BaseToolbar.Button
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToolbarLink({ touchTarget, className, ...props }: ToolbarLinkProps) {
  const ctx = useContext(ToolbarContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    LINK_CLASSES,
    resolvedTouchTarget ? TOUCH_TARGET_CONTROL_CLASSES : COARSE_CONTROL_CLASSES,
  );
  return (
    <BaseToolbar.Link
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ToolbarInput({ touchTarget, className, ...props }: ToolbarInputProps) {
  const ctx = useContext(ToolbarContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    INPUT_CLASSES,
    resolvedTouchTarget
      ? cn('min-h-12 text-base', CONTROL_TOUCH_MANIPULATION_CLASSES)
      : COARSE_INPUT_CLASSES,
  );
  return (
    <BaseToolbar.Input
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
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
