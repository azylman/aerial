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
  PasswordField,
  Progress,
  Radio,
  RadioGroup,
  Select,
  Skeleton,
  Slider,
  Switch,
  Tabs,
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
          <Badge tone="ok" size="sm">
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
                <Badge tone="neutral" size="sm">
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
            <Badge tone="ok" size="sm">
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
              <Badge tone="ok" size="sm">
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
              <Badge tone="warn" size="sm">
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
              <Badge tone="info" size="sm">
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
              <Badge tone="neutral" size="sm">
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
                <Badge tone="accent" size="sm">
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
