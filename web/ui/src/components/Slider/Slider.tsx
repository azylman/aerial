import { createContext, useContext } from 'react';
import { Slider as BaseSlider } from '@base-ui/react/slider';
import { cn, mergeClassName } from '../../lib/cn';
import {
  BAR_INDICATOR_SHEEN_CLASSES,
  BAR_LABEL_BASE_CLASSES,
  BAR_ROOT_BASE_CLASSES,
  BAR_TONE_GLOW_CLASSES,
  BAR_TRACK_BASE_CLASSES,
  BAR_TRACK_WELL_CLASSES,
  BAR_VALUE_BASE_CLASSES,
} from '../../lib/styles/barStyles';
import { CONTROL_TOUCH_TARGET_BASE_CLASSES } from '../../lib/styles/buttonStyles';

export type SliderSize = 'sm' | 'md';
export type SliderTone = 'accent' | 'danger';

interface SliderContextValue {
  size: SliderSize;
  tone: SliderTone;
  touchTarget: boolean;
}

const SliderContext = createContext<SliderContextValue>({
  size: 'md',
  tone: 'accent',
  touchTarget: false,
});

export interface SliderRootProps<
  Value extends number | readonly number[] = number | readonly number[],
> extends BaseSlider.Root.Props<Value> {
  size?: SliderSize;
  tone?: SliderTone;
  touchTarget?: boolean;
}
export type SliderLabelProps = BaseSlider.Label.Props;
export type SliderValueProps = BaseSlider.Value.Props;
export interface SliderControlProps extends BaseSlider.Control.Props {
  size?: SliderSize;
  touchTarget?: boolean;
}
export interface SliderTrackProps extends BaseSlider.Track.Props {
  size?: SliderSize;
}
export interface SliderIndicatorProps extends BaseSlider.Indicator.Props {
  tone?: SliderTone;
}
export interface SliderThumbProps extends BaseSlider.Thumb.Props {
  size?: SliderSize;
  touchTarget?: boolean;
}

const ROOT_CLASSES = cn(
  BAR_ROOT_BASE_CLASSES,
  'gap-2 data-[orientation=vertical]:h-48 data-[orientation=vertical]:w-auto data-[orientation=vertical]:items-center data-[disabled]:opacity-60',
);

const LABEL_CLASSES = cn(BAR_LABEL_BASE_CLASSES, 'text-sm data-[disabled]:opacity-70');

const VALUE_CLASSES = cn(BAR_VALUE_BASE_CLASSES, 'text-sm font-medium data-[disabled]:opacity-70');

const CONTROL_BASE_CLASSES =
  'relative flex w-full cursor-pointer touch-none items-center select-none data-[orientation=vertical]:h-full data-[orientation=vertical]:w-auto data-[orientation=vertical]:flex-col data-[orientation=vertical]:py-0 data-[disabled]:pointer-events-none data-[disabled]:cursor-not-allowed';

const CONTROL_SIZE_CLASSES: Record<SliderSize, string> = {
  sm: 'py-1.5 data-[orientation=vertical]:px-1.5',
  md: 'py-2.5 data-[orientation=vertical]:px-2.5',
};

const CONTROL_TOUCH_TARGET_CLASSES =
  'min-h-12 py-4 data-[orientation=vertical]:min-h-0 data-[orientation=vertical]:min-w-12 data-[orientation=vertical]:px-4 [-webkit-tap-highlight-color:transparent]';

const TRACK_BASE_CLASSES = cn(
  BAR_TRACK_BASE_CLASSES,
  BAR_TRACK_WELL_CLASSES,
  'grow data-[orientation=vertical]:h-full data-[disabled]:opacity-60',
);

const TRACK_SIZE_CLASSES: Record<SliderSize, string> = {
  sm: 'h-1.5 data-[orientation=vertical]:w-1.5',
  md: 'h-2 data-[orientation=vertical]:w-2',
};

const INDICATOR_BASE_CLASSES = cn(
  BAR_INDICATOR_SHEEN_CLASSES,
  'data-[orientation=horizontal]:h-full data-[orientation=vertical]:w-full data-[disabled]:bg-ink-subtle data-[disabled]:bg-none data-[disabled]:shadow-none',
);

const INDICATOR_TONE_CLASSES: Record<SliderTone, string> = {
  accent: BAR_TONE_GLOW_CLASSES.md.accent,
  danger: BAR_TONE_GLOW_CLASSES.md.danger,
};

const THUMB_BASE_CLASSES =
  'rounded-full border border-[var(--ae-control-slider-thumb-border)] bg-[var(--ae-control-slider-thumb-bg)] shadow-[var(--ae-control-slider-thumb-shadow)] backdrop-blur-[8px] backdrop-saturate-[180%] backdrop-brightness-110 outline-none transition-[scale,background-color,box-shadow,border-color] duration-250 ease-[var(--ae-ease-spring)] hover:scale-[1.08] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[dragging]:scale-[1.22] data-[dragging]:bg-[var(--ae-control-slider-thumb-bg-drag)] data-[dragging]:shadow-[var(--ae-control-slider-thumb-shadow-drag)] data-[disabled]:pointer-events-none data-[disabled]:border-ink-muted data-[disabled]:bg-surface-elevated data-[disabled]:shadow-none motion-reduce:transition-none motion-reduce:hover:scale-100 motion-reduce:data-[dragging]:scale-100';

const THUMB_TONE_CLASSES: Record<SliderTone, string> = {
  accent: 'focus-visible:ring-accent',
  danger: 'focus-visible:ring-danger',
};

const THUMB_SIZE_CLASSES: Record<SliderSize, string> = {
  sm: 'h-3.5 w-5',
  md: 'h-[18px] w-7',
};

const THUMB_TOUCH_TARGET_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'after:top-1/2 after:left-1/2 after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2',
);

function SliderRoot<
  Value extends number | readonly number[] = number | readonly number[],
>({ size = 'md', tone = 'accent', touchTarget = false, className, ...props }: SliderRootProps<Value>) {
  return (
    <SliderContext.Provider value={{ size, tone, touchTarget }}>
      <BaseSlider.Root
        data-size={size}
        data-tone={tone}
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </SliderContext.Provider>
  );
}

function SliderLabel({ className, ...props }: SliderLabelProps) {
  return <BaseSlider.Label className={mergeClassName(LABEL_CLASSES, className)} {...props} />;
}

function SliderValue({ className, ...props }: SliderValueProps) {
  return <BaseSlider.Value className={mergeClassName(VALUE_CLASSES, className)} {...props} />;
}

function SliderControl({ size, touchTarget, className, ...props }: SliderControlProps) {
  const ctx = useContext(SliderContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    CONTROL_BASE_CLASSES,
    CONTROL_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget && CONTROL_TOUCH_TARGET_CLASSES,
  );
  return (
    <BaseSlider.Control
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SliderTrack({ size, className, ...props }: SliderTrackProps) {
  const { size: inheritedSize } = useContext(SliderContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRACK_BASE_CLASSES, TRACK_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseSlider.Track
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SliderIndicator({ tone, className, ...props }: SliderIndicatorProps) {
  const { tone: inheritedTone } = useContext(SliderContext);
  const resolvedTone = tone ?? inheritedTone;
  const baseClasses = cn(INDICATOR_BASE_CLASSES, INDICATOR_TONE_CLASSES[resolvedTone]);
  return (
    <BaseSlider.Indicator
      data-tone={resolvedTone}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SliderThumb({ size, touchTarget, className, ...props }: SliderThumbProps) {
  const ctx = useContext(SliderContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    THUMB_BASE_CLASSES,
    THUMB_SIZE_CLASSES[resolvedSize],
    THUMB_TONE_CLASSES[ctx.tone],
    resolvedTouchTarget && THUMB_TOUCH_TARGET_CLASSES,
  );
  return (
    <BaseSlider.Thumb
      data-size={resolvedSize}
      data-tone={ctx.tone}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

export const Slider = {
  Root: SliderRoot,
  Label: SliderLabel,
  Value: SliderValue,
  Control: SliderControl,
  Track: SliderTrack,
  Indicator: SliderIndicator,
  Thumb: SliderThumb,
};
