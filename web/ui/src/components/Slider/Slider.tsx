import { createContext, useContext } from 'react';
import { Slider as BaseSlider } from '@base-ui/react/slider';
import { cn } from '../../lib/cn';

export type SliderSize = 'sm' | 'md' | 'touch';
export type SliderTone = 'accent' | 'danger';
export type SliderTrackVariant = 'default' | 'transparent';

const SliderSizeContext = createContext<SliderSize>('md');
const SliderToneContext = createContext<SliderTone>('accent');

export interface SliderRootProps<
  Value extends number | readonly number[] = number | readonly number[],
> extends BaseSlider.Root.Props<Value> {
  size?: SliderSize;
  tone?: SliderTone;
}
export type SliderLabelProps = BaseSlider.Label.Props;
export type SliderValueProps = BaseSlider.Value.Props;
export interface SliderControlProps extends BaseSlider.Control.Props {
  size?: SliderSize;
}
export interface SliderTrackProps extends BaseSlider.Track.Props {
  size?: SliderSize;
  variant?: SliderTrackVariant;
}
export interface SliderIndicatorProps extends BaseSlider.Indicator.Props {
  tone?: SliderTone;
}
export interface SliderThumbProps extends BaseSlider.Thumb.Props {
  size?: SliderSize;
}

const ROOT_CLASSES =
  'flex w-full min-w-0 flex-col gap-2 data-[orientation=vertical]:h-48 data-[orientation=vertical]:w-auto data-[orientation=vertical]:items-center data-[disabled]:opacity-60';

const LABEL_CLASSES = 'text-sm font-medium text-ink data-[disabled]:opacity-70';

const VALUE_CLASSES = 'text-sm font-medium tabular-nums text-ink-muted data-[disabled]:opacity-70';

const CONTROL_BASE_CLASSES =
  'relative flex w-full cursor-pointer touch-none items-center select-none data-[orientation=vertical]:h-full data-[orientation=vertical]:w-auto data-[orientation=vertical]:flex-col data-[orientation=vertical]:py-0 data-[disabled]:pointer-events-none data-[disabled]:cursor-not-allowed';

const CONTROL_SIZE_CLASSES: Record<SliderSize, string> = {
  sm: 'py-1.5 data-[orientation=vertical]:px-1.5',
  md: 'py-2.5 data-[orientation=vertical]:px-2.5',
  touch:
    'min-h-12 py-4 data-[orientation=vertical]:min-h-0 data-[orientation=vertical]:min-w-12 data-[orientation=vertical]:px-4 [-webkit-tap-highlight-color:transparent]',
};

const TRACK_BASE_CLASSES =
  'relative w-full grow rounded-full data-[orientation=vertical]:h-full data-[disabled]:opacity-60';

const TRACK_VARIANT_CLASSES: Record<SliderTrackVariant, string> = {
  default:
    'border border-[var(--ae-control-well-border)] bg-[var(--ae-control-well-bg)] shadow-[var(--ae-control-well-shadow)]',
  transparent: 'bg-transparent',
};

const TRACK_SIZE_CLASSES: Record<SliderSize, string> = {
  sm: 'h-1.5 data-[orientation=vertical]:w-1.5',
  md: 'h-2 data-[orientation=vertical]:w-2',
  touch: 'h-3 data-[orientation=vertical]:w-3',
};

const INDICATOR_BASE_CLASSES =
  'rounded-full bg-[image:var(--ae-control-fill-sheen)] data-[orientation=horizontal]:h-full data-[orientation=vertical]:w-full data-[disabled]:bg-ink-subtle data-[disabled]:bg-none data-[disabled]:shadow-none';

const INDICATOR_TONE_CLASSES: Record<SliderTone, string> = {
  accent:
    'bg-accent shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))]',
  danger:
    'bg-danger shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-alpha))]',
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
  touch: 'h-7 w-10 [-webkit-tap-highlight-color:transparent]',
};

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function SliderRoot<
  Value extends number | readonly number[] = number | readonly number[],
>({ size = 'md', tone = 'accent', className, ...props }: SliderRootProps<Value>) {
  return (
    <SliderSizeContext.Provider value={size}>
      <SliderToneContext.Provider value={tone}>
        <BaseSlider.Root
          data-size={size}
          data-tone={tone}
          className={mergeClassName(ROOT_CLASSES, className)}
          {...props}
        />
      </SliderToneContext.Provider>
    </SliderSizeContext.Provider>
  );
}

function SliderLabel({ className, ...props }: SliderLabelProps) {
  return <BaseSlider.Label className={mergeClassName(LABEL_CLASSES, className)} {...props} />;
}

function SliderValue({ className, ...props }: SliderValueProps) {
  return <BaseSlider.Value className={mergeClassName(VALUE_CLASSES, className)} {...props} />;
}

function SliderControl({ size, className, ...props }: SliderControlProps) {
  const inheritedSize = useContext(SliderSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(CONTROL_BASE_CLASSES, CONTROL_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseSlider.Control
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SliderTrack({ size, variant = 'default', className, ...props }: SliderTrackProps) {
  const inheritedSize = useContext(SliderSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(
    TRACK_BASE_CLASSES,
    TRACK_VARIANT_CLASSES[variant],
    TRACK_SIZE_CLASSES[resolvedSize],
  );
  return (
    <BaseSlider.Track
      data-size={resolvedSize}
      data-variant={variant}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function SliderIndicator({ tone, className, ...props }: SliderIndicatorProps) {
  const inheritedTone = useContext(SliderToneContext);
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

function SliderThumb({ size, className, ...props }: SliderThumbProps) {
  const inheritedSize = useContext(SliderSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const tone = useContext(SliderToneContext);
  const baseClasses = cn(
    THUMB_BASE_CLASSES,
    THUMB_SIZE_CLASSES[resolvedSize],
    THUMB_TONE_CLASSES[tone],
  );
  return (
    <BaseSlider.Thumb
      data-size={resolvedSize}
      data-tone={tone}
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
