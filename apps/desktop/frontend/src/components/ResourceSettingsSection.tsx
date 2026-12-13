import { useEffect, useRef, useState } from 'react';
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
  const vmDirtyRef = useRef(false);

  const [concurrencyState, setConcurrencyState] = useState<ConcurrencyViewState>({
    kind: 'loading',
  });
  const [draftChunks, setDraftChunks] = useState<number | null>(null);
  const chunksDirtyRef = useRef(false);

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

  const cpuFillPct = clampPct(activeCpus, limits.min_cpus, limits.max_cpus);
  const memFillPct = clampPct(activeMemoryGib, limits.min_memory_gib, limits.max_memory_gib);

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

  function handleSelectTier(tier: ResourceTier) {
    vmDirtyRef.current = false;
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

  function handleCommitVMResources() {
    if (!vmDirtyRef.current) {
      return;
    }
    vmDirtyRef.current = false;
    const nextCpus = draftCpus ?? vmResources.cpus;
    const nextMem = draftMemoryGib ?? vmResources.memory_gib;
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

  async function handleCommitBuildConcurrency() {
    if (!chunksDirtyRef.current || concurrencyState.kind !== 'ready') {
      return;
    }
    chunksDirtyRef.current = false;
    const target = draftChunks ?? concurrencyState.settings.max_active_chunks;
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
  const concurrencyMax = concurrencyState.kind === 'ready' ? concurrencyState.settings.max : 6;
  const concurrencyValue =
    concurrencyState.kind === 'ready'
      ? (draftChunks ?? concurrencyState.settings.max_active_chunks)
      : 1;
  const concurrencyDisabled =
    isBusy || concurrencyState.kind !== 'ready' || concurrencyState.saving;

  return (
    <section className="settings-section" aria-label="Performance">
      <h2 className="settings-section-label">Performance</h2>
      <div className="settings-group">
        {supportsResourceProfile ? (
          <div className="settings-row settings-row-stack">
            <div className="resource-header-row">
              <div className="settings-row-lead">
                <span className="settings-icon-badge settings-icon-badge--info" aria-hidden="true">
                  {PERFORMANCE_ICON}
                </span>
                <div className="settings-row-info">
                  <span className="settings-row-title">Resource Profile</span>
                  <span className="settings-row-subtitle tabular-nums">
                    {limits.host_cpus > 0 && limits.host_memory_gib > 0
                      ? `Host: ${limits.host_cpus} cores · ${limits.host_memory_gib} GB`
                      : 'Choose how much CPU and memory Aerial uses on this machine.'}
                  </span>
                </div>
              </div>
              <div className="resource-tier-group" role="group" aria-label="Resource presets">
                {RESOURCE_TIERS.map((tier) => {
                  const disabled =
                    isBusy ||
                    tier.cpus > limits.max_cpus ||
                    tier.cpus < limits.min_cpus ||
                    tier.memoryGib > limits.max_memory_gib ||
                    tier.memoryGib < limits.min_memory_gib;
                  const pressed = activeCpus === tier.cpus && activeMemoryGib === tier.memoryGib;
                  return (
                    <button
                      key={tier.id}
                      type="button"
                      className="resource-tier-btn"
                      aria-pressed={pressed}
                      disabled={disabled}
                      onClick={() => handleSelectTier(tier)}
                    >
                      {tier.label}
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="resource-sliders">
              <div className="resource-slider-row">
                <div className="resource-slider-header">
                  <label htmlFor="vm-cpu-slider" className="resource-slider-label">
                    CPU cores
                  </label>
                  <span className="resource-slider-value tabular-nums">
                    {activeCpus} {activeCpus === 1 ? 'core' : 'cores'}
                  </span>
                </div>
                <div className="zone-slider" data-disabled={cpuSliderDisabled ? 'true' : undefined}>
                  <div
                    className="zone-slider-track"
                    style={{ background: cpuZoneBackground }}
                    aria-hidden="true"
                  >
                    <div className="zone-slider-fill" style={{ width: `${cpuFillPct}%` }} />
                    {cpuPips.map((pip) => (
                      <span
                        key={pip.value}
                        className="zone-slider-pip"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                  </div>
                  <input
                    id="vm-cpu-slider"
                    type="range"
                    className="zone-slider-input"
                    min={limits.min_cpus}
                    max={limits.max_cpus}
                    step={1}
                    value={activeCpus}
                    disabled={cpuSliderDisabled}
                    onChange={(ev) => {
                      vmDirtyRef.current = true;
                      setDraftCpus(Number(ev.target.value));
                    }}
                    onPointerUp={handleCommitVMResources}
                    onKeyUp={handleCommitVMResources}
                    onBlur={handleCommitVMResources}
                  />
                </div>
                <div className="zone-slider-ticks tabular-nums" aria-hidden="true">
                  {cpuTicks.map((tick) => (
                    <span
                      key={tick.value}
                      className="zone-slider-tick"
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
              </div>

              <div className="resource-slider-row">
                <div className="resource-slider-header">
                  <label htmlFor="vm-memory-slider" className="resource-slider-label">
                    Memory
                  </label>
                  <span className="resource-slider-value tabular-nums">{activeMemoryGib} GB</span>
                </div>
                <div className="zone-slider" data-disabled={memSliderDisabled ? 'true' : undefined}>
                  <div
                    className="zone-slider-track"
                    style={{ background: memZoneBackground }}
                    aria-hidden="true"
                  >
                    <div className="zone-slider-fill" style={{ width: `${memFillPct}%` }} />
                    {memPips.map((pip) => (
                      <span
                        key={pip.value}
                        className="zone-slider-pip"
                        style={{ left: `${pip.pct}%` }}
                      />
                    ))}
                  </div>
                  <input
                    id="vm-memory-slider"
                    type="range"
                    className="zone-slider-input"
                    min={limits.min_memory_gib}
                    max={limits.max_memory_gib}
                    step={1}
                    value={activeMemoryGib}
                    disabled={memSliderDisabled}
                    onChange={(ev) => {
                      vmDirtyRef.current = true;
                      setDraftMemoryGib(Number(ev.target.value));
                    }}
                    onPointerUp={handleCommitVMResources}
                    onKeyUp={handleCommitVMResources}
                    onBlur={handleCommitVMResources}
                  />
                </div>
                <div className="zone-slider-ticks tabular-nums" aria-hidden="true">
                  {memTicks.map((tick) => (
                    <span
                      key={tick.value}
                      className="zone-slider-tick"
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
              </div>
            </div>

            <p className="resource-helper-caption">
              Click a tier to snap both, or drag either bar.
            </p>

            {showRestartHint ? (
              <p className="profile-hint" role="note">
                Restart Aerial to apply the new resource allocation.
              </p>
            ) : null}
          </div>
        ) : null}

        <div className="settings-row settings-row-stack">
          <div className="settings-row-lead">
            <span className="settings-icon-badge settings-icon-badge--accent" aria-hidden="true">
              {CONCURRENCY_ICON}
            </span>
            <div className="settings-row-info">
              <div className="resource-slider-header">
                <label htmlFor="build-concurrency-slider" className="settings-row-title">
                  Max parallel chunks per build
                </label>
                <span className="resource-slider-value tabular-nums">
                  {concurrencyState.kind === 'ready'
                    ? `${concurrencyValue} ${concurrencyValue === 1 ? 'chunk' : 'chunks'}`
                    : concurrencyState.kind === 'loading'
                      ? 'Loading...'
                      : 'Unavailable'}
                </span>
              </div>
              <span className="settings-row-subtitle">
                {concurrencyState.kind === 'unavailable'
                  ? 'Start Aerial and complete setup to configure build concurrency.'
                  : 'Applies within ~1 min (no restart needed).'}
              </span>
            </div>
          </div>

          <input
            id="build-concurrency-slider"
            type="range"
            className="resource-slider-input"
            min={concurrencyMin}
            max={concurrencyMax}
            step={1}
            value={concurrencyValue}
            disabled={concurrencyDisabled}
            onChange={(ev) => {
              chunksDirtyRef.current = true;
              setDraftChunks(Number(ev.target.value));
            }}
            onPointerUp={() => void handleCommitBuildConcurrency()}
            onKeyUp={() => void handleCommitBuildConcurrency()}
            onBlur={() => void handleCommitBuildConcurrency()}
          />

          {concurrencyState.kind === 'ready' && concurrencyState.saving ? (
            <p className="concurrency-status" role="status">
              Saving build concurrency...
            </p>
          ) : null}
          {concurrencyState.kind === 'ready' && concurrencyState.error ? (
            <p className="concurrency-error" role="alert">
              {concurrencyState.error}
            </p>
          ) : null}
        </div>
      </div>
    </section>
  );
}
