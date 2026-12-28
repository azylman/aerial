import type { Meta, StoryObj } from '@storybook/react-vite';
import { Accordion } from './Accordion';

const meta: Meta = {
  title: 'Primitives/Accordion',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Accordion.Root defaultValue={['runtime']} className="max-w-lg">
      <Accordion.Item value="runtime">
        <Accordion.Header>
          <Accordion.Trigger>Runtime configuration</Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel>
          Cluster services reconcile declaratively from the Git repository with automatic
          rollback on failed health checks.
        </Accordion.Panel>
      </Accordion.Item>
      <Accordion.Item value="observability">
        <Accordion.Header>
          <Accordion.Trigger>Observability stack</Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel>
          Metrics, logs, and distributed traces are collected centrally with 30-day retention.
        </Accordion.Panel>
      </Accordion.Item>
      <Accordion.Item value="legacy" disabled>
        <Accordion.Header>
          <Accordion.Trigger>Archived controls (disabled)</Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel>No longer configurable.</Accordion.Panel>
      </Accordion.Item>
    </Accordion.Root>
  ),
};

export const Multiple: Story = {
  render: () => (
    <Accordion.Root multiple defaultValue={['one', 'two']} className="max-w-lg">
      <Accordion.Item value="one">
        <Accordion.Header>
          <Accordion.Trigger>First section</Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel>Multiple panels may remain expanded at once.</Accordion.Panel>
      </Accordion.Item>
      <Accordion.Item value="two">
        <Accordion.Header>
          <Accordion.Trigger>Second section</Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel>Expanded by default alongside the first section.</Accordion.Panel>
      </Accordion.Item>
    </Accordion.Root>
  ),
};
