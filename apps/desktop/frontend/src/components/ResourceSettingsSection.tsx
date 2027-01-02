import { useEffect, useState } from 'react';
import { Card, Field, Heading, Icon, IconBadge, Separator, Slider, Spinner, Text, Toggle, ToggleGroup } from '@aerial/ui';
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

const PERFORMANCE_ICON = <Icon name="gauge" size={13} />;

const CONCURRENCY_ICON = <Icon name="menu" size={13} />;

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
      <div className="px-1">
        <Heading level={2} size="xs" tone="muted">
          Performance
        </Heading>
      </div>
      <Card padding="none">
        {supportsResourceProfile ? (
          <div className="flex min-w-0 flex-col items-stretch gap-2.5 px-3.5 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <IconBadge tone="info" size="sm" aria-hidden="true">
                  {PERFORMANCE_ICON}
                </IconBadge>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <Text as="span" size="sm" weight="medium">
                    Resource Profile
                  </Text>
                  <Text as="span" size="xs" tone="muted" tabular className="break-words">
                    {limits.host_cpus > 0 && limits.host_memory_gib > 0
                      ? `Host: ${limits.host_cpus} cores · ${limits.host_memory_gib} GB`
                      : 'Choose how much CPU and memory Aerial uses on this machine.'}
                  </Text>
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
                className="max-w-full shrink-0 flex-wrap"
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
                    >
                      {tier.label}
                    </Toggle>
                  );
                })}
              </ToggleGroup>
            </div>

            <div className="flex flex-col gap-3 pt-0.5">
              <Slider.Root
                size="sm"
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
                className="gap-1.5"
              >
                <div className="flex min-w-0 items-center justify-between gap-2">
                  <Slider.Label className="min-w-0 truncate">CPU cores</Slider.Label>
                  <Slider.Value className="shrink-0">
                    {(_, values) => {
                      const val = values[0] ?? activeCpus;
                      return `${val} ${val === 1 ? 'core' : 'cores'}`;
                    }}
                  </Slider.Value>
                </div>
                <Slider.Control>
                  <Slider.Track>
                    <Slider.Indicator />
                    {cpuPips.map((pip) => (
                      <span
                        key={pip.value}
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-y-0 w-px bg-ink-subtle"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                    <Slider.Thumb
                      id="vm-cpu-slider"
                      aria-describedby={showRestartHint ? 'vm-resource-restart-hint' : undefined}
                      getAriaValueText={(_, value) => `${value} ${value === 1 ? 'core' : 'cores'}`}
                    />
                  </Slider.Track>
                </Slider.Control>
                <div className="relative -mt-0.5 min-h-4" aria-hidden="true">
                  {cpuTicks.map((tick) => (
                    <span
                      key={tick.value}
                      data-edge={tick.pct === 0 ? 'start' : tick.pct === 100 ? 'end' : undefined}
                      className="absolute top-0 -translate-x-1/2 whitespace-nowrap data-[edge=end]:translate-x-0 data-[edge=start]:translate-x-0"
                      style={
                        tick.pct === 0
                          ? { left: '0%' }
                          : tick.pct === 100
                            ? { right: '0%' }
                            : { left: `${tick.pct}%` }
                      }
                    >
                      <Text
                        as="span"
                        size="xs"
                        weight={tick.value === activeCpus ? 'semibold' : 'medium'}
                        tone={tick.value === activeCpus ? 'default' : 'muted'}
                        tabular
                        data-active={tick.value === activeCpus ? 'true' : undefined}
                      >
                        {tick.label}
                      </Text>
                    </span>
                  ))}
                </div>
              </Slider.Root>

              <Slider.Root
                size="sm"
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
                className="gap-1.5"
              >
                <div className="flex min-w-0 items-center justify-between gap-2">
                  <Slider.Label className="min-w-0 truncate">Memory</Slider.Label>
                  <Slider.Value className="shrink-0">
                    {(_, values) => `${values[0] ?? activeMemoryGib} GB`}
                  </Slider.Value>
                </div>
                <Slider.Control>
                  <Slider.Track>
                    <Slider.Indicator />
                    {memPips.map((pip) => (
                      <span
                        key={pip.value}
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-y-0 w-px bg-ink-subtle"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                    <Slider.Thumb
                      id="vm-memory-slider"
                      aria-describedby={showRestartHint ? 'vm-resource-restart-hint' : undefined}
                      getAriaValueText={(_, value) => `${value} GB`}
                    />
                  </Slider.Track>
                </Slider.Control>
                <div className="relative -mt-0.5 min-h-4" aria-hidden="true">
                  {memTicks.map((tick) => (
                    <span
                      key={tick.value}
                      data-edge={tick.pct === 0 ? 'start' : tick.pct === 100 ? 'end' : undefined}
                      className="absolute top-0 -translate-x-1/2 whitespace-nowrap data-[edge=end]:translate-x-0 data-[edge=start]:translate-x-0"
                      style={
                        tick.pct === 0
                          ? { left: '0%' }
                          : tick.pct === 100
                            ? { right: '0%' }
                            : { left: `${tick.pct}%` }
                      }
                    >
                      <Text
                        as="span"
                        size="xs"
                        weight={tick.value === activeMemoryGib ? 'semibold' : 'medium'}
                        tone={tick.value === activeMemoryGib ? 'default' : 'muted'}
                        tabular
                        data-active={tick.value === activeMemoryGib ? 'true' : undefined}
                      >
                        {tick.label}
                      </Text>
                    </span>
                  ))}
                </div>
              </Slider.Root>
            </div>

            <Text size="xs" tone="muted">
              Click a tier to snap both, or drag either bar.
            </Text>

            {showRestartHint ? (
              <Text id="vm-resource-restart-hint" size="xs" tone="warn" role="note" className="break-words">
                Restart Aerial to apply the new resource allocation.
              </Text>
            ) : null}
          </div>
        ) : null}

        {supportsResourceProfile ? <Separator /> : null}
        <div className="min-w-0 px-3.5 py-2.5">
          <Field.Root size="sm" disabled={concurrencyDisabled} className="gap-2.5">
            <Slider.Root
              size="sm"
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
              className="gap-2.5"
            >
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <IconBadge tone="accent" size="sm" aria-hidden="true">
                  {CONCURRENCY_ICON}
                </IconBadge>
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <div className="flex min-w-0 items-center justify-between gap-2">
                    <Slider.Label className="min-w-0 truncate">Max parallel chunks per build</Slider.Label>
                    {concurrencyState.kind === 'ready' ? (
                      <Slider.Value className="shrink-0">
                        {(_, values) => {
                          const val = values[0] ?? concurrencyValue;
                          return `${val} ${val === 1 ? 'chunk' : 'chunks'}`;
                        }}
                      </Slider.Value>
                    ) : concurrencyState.kind === 'loading' ? (
                      <Spinner size="sm" label="Loading…" srOnly={false} />
                    ) : (
                      <Text as="span" size="xs" weight="semibold" tabular className="shrink-0">
                        Unavailable
                      </Text>
                    )}
                  </div>
                  <Field.Description id="build-concurrency-desc" className="break-words">
                    {concurrencyState.kind === 'unavailable'
                      ? 'Start Aerial and complete setup to configure build concurrency.'
                      : 'Applies within ~1 min (no restart needed).'}
                  </Field.Description>
                </div>
              </div>

              <Slider.Control>
                <Slider.Track>
                  <Slider.Indicator />
                  <Slider.Thumb
                    id="build-concurrency-slider"
                    aria-describedby={
                      concurrencyState.kind === 'ready' && concurrencyState.error
                        ? 'build-concurrency-desc build-concurrency-error'
                        : 'build-concurrency-desc'
                    }
                    getAriaValueText={(_, value) => `${value} ${value === 1 ? 'chunk' : 'chunks'}`}
                  />
                </Slider.Track>
              </Slider.Control>
            </Slider.Root>

            {concurrencyState.kind === 'ready' && concurrencyState.saving ? (
              <div className="inline-flex items-center gap-1.5" role="status">
                <Spinner size="sm" />
                <Text as="span" size="xs" tone="muted">
                  Saving build concurrency…
                </Text>
              </div>
            ) : null}
            {concurrencyState.kind === 'ready' && concurrencyState.error ? (
              <Field.Error id="build-concurrency-error" match role="alert" className="break-words">
                {concurrencyState.error}
              </Field.Error>
            ) : null}
          </Field.Root>
        </div>
      </Card>
    </section>
  );
}
