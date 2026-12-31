import { useId, useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import {
  Accordion,
  AlertDialog,
  Badge,
  Banner,
  Button,
  Card,
  Combobox,
  CopyButton,
  Dialog,
  Drawer,
  Field,
  PasswordField,
  Progress,
  Radio,
  RadioGroup,
  Select,
  Separator,
  Skeleton,
  Slider,
  Spinner,
  StatusDot,
  Switch,
  Tabs,
  Toggle,
  ToggleGroup,
  Toolbar,
  Tooltip,
} from '../index';

const meta: Meta = {
  title: 'Overview/Design System',
  tags: ['!autodocs'],
  parameters: {
    layout: 'padded',
    options: {
      showPanel: false,
    },
  },
};

export default meta;
type Story = StoryObj;

const THEME_ITEMS: Record<string, string> = {
  dark: 'Dark (Catppuccin Mocha)',
  light: 'Light (Catppuccin Latte)',
  auto: 'Follow system',
};

const SERVICES = ['gateway', 'scheduler', 'worker', 'console', 'storage', 'telemetry'];

const REFRESH_ICON = (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <path
      d="M20 12a8 8 0 1 1-2.34-5.66L20 8.5M20 4v4.5h-4.5"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const EMPTY_ICON = (
  <svg aria-hidden="true" className="size-7" viewBox="0 0 24 24" fill="none">
    <rect x="3" y="5" width="18" height="14" rx="2" stroke="currentColor" strokeWidth="1.5" />
    <path d="M3 10h18M8 15h4" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

function SectionHeader({ title, subtitle }: { title: string; subtitle: string }) {
  return (
    <div className="space-y-1">
      <h2 className="text-base font-semibold tracking-tight text-ink">{title}</h2>
      <p className="text-sm text-ink-muted">{subtitle}</p>
    </div>
  );
}

function KitchenSinkPreview() {
  const tokenId = useId();

  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-8">
      <header className="flex flex-wrap items-end justify-between gap-4 border-b border-border pb-5">
        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <h1 className="text-2xl font-semibold tracking-tight text-ink">@aerial/ui Kitchen Sink</h1>
            <Badge tone="accent">
              26 Primitives
            </Badge>
          </div>
          <p className="text-sm text-ink-muted">
            All shared primitives composed together on a single canvas to inspect spacing, borders, and contrast.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <CopyButton value="pnpm --filter @aerial/ui storybook" />
          <Tooltip.Provider>
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <Button iconOnly aria-label="Refresh preview" variant="secondary" size="sm">
                    {REFRESH_ICON}
                  </Button>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner>
                  <Tooltip.Popup>Refresh preview state</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          </Tooltip.Provider>
        </div>
      </header>

      <section className="space-y-4">
        <SectionHeader
          title="Actions & Controls"
          subtitle="Buttons, icon actions, segmented toggles, and binary switches."
        />
        <Card variant="default">
          <div className="flex min-w-0 flex-1 flex-col gap-5">
            <div className="flex flex-wrap items-center gap-3">
              <Button variant="primary">Primary</Button>
              <Button variant="secondary">Secondary</Button>
              <Button variant="ghost">Ghost</Button>
              <Button variant="danger">Danger</Button>
              <Button loading>Loading</Button>
              <Button disabled>Disabled</Button>
            </div>
            <div className="flex flex-wrap items-center gap-6 border-t border-border pt-4">
              <ToggleGroup aria-label="View mode" variant="segmented" defaultValue={['grid']}>
                <Toggle value="grid">Grid</Toggle>
                <Toggle value="list">List</Toggle>
                <Toggle value="compact">Compact</Toggle>
              </ToggleGroup>
              <ToggleGroup aria-label="Severities" variant="segmented" size="sm" multiple defaultValue={['warn']}>
                <Toggle value="ok">Healthy</Toggle>
                <Toggle value="warn">Warning</Toggle>
                <Toggle value="danger">Critical</Toggle>
              </ToggleGroup>
              <label className="flex items-center gap-2.5 text-sm text-ink">
                <Switch defaultChecked aria-label="Auto-reconcile" />
                Auto-reconcile
              </label>
            </div>
          </div>
        </Card>
      </section>

      <section className="space-y-4">
        <SectionHeader
          title="Status & Feedback"
          subtitle="Badges, banners, determinate and indeterminate progress, spinners, skeletons, and empty states."
        />
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <Card variant="default">
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>Badges &amp; Banners</span>
              <Spinner size="sm" />
            </div>
            <div className="flex min-w-0 flex-1 flex-col gap-4">
              <div className="flex flex-wrap items-center gap-2">
                <Badge tone="neutral">Neutral</Badge>
                <Badge tone="accent">Accent</Badge>
                <Badge tone="ok">Healthy</Badge>
                <Badge tone="info">Syncing</Badge>
                <Badge tone="warn">Degraded</Badge>
                <Badge tone="danger">Failed</Badge>
              </div>
              <div className="flex flex-col gap-2.5">
                <Banner tone="info" title="Scheduled maintenance">
                  Rolling upgrades will begin during the next low-traffic window.
                </Banner>
                <Banner tone="ok" title="All checks passing">
                  Cluster workloads reconciled with zero drift.
                </Banner>
                <Banner tone="warn" title="High memory pressure">
                  Worker pool utilization is above 80% on one node.
                </Banner>
              </div>
            </div>
          </Card>

          <Card variant="default">
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>Progress, Skeletons &amp; Empty States</span>
            </div>
            <div className="flex min-w-0 flex-1 flex-col gap-5">
              <div className="flex flex-col gap-3">
                <Progress.Root value={76} tone="accent">
                  <div className="flex items-center justify-between text-xs">
                    <Progress.Label>Rollout progress</Progress.Label>
                    <Progress.Value className="tabular-nums" />
                  </div>
                  <Progress.Track>
                    <Progress.Indicator />
                  </Progress.Track>
                </Progress.Root>
                <Progress.Root value={100} tone="ok" size="sm">
                  <div className="flex items-center justify-between text-xs">
                    <Progress.Label>Verification suite</Progress.Label>
                    <Progress.Value className="tabular-nums" />
                  </div>
                  <Progress.Track>
                    <Progress.Indicator />
                  </Progress.Track>
                </Progress.Root>
                <Progress.Root value={null} tone="accent" size="sm">
                  <Progress.Label className="text-xs">Streaming telemetry</Progress.Label>
                  <Progress.Track>
                    <Progress.Indicator />
                  </Progress.Track>
                </Progress.Root>
              </div>
              <div className="flex flex-col gap-2 rounded-lg border border-border bg-canvas p-3">
                <Skeleton variant="line" className="w-1/2" />
                <Skeleton variant="line" className="w-4/5" />
              </div>
              <div className="flex min-w-0 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border px-4 py-6 text-center text-xs text-ink">
                <span aria-hidden="true" className="inline-flex shrink-0 text-ink-muted">
                  {EMPTY_ICON}
                </span>
                <div className="max-w-md min-w-0 space-y-1">
                  <div className="text-xs font-semibold text-ink">No active alerts</div>
                  <p className="text-xs leading-5 text-ink-muted">
                    Everything is operating within configured thresholds.
                  </p>
                </div>
              </div>
            </div>
          </Card>
        </div>
      </section>

      <section className="space-y-4">
        <SectionHeader
          title="Form Inputs & Selection"
          subtitle="Fields, password inputs, selects, comboboxes, sliders, and radio cards."
        />
        <Card variant="default">
          <div className="grid min-w-0 flex-1 grid-cols-1 gap-6 lg:grid-cols-2">
            <div className="flex flex-col gap-4">
              <Field.Root>
                <Field.Label>Service endpoint</Field.Label>
                <Field.Control defaultValue="https://console.example.local" />
                <Field.Description>Used for readiness and metrics scraping.</Field.Description>
              </Field.Root>
              <div className="flex flex-col gap-1.5">
                <label htmlFor={tokenId} className="text-sm font-medium text-ink">
                  API token
                </label>
                <PasswordField.Root>
                  <PasswordField.Group>
                    <PasswordField.Input id={tokenId} defaultValue="sk_live_example_token" />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
              </div>
              <Field.Root>
                <Field.Label>Change summary</Field.Label>
                <Field.Control render={<textarea rows={2} />} placeholder="Describe the rollout..." />
              </Field.Root>
            </div>

            <div className="flex flex-col gap-5">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div className="flex flex-col gap-1.5">
                  <span className="text-sm font-medium text-ink">Theme preset</span>
                  <Select.Root defaultValue="dark" items={THEME_ITEMS}>
                    <Select.Trigger aria-label="Theme preset" className="w-full">
                      <Select.Value />
                    </Select.Trigger>
                    <Select.Portal>
                      <Select.Positioner>
                        <Select.Popup>
                          <Select.Item value="dark">Dark (Catppuccin Mocha)</Select.Item>
                          <Select.Item value="light">Light (Catppuccin Latte)</Select.Item>
                          <Select.Item value="auto">Follow system</Select.Item>
                        </Select.Popup>
                      </Select.Positioner>
                    </Select.Portal>
                  </Select.Root>
                </div>

                <div className="flex flex-col gap-1.5">
                  <span className="text-sm font-medium text-ink">Target service</span>
                  <Combobox.Root items={SERVICES} defaultValue="gateway">
                    <div className="flex items-center gap-1">
                      <Combobox.Input aria-label="Target service" placeholder="Search..." />
                      <Combobox.Trigger />
                    </div>
                    <Combobox.Portal>
                      <Combobox.Positioner>
                        <Combobox.Popup>
                          <Combobox.Empty>No matching service</Combobox.Empty>
                          <Combobox.List>
                            {(item: string) => (
                              <Combobox.Item key={item} value={item}>
                                {item}
                              </Combobox.Item>
                            )}
                          </Combobox.List>
                        </Combobox.Popup>
                      </Combobox.Positioner>
                    </Combobox.Portal>
                  </Combobox.Root>
                </div>
              </div>

              <Slider.Root defaultValue={65} min={0} max={100}>
                <div className="flex items-center justify-between">
                  <Slider.Label>Confidence threshold</Slider.Label>
                  <Slider.Value className="tabular-nums" />
                </div>
                <Slider.Control>
                  <Slider.Track>
                    <Slider.Indicator />
                    <Slider.Thumb />
                  </Slider.Track>
                </Slider.Control>
              </Slider.Root>

              <RadioGroup aria-label="Rollout mode" defaultValue="canary">
                <Radio.Root value="canary">
                  <div className="min-w-0 flex-1">
                    <div className="text-sm font-medium text-ink">Canary rollout</div>
                    <div className="text-xs text-ink-muted">Shift 10% traffic before full promotion.</div>
                  </div>
                  <Radio.Indicator className="text-xs font-medium">Selected</Radio.Indicator>
                </Radio.Root>
                <Radio.Root value="rolling">
                  <div className="min-w-0 flex-1">
                    <div className="text-sm font-medium text-ink">Rolling update</div>
                    <div className="text-xs text-ink-muted">Replace pods gradually with zero downtime.</div>
                  </div>
                  <Radio.Indicator className="text-xs font-medium">Selected</Radio.Indicator>
                </Radio.Root>
              </RadioGroup>
            </div>
          </div>
        </Card>
      </section>

      <section className="space-y-4">
        <SectionHeader
          title="Surfaces, Navigation & Overlays"
          subtitle="Card elevations, toolbars, tabs, disclosure widgets, and modal/drawer triggers."
        />
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
          <Card variant="default">
            <div className="border-b border-border pb-3 font-semibold text-ink">Default Card</div>
            <div className="min-w-0 flex-1 text-sm text-ink-muted">
              Translucent container surface with hairline highlight and no backdrop blur.
            </div>
          </Card>
          <Card variant="recessed">
            <div className="border-b border-border pb-3 font-semibold text-ink">Recessed Card</div>
            <div className="min-w-0 flex-1 text-sm text-ink-muted">
              Flat inset canvas surface for nested panels and grouped controls.
            </div>
          </Card>
        </div>

        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <Card variant="default">
            <div className="flex min-w-0 flex-1 flex-col gap-4">
              <Toolbar.Root aria-label="Quick actions">
                <Toolbar.Group aria-label="Execution">
                  <Toolbar.Button>Sync</Toolbar.Button>
                  <Toolbar.Button>Verify</Toolbar.Button>
                </Toolbar.Group>
                <Toolbar.Separator />
                <Toolbar.Input aria-label="Filter" placeholder="Filter..." className="w-36" />
              </Toolbar.Root>

              <Tabs.Root defaultValue="overview">
                <Tabs.List aria-label="Preview tabs">
                  <Tabs.Tab value="overview">Overview</Tabs.Tab>
                  <Tabs.Tab value="events">Events</Tabs.Tab>
                  <Tabs.Tab value="config">Config</Tabs.Tab>
                  <Tabs.Indicator />
                </Tabs.List>
                <Tabs.Panel
                  value="overview"
                  className="mt-2 rounded-lg border border-border bg-canvas p-3 text-sm text-ink-muted"
                >
                  Tabs keep related views grouped without leaving the current card.
                </Tabs.Panel>
                <Tabs.Panel
                  value="events"
                  className="mt-2 rounded-lg border border-border bg-canvas p-3 text-sm text-ink-muted"
                >
                  Recent reconciliation events appear here.
                </Tabs.Panel>
                <Tabs.Panel
                  value="config"
                  className="mt-2 rounded-lg border border-border bg-canvas p-3 text-sm text-ink-muted"
                >
                  Declarative YAML settings loaded from config repo.
                </Tabs.Panel>
              </Tabs.Root>
            </div>
            <footer className="flex min-w-0 flex-wrap items-center justify-end gap-2 border-t border-border pt-3">
              <Dialog.Root>
                <Dialog.Trigger render={<Button size="sm" variant="secondary">Open Dialog</Button>} />
                <Dialog.Portal>
                  <Dialog.Backdrop />
                  <Dialog.Popup>
                    <Dialog.Header>
                      <div className="space-y-1">
                        <Dialog.Title>Confirm rollout</Dialog.Title>
                        <Dialog.Description>Apply pending configuration updates.</Dialog.Description>
                      </div>
                      <Dialog.Close />
                    </Dialog.Header>
                    <Dialog.Body className="flex justify-end gap-2">
                      <Dialog.Close render={<Button size="sm" variant="secondary">Cancel</Button>} />
                      <Dialog.Close render={<Button size="sm" variant="primary">Apply</Button>} />
                    </Dialog.Body>
                  </Dialog.Popup>
                </Dialog.Portal>
              </Dialog.Root>

              <Drawer.Root>
                <Drawer.Trigger render={<Button size="sm" variant="secondary">Open Drawer</Button>} />
                <Drawer.Portal>
                  <Drawer.Backdrop />
                  <Drawer.Popup side="right" size="sm">
                    <Drawer.Header>
                      <Drawer.Title>Live Inspector</Drawer.Title>
                      <Drawer.Close />
                    </Drawer.Header>
                    <Drawer.Body className="text-sm text-ink-muted">
                      Slide-over diagnostics panel for inspecting selected resources.
                    </Drawer.Body>
                  </Drawer.Popup>
                </Drawer.Portal>
              </Drawer.Root>

              <AlertDialog.Root>
                <AlertDialog.Trigger render={<Button size="sm" variant="danger">Alert Dialog</Button>} />
                <AlertDialog.Portal>
                  <AlertDialog.Backdrop />
                  <AlertDialog.Popup>
                    <AlertDialog.Header>
                      <div>
                        <AlertDialog.Title>Reset workspace?</AlertDialog.Title>
                        <AlertDialog.Description>
                          Unsaved draft changes will be discarded.
                        </AlertDialog.Description>
                      </div>
                      <AlertDialog.Close />
                    </AlertDialog.Header>
                    <AlertDialog.Footer>
                      <AlertDialog.Close render={<Button size="sm" variant="secondary">Keep</Button>} />
                      <AlertDialog.Close render={<Button size="sm" variant="danger">Reset</Button>} />
                    </AlertDialog.Footer>
                  </AlertDialog.Popup>
                </AlertDialog.Portal>
              </AlertDialog.Root>
            </footer>
          </Card>

          <Card variant="default">
            <div className="flex min-w-0 flex-1 flex-col gap-4">
              <Accordion.Root defaultValue={['runtime']}>
                <Accordion.Item value="runtime">
                  <Accordion.Header>
                    <Accordion.Trigger>Runtime reconciliation</Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel>
                    Workloads converge declaratively with automated health checks.
                  </Accordion.Panel>
                </Accordion.Item>
                <Accordion.Item value="observability">
                  <Accordion.Header>
                    <Accordion.Trigger>Observability retention</Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel>
                    Metrics, logs, and traces flow through a unified collector pipeline.
                  </Accordion.Panel>
                </Accordion.Item>
              </Accordion.Root>

              <Accordion.Root>
                <Accordion.Item value="diagnostics">
                  <Accordion.Header>
                    <Accordion.Trigger className="text-sm font-medium text-accent">
                      Toggle advanced diagnostics
                    </Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel className="text-xs text-ink-muted">
                    Health probes: 12/12 passing · Median latency: 14 ms · Zero restarts in 24h.
                  </Accordion.Panel>
                </Accordion.Item>
              </Accordion.Root>
            </div>
          </Card>
        </div>
      </section>
    </div>
  );
}

const BENTO_KPIS = [
  {
    id: 'sessions',
    label: 'ACTIVE SESSIONS',
    value: '14',
    detail: '3 voice · 11 chat',
  },
  {
    id: 'uptime',
    label: 'SELECTED CARD',
    value: '99.94%',
    detail: 'accent ring + border',
  },
  {
    id: 'ttfr',
    label: 'VOICE TTFR P50',
    value: '412ms',
    detail: '-38ms vs 7d avg',
  },
  {
    id: 'rss',
    label: 'MEMORY RSS',
    value: '1.62 GiB',
    detail: 'observability stack',
  },
] as const;

const BENTO_SERVICES = [
  {
    id: 'gateway',
    name: 'gateway',
    badge: 'Ready',
    tone: 'ok' as const,
    description: 'Nested recessed card uses canvas bg so it drops below the parent card.',
  },
  {
    id: 'builder',
    name: 'builder',
    badge: '2 Active',
    tone: 'info' as const,
    description: 'Check crispness of inner border and muted label legibility on canvas.',
  },
  {
    id: 'gpu-node',
    name: 'gpu-node',
    badge: '68% VRAM',
    tone: 'warn' as const,
    description: 'Compute node · senses + vision active',
  },
  {
    id: 'relay',
    name: 'relay',
    badge: 'Blocked',
    tone: 'danger' as const,
    description: 'HTTP 403 challenge · paused',
  },
] as const;

const INITIAL_ROUTINES = [
  { id: 'morning-brief', name: 'Morning Brief', schedule: 'Daily · 7:00 AM', enabled: true },
  { id: 'weather-forecast', name: 'Weather Forecast', schedule: 'Weekdays · 6:45 AM', enabled: true },
  { id: 'weekly-digest', name: 'Weekly Digest', schedule: 'Fridays · 8:00 PM', enabled: true },
  { id: 'backup-snapshot', name: 'Backup Snapshot', schedule: 'Sundays · 6:00 PM', enabled: true },
] as const;

function BentoSnapshotPreview() {
  const [selectedKpi, setSelectedKpi] = useState<string>('uptime');
  const [enabledRoutines, setEnabledRoutines] = useState<Record<string, boolean>>(() =>
    Object.fromEntries(INITIAL_ROUTINES.map((routine) => [routine.id, routine.enabled])),
  );

  const activeCount = INITIAL_ROUTINES.filter((routine) => enabledRoutines[routine.id]).length;

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-4">
      <Card variant="default">
        <div className="flex flex-col gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-lg font-semibold tracking-tight text-ink">Core Component Bento</h1>
            <Badge tone="neutral">
              @aerial/ui
            </Badge>
          </div>
          <p className="text-sm text-ink-muted">
            Single-viewport snapshot of glass cards, nested recessed surfaces, KPI selection rings, status pills, segmented toggles, switches, and button hierarchy.
          </p>
          <div className="flex flex-wrap items-center gap-2 pt-0.5">
            <Badge tone="neutral">
              glass + recessed
            </Badge>
            <Badge tone="neutral">
              kpi selection
            </Badge>
            <Badge tone="neutral">
              semantic tones
            </Badge>
          </div>
        </div>
      </Card>

      <Banner
        tone="ok"
        icon={null}
        action={
          <span className="inline-flex items-center gap-1.5 text-xs font-medium text-ink">
            <StatusDot tone="ok" aria-label="Healthy" />
            <span aria-hidden="true">Healthy</span>
          </span>
        }
      >
        <span className="font-semibold text-ink">Cluster Reconciled</span> — All 3 nodes healthy. Inspect card separation from the ambient glow.
      </Banner>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {BENTO_KPIS.map((kpi) => {
          const isSelected = selectedKpi === kpi.id;
          return (
            <button
              key={kpi.id}
              type="button"
              aria-pressed={isSelected}
              onClick={() => setSelectedKpi(kpi.id)}
              className="rounded-2xl text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas"
            >
              <Card
                variant="default"
                interactive
                selected={isSelected}
                className="h-full gap-1.5"
              >
                <span className="text-xs font-medium tracking-wide text-ink-muted">{kpi.label}</span>
                <span className="text-2xl font-semibold tracking-tight tabular-nums text-ink">{kpi.value}</span>
                <span className="text-xs text-ink-muted">{kpi.detail}</span>
              </Card>
            </button>
          );
        })}
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-5">
        <Card variant="default" className="lg:col-span-3">
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 font-semibold text-ink">
            <span className="text-sm font-semibold text-ink">Service Fleet</span>
            <ToggleGroup
              aria-label="Fleet time window"
              variant="segmented"
              size="sm"
              defaultValue={['live']}
              className="shrink-0"
            >
              <Toggle value="live">Live</Toggle>
              <Toggle value="24h">24h</Toggle>
              <Toggle value="7d">7d</Toggle>
            </ToggleGroup>
          </div>

          <div className="grid min-w-0 flex-1 grid-cols-1 gap-3 sm:grid-cols-2">
            {BENTO_SERVICES.map((service) => (
              <Card key={service.id} variant="recessed" className="gap-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate font-semibold text-ink">{service.name}</span>
                  {service.tone === 'ok' ? (
                    <span className="inline-flex shrink-0 items-center gap-1.5 text-xs text-ink-muted">
                      <StatusDot tone="ok" aria-label={service.badge} />
                      <span aria-hidden="true">{service.badge}</span>
                    </span>
                  ) : (
                    <Badge tone={service.tone} dot>
                      {service.badge}
                    </Badge>
                  )}
                </div>
                <p className="text-xs leading-relaxed text-ink-muted">{service.description}</p>
              </Card>
            ))}
          </div>

          <footer className="flex min-w-0 items-center justify-end gap-2 pt-1">
            <Button variant="ghost" size="sm">
              Inspect Logs
            </Button>
            <Button variant="secondary" size="sm">
              Restart Pod
            </Button>
            <Button variant="primary" size="sm">
              Deploy Latest
            </Button>
          </footer>
        </Card>

        <Card variant="default" className="lg:col-span-2">
          <div className="flex min-w-0 items-center justify-between gap-2 font-semibold text-ink">
            <span className="text-sm font-semibold text-ink">Scheduled Routines</span>
            <Badge tone="neutral">
              {activeCount} Active
            </Badge>
          </div>

          <div className="flex min-w-0 flex-1 flex-col">
            {INITIAL_ROUTINES.map((routine, index) => {
              const checked = enabledRoutines[routine.id] ?? false;
              const isFirst = index === 0;
              const isLast = index === INITIAL_ROUTINES.length - 1;
              return (
                <div key={routine.id}>
                  {isFirst ? null : <Separator />}
                  <div
                    className={`flex items-center justify-between gap-3 py-3 ${isFirst ? 'pt-0' : ''} ${isLast ? 'pb-0' : ''}`}
                  >
                    <div className="min-w-0">
                      <div className="truncate text-sm font-medium text-ink">{routine.name}</div>
                      <div className="text-xs text-ink-muted">{routine.schedule}</div>
                    </div>
                    <Switch
                      size="sm"
                      checked={checked}
                      aria-label={routine.name}
                      onCheckedChange={(next) =>
                        setEnabledRoutines((prev) => ({
                          ...prev,
                          [routine.id]: next,
                        }))
                      }
                    />
                  </div>
                </div>
              );
            })}
          </div>
        </Card>
      </div>
    </div>
  );
}

export const BentoSnapshot: Story = {
  render: () => <BentoSnapshotPreview />,
};

export const KitchenSink: Story = {
  render: () => <KitchenSinkPreview />,
};

const SWATCHES = [
  { name: 'Canvas', token: '--ae-canvas', className: 'bg-canvas border border-border' },
  { name: 'Surface', token: '--ae-surface', className: 'bg-surface border border-border' },
  { name: 'Elevated', token: '--ae-surface-elevated', className: 'bg-surface-elevated border border-border' },
  { name: 'Border', token: '--ae-border', className: 'bg-border' },
  { name: 'Ink', token: '--ae-ink', className: 'bg-ink' },
  { name: 'Ink Muted', token: '--ae-ink-muted', className: 'bg-ink-muted' },
  { name: 'Accent', token: '--ae-accent', className: 'bg-accent' },
  { name: 'OK', token: '--ae-ok', className: 'bg-ok' },
  { name: 'Info', token: '--ae-info', className: 'bg-info' },
  { name: 'Warn', token: '--ae-warn', className: 'bg-warn' },
  { name: 'Danger', token: '--ae-danger', className: 'bg-danger' },
] as const;

export const TokensAndSurfaces: Story = {
  render: () => (
    <div className="mx-auto flex max-w-5xl flex-col gap-8">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight text-ink">Tokens &amp; Surfaces</h1>
        <p className="text-sm text-ink-muted">
          Semantic color roles mapped automatically between Catppuccin Mocha (Dark) and Catppuccin Latte (Light).
        </p>
      </div>

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4">
        {SWATCHES.map((swatch) => (
          <div
            key={swatch.token}
            className="flex flex-col overflow-hidden rounded-xl border border-border bg-surface"
          >
            <div className={`h-16 w-full ${swatch.className}`} />
            <div className="p-3">
              <div className="text-sm font-medium text-ink">{swatch.name}</div>
              <div className="font-mono text-xs text-ink-muted">{swatch.token}</div>
            </div>
          </div>
        ))}
      </div>

      <Card variant="default">
        <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
          <span>Typography &amp; Tabular Numerals</span>
          <Badge tone="info">
            tabular-nums
          </Badge>
        </div>
        <div className="flex min-w-0 flex-1 flex-col gap-4">
          <div className="text-2xl font-semibold tracking-tight text-ink">
            Page Heading — 24px Semibold
          </div>
          <div className="text-base font-medium text-ink">
            Section Heading — 16px Medium
          </div>
          <p className="text-sm text-ink-muted">
            Body copy uses muted ink for supporting context while keeping primary labels and metrics crisp against surface cards.
          </p>
          <div className="flex flex-wrap gap-6 border-t border-border pt-4 tabular-nums">
            <div>
              <div className="text-xs text-ink-muted">CPU Load</div>
              <div className="text-xl font-semibold text-ink">28.4%</div>
            </div>
            <div>
              <div className="text-xs text-ink-muted">Memory</div>
              <div className="text-xl font-semibold text-ink">14.2 GiB</div>
            </div>
            <div>
              <div className="text-xs text-ink-muted">P95 Latency</div>
              <div className="text-xl font-semibold text-ok">18 ms</div>
            </div>
          </div>
        </div>
      </Card>
    </div>
  ),
};
