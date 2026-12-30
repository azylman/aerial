import type { Meta, StoryObj } from '@storybook/react-vite';
import { Meter } from './Meter';

const meta: Meta = {
  title: 'Primitives/Meter',
};

export default meta;
type Story = StoryObj;

export const Capacities: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-5">
      {(
        [
          { tone: 'accent', label: 'API quota', value: 42 },
          { tone: 'ok', label: 'Battery charge', value: 94 },
          { tone: 'warn', label: 'Node memory', value: 74 },
          { tone: 'danger', label: 'NVMe disk usage', value: 88 },
        ] as const
      ).map(({ tone, label, value }) => (
        <Meter.Root key={tone} value={value} tone={tone}>
          <div className="flex items-center justify-between">
            <Meter.Label>{label}</Meter.Label>
            <Meter.Value />
          </div>
          <Meter.Track>
            <Meter.Indicator />
          </Meter.Track>
        </Meter.Root>
      ))}
    </div>
  ),
};

export const Small: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-4">
      <Meter.Root value={62} size="sm" tone="ok">
        <div className="flex items-center justify-between">
          <Meter.Label>Cache utilization</Meter.Label>
          <Meter.Value />
        </div>
        <Meter.Track>
          <Meter.Indicator />
        </Meter.Track>
      </Meter.Root>
    </div>
  ),
};
