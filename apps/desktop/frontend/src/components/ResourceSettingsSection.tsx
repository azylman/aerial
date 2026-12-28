import { useEffect, useState } from 'react';
import { Card, Field, Slider, Spinner, Toggle, ToggleGroup, cn } from '@aerial/ui';
import { useDesktopStore } from '../store/desktopStore';
import type { BuildConcurrencySettings, ResourceLimits } from '../types';

const DEFAULT_LIMITS: ResourceLimits = Object.freeze({
  min_cpus: 2,
  max_cpus: 8,
  min_memory_gib: 4,
  max_memory_gib: 16,
  host_cpus: 0,
  host_memory_gib: 0,
});

interface ResourceTier {
  readonly id: 'casual' | 'light-dev' | 'heavy';
  readonly label: string;
  readonly cpus: number;
  readonly memoryGib: number;
}

const RESOURCE_TIERS: readonly ResourceTier[] = Object.freeze([
  Object.freeze({ id: 'casual', label: 'Casual', cpus: 2, memoryGib: 8 }),
  Object.freeze({ id: 'light-dev', label: 'Light dev', cpus: 4, memoryGib: 12 }),
  Object.freeze({ id: 'heavy', label: 'Heavy', cpus: 8, memoryGib: 24 }),
]);

const CPU_TIER_STOPS: readonly number[] = Object.freeze([2, 4, 8]);
const MEM_TIER_STOPS: readonly number[] = Object.freeze([8, 12, 24]);

interface SliderTick {
  readonly value: number;
  readonly pct: number;
  readonly label: string;
}

function clampPct(value: number, min: number, max: number): number {
  if (max <= min) {
    return 0;
  }
  const raw = ((value - min) / (max - min)) * 100;
  return Math.max(0, Math.min(100, raw));
}

function buildSliderTicks(
  min: number,
  max: number,
  tierStops: readonly number[],
  formatLabel: (value: number) => string,
): readonly SliderTick[] {
  if (max <= min) {
    return [{ value: min, pct: 0, label: formatLabel(min) }];
  }

  const ticks: SliderTick[] = [{ value: min, pct: 0, label: formatLabel(min) }];
  let lastPct = 0;

  for (const stop of tierStops) {
    if (stop <= min || stop >= max) {
      continue;
    }
    const pct = clampPct(stop, min, max);
    if (pct - lastPct >= 10 && 100 - pct >= 10) {
      ticks.push({ value: stop, pct, label: formatLabel(stop) });
      lastPct = pct;
    }
  }

  ticks.push({ value: max, pct: 100, label: formatLabel(max) });
  return ticks;
}

function buildZoneGradient(min: number, max: number, lightDevStop: number, heavyStop: number): string {
  const z1 = clampPct(lightDevStop, min, max).toFixed(2);
  const z2 = clampPct(heavyStop, min, max).toFixed(2);
  return `linear-gradient(to right, rgb(var(--ae-ok-rgb) / 0.24) 0% ${z1}%, rgb(var(--ae-accent-rgb) / 0.24) ${z1}% ${z2}%, rgb(var(--ae-info-rgb) / 0.24) ${z2}% 100%)`;
}

const PERFORMANCE_ICON = (
  <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <path
      d="M12 14L16 10M4.93 19.07A10 10 0 1 1 19.07 19.07"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const CONCURRENCY_ICON = (
  <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <path
      d="M4 6H20M4 12H20M4 18H20"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

type ConcurrencyViewState =
  | { readonly kind: 'loading' }
  | { readonly kind: 'unavailable' }
  | {
      readonly kind: 'ready';
      readonly settings: BuildConcurrencySettings;
      readonly saving: boolean;
      readonly error: string | null;
    };

export interface ResourceSettingsSectionProps {
  readonly onSetVMResources: (cpus: number, memoryGib: number) => void;
  readonly onGetBuildConcurrency: () => Promise<BuildConcurrencySettings>;
  readonly onSetBuildConcurrency: (maxActiveChunks: number) => Promise<BuildConcurrencySettings>;
}

export function ResourceSettingsSection({
  onSetVMResources,
  onGetBuildConcurrency,
  onSetBuildConcurrency,
}: ResourceSettingsSectionProps) {
  const supportsResourceProfile = useDesktopStore((s) => s.supportsResourceProfile);
  const vmResources = useDesktopStore((s) => s.vmResources);
  const resourceLimits = useDesktopStore((s) => s.resourceLimits);
  const busyAction = useDesktopStore((s) => s.busyAction);
  const isRunning = useDesktopStore((s) => s.status.state === 'running');
  const runningCpus = useDesktopStore((s) => s.status.cpus);
  const runningMemoryGib = useDesktopStore((s) => s.status.memory_gib);

  const limits = resourceLimits ?? DEFAULT_LIMITS;
  const isBusy = busyAction !== null;

  const [changedWhileRunning, setChangedWhileRunning] = useState(false);
  const [draftCpus, setDraftCpus] = useState<number | null>(null);
  const [draftMemoryGib, setDraftMemoryGib] = useState<number | null>(null);

  const [concurrencyState, setConcurrencyState] = useState<ConcurrencyViewState>({
    kind: 'loading',
  });
  const [draftChunks, setDraftChunks] = useState<number | null>(null);

  useEffect(() => {
    let active = true;
    void onGetBuildConcurrency()
      .then((settings) => {
        if (!active) return;
        if (!settings.available) {
          setConcurrencyState({ kind: 'unavailable' });
          return;
        }
        setConcurrencyState({
          kind: 'ready',
          settings,
          saving: false,
          error: null,
        });
      })
      .catch(() => {
        if (active) {
          setConcurrencyState({ kind: 'unavailable' });
        }
      });
    return () => {
      active = false;
    };
  }, [onGetBuildConcurrency]);

  const activeCpus = draftCpus ?? vmResources.cpus;
  const activeMemoryGib = draftMemoryGib ?? vmResources.memory_gib;

  const cpuSliderDisabled = isBusy || limits.min_cpus >= limits.max_cpus;
  const memSliderDisabled = isBusy || limits.min_memory_gib >= limits.max_memory_gib;

  const cpuSliderMax = Math.max(limits.min_cpus + 1, limits.max_cpus);
  const memSliderMax = Math.max(limits.min_memory_gib + 1, limits.max_memory_gib);

  const cpuZoneBackground = buildZoneGradient(limits.min_cpus, limits.max_cpus, 4, 8);
  const memZoneBackground = buildZoneGradient(limits.min_memory_gib, limits.max_memory_gib, 12, 24);

  const cpuTicks = buildSliderTicks(limits.min_cpus, limits.max_cpus, CPU_TIER_STOPS, (v) => `${v}`);
  const memTicks = buildSliderTicks(
    limits.min_memory_gib,
    limits.max_memory_gib,
    MEM_TIER_STOPS,
    (v) => `${v}G`,
  );

  const cpuPips = CPU_TIER_STOPS.filter((s) => s > limits.min_cpus && s < limits.max_cpus).map((s) => ({
    value: s,
    pct: clampPct(s, limits.min_cpus, limits.max_cpus),
  }));
  const memPips = MEM_TIER_STOPS.filter(
    (s) => s > limits.min_memory_gib && s < limits.max_memory_gib,
  ).map((s) => ({
    value: s,
    pct: clampPct(s, limits.min_memory_gib, limits.max_memory_gib),
  }));

  const hasReportedSpecs = runningCpus !== undefined && runningMemoryGib !== undefined;
  const specMismatch =
    hasReportedSpecs &&
    (runningCpus !== vmResources.cpus || runningMemoryGib !== vmResources.memory_gib);
  const showRestartHint = isRunning && (hasReportedSpecs ? specMismatch : changedWhileRunning);

  const activeTierId = RESOURCE_TIERS.find(
    (tier) => tier.cpus === activeCpus && tier.memoryGib === activeMemoryGib,
  )?.id;
  const presetValue = activeTierId ? [activeTierId] : [];

  function handleSelectTier(tier: ResourceTier) {
    setDraftCpus(null);
    setDraftMemoryGib(null);
    if (tier.cpus === vmResources.cpus && tier.memoryGib === vmResources.memory_gib) {
      return;
    }
    if (isRunning) {
      setChangedWhileRunning(true);
    }
    onSetVMResources(tier.cpus, tier.memoryGib);
  }

  function handleCommitVMResources(nextCpus: number, nextMem: number) {
    setDraftCpus(null);
    setDraftMemoryGib(null);
    if (nextCpus === vmResources.cpus && nextMem === vmResources.memory_gib) {
      return;
    }
    if (isRunning) {
      setChangedWhileRunning(true);
    }
    onSetVMResources(nextCpus, nextMem);
  }

  async function handleCommitBuildConcurrency(target: number) {
    if (concurrencyState.kind !== 'ready') {
      return;
    }
    setDraftChunks(null);
    if (target === concurrencyState.settings.max_active_chunks) {
      return;
    }
    const prev = concurrencyState.settings;
    setConcurrencyState({
      kind: 'ready',
      settings: prev,
      saving: true,
      error: null,
    });
    try {
      const updated = await onSetBuildConcurrency(target);
      setConcurrencyState({
        kind: 'ready',
        settings: updated,
        saving: false,
        error: null,
      });
    } catch (err: unknown) {
      setConcurrencyState({
        kind: 'ready',
        settings: prev,
        saving: false,
        error: err instanceof Error ? err.message : 'Failed to update build concurrency',
      });
    }
  }

  const concurrencyMin = concurrencyState.kind === 'ready' ? concurrencyState.settings.min : 1;
  const concurrencyMax = Math.max(
    concurrencyMin + 1,
    concurrencyState.kind === 'ready' ? concurrencyState.settings.max : 6,
  );
  const concurrencyValue =
    concurrencyState.kind === 'ready'
      ? (draftChunks ?? concurrencyState.settings.max_active_chunks)
      : 1;
  const concurrencyDisabled =
    isBusy || concurrencyState.kind !== 'ready' || concurrencyState.saving;

  return (
    <section className="flex flex-col gap-1.5" aria-label="Performance">
      <h2 className="m-0 px-1 text-xs font-semibold text-ink-muted">Performance</h2>
      <Card
        variant="glass"
        size="sm"
        className="gap-0 overflow-hidden rounded-[10px] border-[0.5px] p-0"
      >
        {supportsResourceProfile ? (
          <div className="flex min-w-0 flex-col items-stretch gap-2.5 px-3.5 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span
                  className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-info-rgb)/0.18)] text-info"
                  aria-hidden="true"
                >
                  {PERFORMANCE_ICON}
                </span>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="text-[13px] font-medium text-ink">Resource Profile</span>
                  <span className="text-[11px] leading-[1.4] text-ink-muted tabular-nums">
                    {limits.host_cpus > 0 && limits.host_memory_gib > 0
                      ? `Host: ${limits.host_cpus} cores · ${limits.host_memory_gib} GB`
                      : 'Choose how much CPU and memory Aerial uses on this machine.'}
                  </span>
                </div>
              </div>
              <ToggleGroup
                variant="segmented"
                size="sm"
                aria-label="Resource presets"
                value={presetValue}
                onValueChange={(nextValues) => {
                  const nextId = nextValues[0];
                  if (!nextId) return;
                  const tier = RESOURCE_TIERS.find((t) => t.id === nextId);
                  if (tier) {
                    handleSelectTier(tier);
                  }
                }}
                className="shrink-0 rounded-[7px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-segmented-track)] p-0.5"
              >
                {RESOURCE_TIERS.map((tier) => {
                  const disabled =
                    isBusy ||
                    tier.cpus > limits.max_cpus ||
                    tier.cpus < limits.min_cpus ||
                    tier.memoryGib > limits.max_memory_gib ||
                    tier.memoryGib < limits.min_memory_gib;
                  return (
                    <Toggle
                      key={tier.id}
                      value={tier.id}
                      disabled={disabled}
                      className="h-auto rounded-[5px] border-0 px-2 py-1 text-[11px] leading-[1.2] font-medium text-ink-muted hover:bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] hover:text-ink data-[pressed]:border-0 data-[pressed]:bg-[var(--ae-segmented-active-bg)] data-[pressed]:font-semibold data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-segmented-active-shadow)] motion-safe:active:not-disabled:scale-[0.97] data-[disabled]:opacity-42"
                    >
                      {tier.label}
                    </Toggle>
                  );
                })}
              </ToggleGroup>
            </div>

            <div className="flex flex-col gap-3 pt-0.5">
              <Slider.Root
                min={limits.min_cpus}
                max={cpuSliderMax}
                step={1}
                value={activeCpus}
                disabled={cpuSliderDisabled}
                onValueChange={(nextValue) => {
                  setDraftCpus(nextValue);
                }}
                onValueCommitted={(nextValue) => {
                  handleCommitVMResources(nextValue, vmResources.memory_gib);
                }}
                className="gap-[5px] data-[disabled]:opacity-100"
              >
                <div className="flex items-center justify-between gap-2">
                  <Slider.Label className="text-xs font-medium text-ink data-[disabled]:opacity-100">
                    CPU cores
                  </Slider.Label>
                  <Slider.Value className="shrink-0 text-xs font-semibold text-ink tabular-nums data-[disabled]:opacity-100">
                    {(_, values) => {
                      const val = values[0] ?? activeCpus;
                      return `${val} ${val === 1 ? 'core' : 'cores'}`;
                    }}
                  </Slider.Value>
                </div>
                <Slider.Control className="h-[18px] py-0 data-[disabled]:opacity-45">
                  <Slider.Track
                    className="h-1.5 border-[0.5px] border-[var(--ae-glass-hairline)] bg-transparent data-[disabled]:opacity-100"
                    style={{ background: cpuZoneBackground }}
                  >
                    <Slider.Indicator className="rounded-l-full bg-[rgb(var(--ae-accent-rgb)/0.72)] data-[disabled]:bg-[rgb(var(--ae-accent-rgb)/0.72)]" />
                    {cpuPips.map((pip) => (
                      <span
                        key={pip.value}
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-y-0 w-px bg-[rgb(var(--ae-ink-rgb)/0.35)]"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                    <Slider.Thumb
                      id="vm-cpu-slider"
                      getAriaValueText={(_, value) => `${value} ${value === 1 ? 'core' : 'cores'}`}
                      className="size-3.5 border-[1.5px] border-accent bg-surface shadow-[0_1px_3px_rgb(0_0_0/0.32)] dark:bg-ink"
                    />
                  </Slider.Track>
                </Slider.Control>
                <div className="relative -mt-0.5 h-3.5 tabular-nums" aria-hidden="true">
                  {cpuTicks.map((tick) => (
                    <span
                      key={tick.value}
                      className="absolute top-0 -translate-x-1/2 text-[10px] font-medium leading-[1.2] whitespace-nowrap text-ink-muted data-[active=true]:font-semibold data-[active=true]:text-ink data-[edge=end]:translate-x-0 data-[edge=start]:translate-x-0"
                      data-edge={tick.pct === 0 ? 'start' : tick.pct === 100 ? 'end' : undefined}
                      data-active={tick.value === activeCpus ? 'true' : undefined}
                      style={
                        tick.pct === 0
                          ? { left: '0%' }
                          : tick.pct === 100
                            ? { right: '0%' }
                            : { left: `${tick.pct}%` }
                      }
                    >
                      {tick.label}
                    </span>
                  ))}
                </div>
              </Slider.Root>

              <Slider.Root
                min={limits.min_memory_gib}
                max={memSliderMax}
                step={1}
                value={activeMemoryGib}
                disabled={memSliderDisabled}
                onValueChange={(nextValue) => {
                  setDraftMemoryGib(nextValue);
                }}
                onValueCommitted={(nextValue) => {
                  handleCommitVMResources(vmResources.cpus, nextValue);
                }}
                className="gap-[5px] data-[disabled]:opacity-100"
              >
                <div className="flex items-center justify-between gap-2">
                  <Slider.Label className="text-xs font-medium text-ink data-[disabled]:opacity-100">
                    Memory
                  </Slider.Label>
                  <Slider.Value className="shrink-0 text-xs font-semibold text-ink tabular-nums data-[disabled]:opacity-100">
                    {(_, values) => `${values[0] ?? activeMemoryGib} GB`}
                  </Slider.Value>
                </div>
                <Slider.Control className="h-[18px] py-0 data-[disabled]:opacity-45">
                  <Slider.Track
                    className="h-1.5 border-[0.5px] border-[var(--ae-glass-hairline)] bg-transparent data-[disabled]:opacity-100"
                    style={{ background: memZoneBackground }}
                  >
                    <Slider.Indicator className="rounded-l-full bg-[rgb(var(--ae-accent-rgb)/0.72)] data-[disabled]:bg-[rgb(var(--ae-accent-rgb)/0.72)]" />
                    {memPips.map((pip) => (
                      <span
                        key={pip.value}
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-y-0 w-px bg-[rgb(var(--ae-ink-rgb)/0.35)]"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                    <Slider.Thumb
                      id="vm-memory-slider"
                      getAriaValueText={(_, value) => `${value} GB`}
                      className="size-3.5 border-[1.5px] border-accent bg-surface shadow-[0_1px_3px_rgb(0_0_0/0.32)] dark:bg-ink"
                    />
                  </Slider.Track>
                </Slider.Control>
                <div className="relative -mt-0.5 h-3.5 tabular-nums" aria-hidden="true">
                  {memTicks.map((tick) => (
                    <span
                      key={tick.value}
                      className="absolute top-0 -translate-x-1/2 text-[10px] font-medium leading-[1.2] whitespace-nowrap text-ink-muted data-[active=true]:font-semibold data-[active=true]:text-ink data-[edge=end]:translate-x-0 data-[edge=start]:translate-x-0"
                      data-edge={tick.pct === 0 ? 'start' : tick.pct === 100 ? 'end' : undefined}
                      data-active={tick.value === activeMemoryGib ? 'true' : undefined}
                      style={
                        tick.pct === 0
                          ? { left: '0%' }
                          : tick.pct === 100
                            ? { right: '0%' }
                            : { left: `${tick.pct}%` }
                      }
                    >
                      {tick.label}
                    </span>
                  ))}
                </div>
              </Slider.Root>
            </div>

            <p className="m-0 text-[11px] leading-[1.35] text-ink-muted">
              Click a tier to snap both, or drag either bar.
            </p>

            {showRestartHint ? (
              <p className="m-0 text-[11px] leading-[1.4] text-warn" role="note">
                Restart Aerial to apply the new resource allocation.
              </p>
            ) : null}
          </div>
        ) : null}

        <Field.Root
          size="sm"
          disabled={concurrencyDisabled}
          className={cn(
            'flex min-w-0 flex-col items-stretch gap-2.5 px-3.5 py-2.5',
            supportsResourceProfile && 'border-t-[0.5px] border-[var(--ae-glass-hairline)]',
          )}
        >
          <Slider.Root
            min={concurrencyMin}
            max={concurrencyMax}
            step={1}
            value={concurrencyValue}
            disabled={concurrencyDisabled}
            onValueChange={(nextValue) => {
              setDraftChunks(nextValue);
            }}
            onValueCommitted={(nextValue) => {
              void handleCommitBuildConcurrency(nextValue);
            }}
            className="gap-2.5 data-[disabled]:opacity-100"
          >
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span
                className="inline-flex size-[22px] shrink-0 items-center justify-center rounded-md bg-[rgb(var(--ae-accent-rgb)/0.18)] text-accent"
                aria-hidden="true"
              >
                {CONCURRENCY_ICON}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <div className="flex items-center justify-between gap-2">
                  <Slider.Label className="text-[13px] font-medium text-ink data-[disabled]:opacity-100">
                    Max parallel chunks per build
                  </Slider.Label>
                  {concurrencyState.kind === 'ready' ? (
                    <Slider.Value className="shrink-0 text-xs font-semibold text-ink tabular-nums data-[disabled]:opacity-100">
                      {(_, values) => {
                        const val = values[0] ?? concurrencyValue;
                        return `${val} ${val === 1 ? 'chunk' : 'chunks'}`;
                      }}
                    </Slider.Value>
                  ) : concurrencyState.kind === 'loading' ? (
                    <Spinner size="xs" label="Loading..." srOnly={false} />
                  ) : (
                    <span className="shrink-0 text-xs font-semibold text-ink tabular-nums">
                      Unavailable
                    </span>
                  )}
                </div>
                <Field.Description className="text-[11px] leading-[1.4] text-ink-muted">
                  {concurrencyState.kind === 'unavailable'
                    ? 'Start Aerial and complete setup to configure build concurrency.'
                    : 'Applies within ~1 min (no restart needed).'}
                </Field.Description>
              </div>
            </div>

            <Slider.Control className="h-[18px] py-0 data-[disabled]:opacity-45">
              <Slider.Track className="h-1.5 border-[0.5px] border-[var(--ae-glass-hairline)] bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] data-[disabled]:opacity-100">
                <Slider.Indicator className="bg-accent data-[disabled]:bg-accent" />
                <Slider.Thumb
                  id="build-concurrency-slider"
                  getAriaValueText={(_, value) => `${value} ${value === 1 ? 'chunk' : 'chunks'}`}
                  className="size-3.5 border-[1.5px] border-accent bg-surface shadow-[0_1px_3px_rgb(0_0_0/0.32)] dark:bg-ink"
                />
              </Slider.Track>
            </Slider.Control>
          </Slider.Root>

          {concurrencyState.kind === 'ready' && concurrencyState.saving ? (
            <p className="m-0 inline-flex items-center gap-1.5 text-[11px] text-ink-muted" role="status">
              <Spinner size="xs" />
              <span>Saving build concurrency...</span>
            </p>
          ) : null}
          {concurrencyState.kind === 'ready' && concurrencyState.error ? (
            <Field.Error match className="m-0 text-[11px] font-normal text-danger" role="alert">
              {concurrencyState.error}
            </Field.Error>
          ) : null}
        </Field.Root>
      </Card>
    </section>
  );
}
