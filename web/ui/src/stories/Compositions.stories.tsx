import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import {
  Accordion,
  AlertDialog,
  Badge,
  Banner,
  Button,
  Card,
  Dialog,
  Drawer,
  Field,
  Heading,
  PasswordField,
  Progress,
  Radio,
  RadioGroup,
  Select,
  Separator,
  Skeleton,
  Slider,
  StatusDot,
  Switch,
  Tabs,
  Text,
  Toggle,
  ToggleGroup,
  Toolbar,
} from '../index';

const meta: Meta = {
  title: 'Compositions/Pages',
  tags: ['!autodocs'],
  parameters: {
    layout: 'fullscreen',
    options: {
      showPanel: false,
    },
  },
};

export default meta;
type Story = StoryObj;

const REGION_ITEMS: Record<string, string> = {
  'us-west': 'US West (Primary)',
  'us-east': 'US East (Standby)',
  'eu-central': 'EU Central',
};

const EMPTY_ALERTS_ICON = (
  <svg aria-hidden="true" className="size-7" viewBox="0 0 24 24" fill="none">
    <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="1.5" />
    <path
      d="m8.5 12.5 2.25 2.25L15.5 9.5"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

function SettingsPanelPreview() {
  const [autoSync, setAutoSync] = useState(true);
  const [digestEnabled, setDigestEnabled] = useState(true);

  return (
    <div className="min-h-screen text-ink">
      <header className="border-b border-border bg-surface px-6 py-4">
        <div className="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-3">
          <div className="space-y-0.5">
            <h1 className="text-lg font-semibold text-ink">Workspace Settings</h1>
            <p className="text-xs text-ink-muted">
              Manage runtime reconciliation, alert thresholds, and access credentials.
            </p>
          </div>
          <Badge tone="ok">
            Synced
          </Badge>
        </div>
      </header>

      <main className="mx-auto flex max-w-4xl flex-col gap-6 px-6 py-6">
        <Banner tone="info" title="Declarative configuration">
          Saved changes generate a reviewable pull request before rolling out to nodes.
        </Banner>

        <Tabs.Root defaultValue="general">
          <Tabs.List aria-label="Settings categories">
            <Tabs.Tab value="general">General</Tabs.Tab>
            <Tabs.Tab value="alerts">Alerting</Tabs.Tab>
            <Tabs.Tab value="security">Credentials</Tabs.Tab>
            <Tabs.Indicator />
          </Tabs.List>

          <Tabs.Panel value="general" className="mt-4 flex flex-col gap-5">
            <Card>
              <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
                <span>Runtime Defaults</span>
                <Badge tone="neutral">
                  Core
                </Badge>
              </div>
              <div className="flex min-w-0 flex-1 flex-col gap-5">
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Field.Root>
                    <Field.Label>Cluster display name</Field.Label>
                    <Field.Control defaultValue="Primary Homelab" />
                    <Field.Description>Shown in the top navigation bar.</Field.Description>
                  </Field.Root>

                  <div className="flex flex-col gap-1.5">
                    <span className="text-sm font-medium text-ink">Preferred region</span>
                    <Select.Root defaultValue="us-west" items={REGION_ITEMS}>
                      <Select.Trigger aria-label="Preferred region" className="w-full">
                        <Select.Value />
                      </Select.Trigger>
                      <Select.Portal>
                        <Select.Positioner>
                          <Select.Popup>
                            <Select.Item value="us-west">US West (Primary)</Select.Item>
                            <Select.Item value="us-east">US East (Standby)</Select.Item>
                            <Select.Item value="eu-central">EU Central</Select.Item>
                          </Select.Popup>
                        </Select.Positioner>
                      </Select.Portal>
                    </Select.Root>
                  </div>
                </div>

                <Slider.Root defaultValue={75} min={10} max={100}>
                  <div className="flex items-center justify-between">
                    <Slider.Label>Memory alert threshold</Slider.Label>
                    <Slider.Value className="tabular-nums" />
                  </div>
                  <Slider.Control>
                    <Slider.Track>
                      <Slider.Indicator />
                      <Slider.Thumb />
                    </Slider.Track>
                  </Slider.Control>
                </Slider.Root>

                <div className="flex flex-col gap-3 border-t border-border pt-4">
                  <label className="flex items-center justify-between gap-4">
                    <div>
                      <div className="text-sm font-medium text-ink">Automatic GitOps sync</div>
                      <div className="text-xs text-ink-muted">
                        Reconcile manifests automatically when upstream branches update.
                      </div>
                    </div>
                    <Switch checked={autoSync} onCheckedChange={setAutoSync} aria-label="Automatic GitOps sync" />
                  </label>
                  <label className="flex items-center justify-between gap-4">
                    <div>
                      <div className="text-sm font-medium text-ink">Daily status digest</div>
                      <div className="text-xs text-ink-muted">
                        Post a concise summary of rollouts and health checks each morning.
                      </div>
                    </div>
                    <Switch
                      checked={digestEnabled}
                      onCheckedChange={setDigestEnabled}
                      aria-label="Daily status digest"
                    />
                  </label>
                </div>

                <Accordion.Root>
                  <Accordion.Item value="rollout-policy">
                    <Accordion.Header>
                      <Accordion.Trigger className="text-xs font-medium text-accent">
                        Advanced rollout policy
                      </Accordion.Trigger>
                    </Accordion.Header>
                    <Accordion.Panel>
                      <RadioGroup aria-label="Rollout policy" defaultValue="canary">
                        <Radio.Root value="canary">
                          <div className="min-w-0 flex-1">
                            <div className="text-sm font-medium text-ink">Canary verification</div>
                            <div className="text-xs text-ink-muted">Validate health probes before shifting traffic.</div>
                          </div>
                          <Radio.Indicator className="text-xs font-medium">Active</Radio.Indicator>
                        </Radio.Root>
                        <Radio.Root value="immediate">
                          <div className="min-w-0 flex-1">
                            <div className="text-sm font-medium text-ink">Immediate rollout</div>
                            <div className="text-xs text-ink-muted">Apply changes to all replicas at once.</div>
                          </div>
                          <Radio.Indicator className="text-xs font-medium">Active</Radio.Indicator>
                        </Radio.Root>
                      </RadioGroup>
                    </Accordion.Panel>
                  </Accordion.Item>
                </Accordion.Root>
              </div>
              <footer className="flex min-w-0 items-center justify-between gap-2 border-t border-border pt-3">
                <AlertDialog.Root>
                  <AlertDialog.Trigger render={<Button variant="danger" size="sm">Reset defaults</Button>} />
                  <AlertDialog.Portal>
                    <AlertDialog.Backdrop />
                    <AlertDialog.Popup>
                      <AlertDialog.Header>
                        <div>
                          <AlertDialog.Title>Reset workspace settings?</AlertDialog.Title>
                          <AlertDialog.Description>
                            All modified thresholds will revert to default values.
                          </AlertDialog.Description>
                        </div>
                        <AlertDialog.Close />
                      </AlertDialog.Header>
                      <AlertDialog.Footer>
                        <AlertDialog.Close render={<Button size="sm" variant="secondary">Cancel</Button>} />
                        <AlertDialog.Close render={<Button size="sm" variant="danger">Reset</Button>} />
                      </AlertDialog.Footer>
                    </AlertDialog.Popup>
                  </AlertDialog.Portal>
                </AlertDialog.Root>

                <div className="flex items-center gap-2">
                  <Button variant="ghost" size="sm">
                    Discard
                  </Button>
                  <Button variant="primary" size="sm">
                    Save changes
                  </Button>
                </div>
              </footer>
            </Card>
          </Tabs.Panel>

          <Tabs.Panel value="alerts" className="mt-4">
            <Card>
              <div className="min-w-0 flex-1">
                <div className="flex min-w-0 items-center gap-2.5 px-3 py-2.5 text-left text-xs text-ink-muted">
                  <span aria-hidden="true" className="inline-flex shrink-0">
                    {EMPTY_ALERTS_ICON}
                  </span>
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="text-xs font-semibold text-ink">No custom alert rules</div>
                    <p className="text-xs leading-5 text-ink-muted">
                      Default cluster health alerts remain active.
                    </p>
                  </div>
                </div>
              </div>
            </Card>
          </Tabs.Panel>

          <Tabs.Panel value="security" className="mt-4">
            <Card>
              <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">Webhook Signing Secret</div>
              <div className="min-w-0 max-w-md flex-1 space-y-3">
                <PasswordField.Root>
                  <PasswordField.Group>
                    <PasswordField.Input aria-label="Webhook secret" defaultValue="whsec_example_9f2a1b" />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
                <p className="text-xs text-ink-muted">
                  Stored encrypted at rest and never exposed in client bundles.
                </p>
              </div>
            </Card>
          </Tabs.Panel>
        </Tabs.Root>
      </main>
    </div>
  );
}

export const SettingsPanel: Story = {
  render: () => <SettingsPanelPreview />,
};

export const OperationsDashboard: Story = {
  render: () => (
    <div className="min-h-screen text-ink">
      <header className="border-b border-border bg-surface px-6 py-4">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <h1 className="text-lg font-semibold text-ink">Cluster Operations</h1>
            <Badge tone="ok">
              3 / 3 Nodes Ready
            </Badge>
          </div>

          <Toolbar.Root aria-label="Operations controls">
            <Toolbar.Input aria-label="Filter workloads" placeholder="Filter services..." className="w-44" />
            <Toolbar.Separator />
            <ToggleGroup aria-label="Time window" variant="segmented" size="sm" defaultValue={['1h']}>
              <Toggle value="1h">1h</Toggle>
              <Toggle value="6h">6h</Toggle>
              <Toggle value="24h">24h</Toggle>
            </ToggleGroup>
            <Toolbar.Separator />
            <Drawer.Root>
              <Drawer.Trigger render={<Button size="sm" variant="secondary">Inspector</Button>} />
              <Drawer.Portal>
                <Drawer.Backdrop />
                <Drawer.Popup side="right" size="md">
                  <Drawer.Header>
                    <Drawer.Title>Node Diagnostics</Drawer.Title>
                    <Drawer.Close />
                  </Drawer.Header>
                  <Drawer.Body className="space-y-4">
                    <Banner tone="ok" title="All probes healthy">
                      Zero container restarts across the last 24 hours.
                    </Banner>
                    <Progress.Root value={41} tone="accent">
                      <div className="flex items-center justify-between text-xs">
                        <Progress.Label>NVMe volume utilization</Progress.Label>
                        <Progress.Value className="tabular-nums" />
                      </div>
                      <Progress.Track>
                        <Progress.Indicator />
                      </Progress.Track>
                    </Progress.Root>
                  </Drawer.Body>
                </Drawer.Popup>
              </Drawer.Portal>
            </Drawer.Root>

            <Dialog.Root>
              <Dialog.Trigger render={<Button size="sm" variant="primary">Reconcile</Button>} />
              <Dialog.Portal>
                <Dialog.Backdrop />
                <Dialog.Popup>
                  <Dialog.Header>
                    <div className="space-y-1">
                      <Dialog.Title>Trigger cluster reconcile</Dialog.Title>
                      <Dialog.Description>
                        Syncs all kustomizations against the latest main branch revision.
                      </Dialog.Description>
                    </div>
                    <Dialog.Close />
                  </Dialog.Header>
                  <Dialog.Body className="flex justify-end gap-2">
                    <Dialog.Close render={<Button size="sm" variant="secondary">Cancel</Button>} />
                    <Dialog.Close render={<Button size="sm" variant="primary">Run sync</Button>} />
                  </Dialog.Body>
                </Dialog.Popup>
              </Dialog.Portal>
            </Dialog.Root>
          </Toolbar.Root>
        </div>
      </header>

      <main className="mx-auto flex max-w-6xl flex-col gap-6 px-6 py-6">
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          <Card>
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>CPU Utilization</span>
              <Badge tone="ok">
                Nominal
              </Badge>
            </div>
            <div className="min-w-0 flex-1 space-y-3">
              <div className="text-2xl font-semibold tabular-nums text-ink">24.6%</div>
              <Progress.Root value={25} size="sm" tone="ok" aria-label="CPU utilization">
                <Progress.Track>
                  <Progress.Indicator />
                </Progress.Track>
              </Progress.Root>
            </div>
          </Card>

          <Card>
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>Memory Allocation</span>
              <Badge tone="warn">
                Warm
              </Badge>
            </div>
            <div className="min-w-0 flex-1 space-y-3">
              <div className="text-2xl font-semibold tabular-nums text-ink">71.2%</div>
              <Progress.Root value={71} size="sm" tone="warn" aria-label="Memory allocation">
                <Progress.Track>
                  <Progress.Indicator />
                </Progress.Track>
              </Progress.Root>
            </div>
          </Card>

          <Card>
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>Pending Rollouts</span>
              <Badge tone="info">
                Active
              </Badge>
            </div>
            <div className="min-w-0 flex-1 space-y-3">
              <div className="text-2xl font-semibold tabular-nums text-ink">2 / 3</div>
              <Progress.Root value={67} size="sm" tone="accent" aria-label="Pending rollouts">
                <Progress.Track>
                  <Progress.Indicator />
                </Progress.Track>
              </Progress.Root>
            </div>
          </Card>
        </div>

        <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
          <Card className="lg:col-span-2">
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
              <span>Workload Health</span>
              <Badge tone="neutral">
                Core Services
              </Badge>
            </div>
            <div className="min-w-0 flex-1">
              <Accordion.Root defaultValue={['ingress']}>
                <Accordion.Item value="ingress">
                  <Accordion.Header>
                    <Accordion.Trigger>Gateway &amp; Ingress — 100% healthy</Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel>
                    TLS certificates valid for 74 days. Median upstream response time 11 ms.
                  </Accordion.Panel>
                </Accordion.Item>
                <Accordion.Item value="storage">
                  <Accordion.Header>
                    <Accordion.Trigger>Database &amp; Storage — 100% healthy</Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel>
                    Primary instance streaming cleanly with WAL archiving verified 12 minutes ago.
                  </Accordion.Panel>
                </Accordion.Item>
                <Accordion.Item value="workers">
                  <Accordion.Header>
                    <Accordion.Trigger>Background Workers — 2 active jobs</Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel>
                    Queue depth 0. Average job completion time 4.2 seconds.
                  </Accordion.Panel>
                </Accordion.Item>
              </Accordion.Root>
            </div>
          </Card>

          <div className="flex flex-col gap-4">
            <div className="flex min-w-0 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border px-4 py-6 text-center text-xs text-ink">
              <span aria-hidden="true" className="inline-flex shrink-0 text-ink-muted">
                {EMPTY_ALERTS_ICON}
              </span>
              <div className="max-w-md min-w-0 space-y-1">
                <div className="text-xs font-semibold text-ink">Zero active incidents</div>
                <p className="text-xs leading-5 text-ink-muted">
                  All alert monitors are green across the fleet.
                </p>
              </div>
            </div>
            <Card>
              <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
                <span>Live Log Stream</span>
                <Badge tone="accent">
                  Loading
                </Badge>
              </div>
              <div className="min-w-0 flex-1 space-y-2.5">
                <Skeleton variant="line" className="w-3/4" />
                <Skeleton variant="line" className="w-full" />
                <Skeleton variant="line" className="w-2/3" />
              </div>
            </Card>
          </div>
        </div>
      </main>
    </div>
  ),
};

const MIRRORMERE_AGENDA = [
  { id: 'standup', time: '08:30', title: 'Morning standup', detail: 'Calendar · 30m' },
  { id: 'groceries', time: '11:00', title: 'Grocery pickup', detail: 'Errands · Market' },
  { id: 'hvac-filter', time: '15:30', title: 'Replace HVAC filter', detail: 'Household · Utility' },
  { id: 'dinner', time: '19:00', title: 'Family dinner', detail: 'Home · Kitchen' },
] as const;

const MIRRORMERE_DEVICES = [
  { id: 'front-door', name: 'Front Door', status: 'Locked', healthy: true },
  { id: 'thermostat', name: 'Thermostat', status: '71°F', healthy: true },
  { id: 'living-lights', name: 'Living Lights', status: 'Dimmed', healthy: true },
  { id: 'patio-camera', name: 'Patio Camera', status: 'Offline', healthy: false },
] as const;

const MIRRORMERE_ROUTINES = [
  { id: 'morning-scene', name: 'Morning Scene', detail: 'Lights 80% · blinds open', enabled: true },
  { id: 'quiet-hours', name: 'Quiet Hours', detail: 'Mute chimes after 9:00 PM', enabled: true },
  { id: 'away-mode', name: 'Away Mode', detail: 'Lock doors · eco climate', enabled: false },
] as const;

function MirrormereDisplayPreview() {
  const [enabledRoutines, setEnabledRoutines] = useState<Record<string, boolean>>(() =>
    Object.fromEntries(MIRRORMERE_ROUTINES.map((routine) => [routine.id, routine.enabled])),
  );

  const activeRoutineCount = MIRRORMERE_ROUTINES.filter((routine) => enabledRoutines[routine.id]).length;
  const offlineCount = MIRRORMERE_DEVICES.filter((device) => !device.healthy).length;

  return (
    <div className="min-h-screen px-4 py-6 text-ink">
      <main className="mx-auto flex w-full max-w-md flex-col gap-4">
        <Card>
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0 space-y-1">
              <Text as="div" size="xs" tone="muted" uppercase>
                Home Display
              </Text>
              <Heading level={1} size="lg">
                Thursday, May 14
              </Heading>
              <Text size="xs" tone="muted">
                Living room kiosk · Portrait view
              </Text>
            </div>
            <div className="shrink-0 text-right">
              <Heading as="div" size="2xl" className="tabular-nums">
                68°F
              </Heading>
              <Text as="div" size="xs" tone="muted">
                Partly cloudy
              </Text>
              <Text as="div" size="xs" tone="muted" tabular>
                H 72° · L 54°
              </Text>
            </div>
          </div>

          <Separator />

          <div className="flex items-center justify-between gap-2">
            <Badge tone="neutral">Updated 2m ago</Badge>
            <Button variant="ghost" size="sm">
              Refresh
            </Button>
          </div>
        </Card>

        <Card>
          <div className="flex min-w-0 items-center justify-between gap-2">
            <Heading level={2} size="sm">
              Home Status
            </Heading>
            {offlineCount > 0 ? (
              <Badge tone="danger" dot>
                {offlineCount} Offline
              </Badge>
            ) : (
              <span className="inline-flex items-center gap-1.5 text-xs text-ink-muted">
                <StatusDot tone="ok" aria-label="All online" />
                <span aria-hidden="true">All online</span>
              </span>
            )}
          </div>

          <div className="flex min-w-0 flex-col">
            {MIRRORMERE_DEVICES.map((device, index) => {
              const isFirst = index === 0;
              const isLast = index === MIRRORMERE_DEVICES.length - 1;
              return (
                <div key={device.id}>
                  {isFirst ? null : <Separator />}
                  <div
                    className={`flex items-center justify-between gap-3 py-2.5 ${isFirst ? 'pt-0' : ''} ${isLast ? 'pb-0' : ''}`}
                  >
                    <Text as="span" size="sm" weight="medium" truncate>
                      {device.name}
                    </Text>
                    {device.healthy ? (
                      <span className="inline-flex shrink-0 items-center gap-1.5">
                        <StatusDot tone="ok" aria-label={device.status} />
                        <Text as="span" size="xs" tone="muted" aria-hidden="true">
                          {device.status}
                        </Text>
                      </span>
                    ) : (
                      <Badge tone="danger" dot>
                        {device.status}
                      </Badge>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </Card>

        <Card>
          <div className="flex min-w-0 items-center justify-between gap-2">
            <Heading level={2} size="sm">
              Today&apos;s Agenda
            </Heading>
            <Badge tone="neutral">{MIRRORMERE_AGENDA.length} Events</Badge>
          </div>

          <div className="flex min-w-0 flex-col">
            {MIRRORMERE_AGENDA.map((item, index) => {
              const isFirst = index === 0;
              const isLast = index === MIRRORMERE_AGENDA.length - 1;
              return (
                <div key={item.id}>
                  {isFirst ? null : <Separator />}
                  <div
                    className={`flex items-start gap-3 py-2.5 ${isFirst ? 'pt-0' : ''} ${isLast ? 'pb-0' : ''}`}
                  >
                    <Text as="span" size="xs" tone="muted" mono tabular className="w-12 shrink-0 pt-0.5">
                      {item.time}
                    </Text>
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <Text as="div" size="sm" weight="medium" truncate>
                        {item.title}
                      </Text>
                      <Text as="div" size="xs" tone="muted" truncate>
                        {item.detail}
                      </Text>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        </Card>

        <Card>
          <div className="flex min-w-0 items-center justify-between gap-2">
            <Heading level={2} size="sm">
              Quick Routines
            </Heading>
            <Badge tone="neutral">{activeRoutineCount} Active</Badge>
          </div>

          <div className="flex min-w-0 flex-col">
            {MIRRORMERE_ROUTINES.map((routine, index) => {
              const checked = enabledRoutines[routine.id] ?? false;
              const isFirst = index === 0;
              const isLast = index === MIRRORMERE_ROUTINES.length - 1;
              return (
                <div key={routine.id}>
                  {isFirst ? null : <Separator />}
                  <div
                    className={`flex items-center justify-between gap-3 py-2.5 ${isFirst ? 'pt-0' : ''} ${isLast ? 'pb-0' : ''}`}
                  >
                    <div className="min-w-0 space-y-0.5">
                      <Text as="div" size="sm" weight="medium" truncate>
                        {routine.name}
                      </Text>
                      <Text as="div" size="xs" tone="muted" truncate>
                        {routine.detail}
                      </Text>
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

          <Separator />

          <div className="flex items-center justify-end gap-2">
            <Button variant="secondary" size="sm">
              All Scenes
            </Button>
            <Button variant="primary" size="sm">
              Good Night
            </Button>
          </div>
        </Card>
      </main>
    </div>
  );
}

export const MirrormereDisplay: Story = {
  render: () => <MirrormereDisplayPreview />,
};
