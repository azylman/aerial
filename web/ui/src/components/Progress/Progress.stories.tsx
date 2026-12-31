import type { Meta, StoryObj } from '@storybook/react-vite';
import { Progress } from './Progress';

const meta: Meta = {
  title: 'Primitives/Progress',
};

export default meta;
type Story = StoryObj;

export const Determinate: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-5">
      {(
        [
          { tone: 'accent', value: 42 },
          { tone: 'ok', value: 100 },
          { tone: 'info', value: 60 },
          { tone: 'warn', value: 74 },
          { tone: 'danger', value: 22 },
        ] as const
      ).map(({ tone, value }) => (
        <Progress.Root key={tone} value={value} tone={tone}>
          <div className="flex items-center justify-between">
            <Progress.Label className="capitalize">{tone} rollout</Progress.Label>
            <Progress.Value />
          </div>
          <Progress.Track>
            <Progress.Indicator />
          </Progress.Track>
        </Progress.Root>
      ))}
    </div>
  ),
};

export const SizesAndIndeterminate: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-5">
      <Progress.Root value={52} size="xs" tone="info">
        <div className="flex items-center justify-between">
          <Progress.Label>Extra small info</Progress.Label>
          <Progress.Value />
        </div>
        <Progress.Track>
          <Progress.Indicator />
        </Progress.Track>
      </Progress.Root>
      <Progress.Root value={68} size="sm" tone="accent">
        <div className="flex items-center justify-between">
          <Progress.Label>Small determinate</Progress.Label>
          <Progress.Value />
        </div>
        <Progress.Track>
          <Progress.Indicator />
        </Progress.Track>
      </Progress.Root>
      <Progress.Root value={null} size="md" tone="accent">
        <Progress.Label>Syncing cluster state</Progress.Label>
        <Progress.Track>
          <Progress.Indicator />
        </Progress.Track>
      </Progress.Root>
    </div>
  ),
};
