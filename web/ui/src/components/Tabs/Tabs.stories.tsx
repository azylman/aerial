import type { Meta, StoryObj } from '@storybook/react-vite';
import { Tabs } from './Tabs';

const meta: Meta = {
  title: 'Primitives/Tabs',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Tabs.Root defaultValue="overview" className="max-w-lg">
      <Tabs.List aria-label="Workspace views">
        <Tabs.Tab value="overview">Overview</Tabs.Tab>
        <Tabs.Tab value="builds">Builds</Tabs.Tab>
        <Tabs.Tab value="schedules">Schedules</Tabs.Tab>
        <Tabs.Tab value="disabled" disabled>
          Audit
        </Tabs.Tab>
        <Tabs.Indicator />
      </Tabs.List>
      <Tabs.Panel value="overview" keepMounted className="rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        Overview panel kept mounted in the DOM.
      </Tabs.Panel>
      <Tabs.Panel value="builds" keepMounted className="rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        Active builds and recent completions.
      </Tabs.Panel>
      <Tabs.Panel value="schedules" keepMounted className="rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        Recurring jobs and event watches.
      </Tabs.Panel>
    </Tabs.Root>
  ),
};

export const Vertical: Story = {
  render: () => (
    <Tabs.Root defaultValue="general" orientation="vertical" className="max-w-lg">
      <Tabs.List aria-label="Settings sections">
        <Tabs.Tab value="general">General</Tabs.Tab>
        <Tabs.Tab value="notifications">Notifications</Tabs.Tab>
        <Tabs.Tab value="security">Security</Tabs.Tab>
        <Tabs.Indicator />
      </Tabs.List>
      <Tabs.Panel value="general" className="flex-1 rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        General preferences.
      </Tabs.Panel>
      <Tabs.Panel value="notifications" className="flex-1 rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        Notification routing rules.
      </Tabs.Panel>
      <Tabs.Panel value="security" className="flex-1 rounded-lg border border-border bg-surface p-4 text-sm text-ink-muted">
        Access and audit controls.
      </Tabs.Panel>
    </Tabs.Root>
  ),
};

export const Touch: Story = {
  render: () => (
    <Tabs.Root defaultValue="rooms" size="touch" className="max-w-lg">
      <Tabs.List aria-label="Kiosk views">
        <Tabs.Tab value="rooms">Rooms</Tabs.Tab>
        <Tabs.Tab value="scenes">Scenes</Tabs.Tab>
        <Tabs.Tab value="climate">Climate</Tabs.Tab>
        <Tabs.Indicator />
      </Tabs.List>
      <Tabs.Panel value="rooms" className="rounded-lg border border-border bg-surface p-4 text-base text-ink-muted">
        Room lighting and presence controls.
      </Tabs.Panel>
      <Tabs.Panel value="scenes" className="rounded-lg border border-border bg-surface p-4 text-base text-ink-muted">
        Quick scene triggers sized for touch kiosks.
      </Tabs.Panel>
      <Tabs.Panel value="climate" className="rounded-lg border border-border bg-surface p-4 text-base text-ink-muted">
        HVAC and fan schedules.
      </Tabs.Panel>
    </Tabs.Root>
  ),
};
