import { Slider as BaseSlider } from '@base-ui/react/slider';
import { cn } from '../../lib/cn';

export type SliderRootProps<
  Value extends number | readonly number[] = number | readonly number[],
> = BaseSlider.Root.Props<Value>;
export type SliderLabelProps = BaseSlider.Label.Props;
export type SliderValueProps = BaseSlider.Value.Props;
export type SliderControlProps = BaseSlider.Control.Props;
export type SliderTrackProps = BaseSlider.Track.Props;
export type SliderIndicatorProps = BaseSlider.Indicator.Props;
export type SliderThumbProps = BaseSlider.Thumb.Props;

const ROOT_CLASSES =
  'flex w-full min-w-0 flex-col gap-2 data-[orientation=vertical]:h-48 data-[orientation=vertical]:w-auto data-[orientation=vertical]:items-center data-[disabled]:opacity-60';

const LABEL_CLASSES = 'text-sm font-medium text-ink data-[disabled]:opacity-70';

const VALUE_CLASSES = 'text-sm font-medium tabular-nums text-ink-muted data-[disabled]:opacity-70';

const CONTROL_CLASSES =
  'relative flex w-full cursor-pointer touch-none items-center py-2.5 select-none data-[orientation=vertical]:h-full data-[orientation=vertical]:w-auto data-[orientation=vertical]:flex-col data-[orientation=vertical]:px-2.5 data-[orientation=vertical]:py-0 data-[disabled]:pointer-events-none data-[disabled]:cursor-not-allowed';

const TRACK_CLASSES =
  'relative h-2 w-full grow rounded-full border border-border bg-surface-elevated data-[orientation=vertical]:h-full data-[orientation=vertical]:w-2 data-[disabled]:opacity-60';

const INDICATOR_CLASSES =
  'rounded-full bg-accent data-[orientation=horizontal]:h-full data-[orientation=vertical]:w-full data-[disabled]:bg-ink-muted/60';

const THUMB_CLASSES =
  'size-4.5 rounded-full border-2 border-accent bg-surface shadow-sm outline-none transition-[transform,box-shadow,border-color] duration-150 ease-out hover:scale-105 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[dragging]:scale-110 data-[disabled]:pointer-events-none data-[disabled]:border-ink-muted data-[disabled]:bg-surface-elevated motion-reduce:transition-none';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function SliderRoot<
  Value extends number | readonly number[] = number | readonly number[],
>({ className, ...props }: SliderRootProps<Value>) {
  return <BaseSlider.Root className={mergeClassName(ROOT_CLASSES, className)} {...props} />;
}

function SliderLabel({ className, ...props }: SliderLabelProps) {
  return <BaseSlider.Label className={mergeClassName(LABEL_CLASSES, className)} {...props} />;
}

function SliderValue({ className, ...props }: SliderValueProps) {
  return <BaseSlider.Value className={mergeClassName(VALUE_CLASSES, className)} {...props} />;
}

function SliderControl({ className, ...props }: SliderControlProps) {
  return <BaseSlider.Control className={mergeClassName(CONTROL_CLASSES, className)} {...props} />;
}

function SliderTrack({ className, ...props }: SliderTrackProps) {
  return <BaseSlider.Track className={mergeClassName(TRACK_CLASSES, className)} {...props} />;
}

function SliderIndicator({ className, ...props }: SliderIndicatorProps) {
  return (
    <BaseSlider.Indicator className={mergeClassName(INDICATOR_CLASSES, className)} {...props} />
  );
}

function SliderThumb({ className, ...props }: SliderThumbProps) {
  return <BaseSlider.Thumb className={mergeClassName(THUMB_CLASSES, className)} {...props} />;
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
