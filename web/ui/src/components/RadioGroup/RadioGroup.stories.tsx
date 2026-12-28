import type { Meta, StoryObj } from '@storybook/react-vite';
import { Radio, RadioGroup } from './RadioGroup';

const meta: Meta = {
  title: 'Primitives/RadioGroup',
};

export default meta;
type Story = StoryObj;

export const Inline: Story = {
  render: () => (
    <RadioGroup aria-label="Theme mode" defaultValue="dark">
      <label className="flex items-center gap-2 text-sm text-ink">
        <Radio.Root value="dark">
          <Radio.Indicator />
        </Radio.Root>
        Dark (Mocha)
      </label>
      <label className="flex items-center gap-2 text-sm text-ink">
        <Radio.Root value="light">
          <Radio.Indicator />
        </Radio.Root>
        Light (Polar Slate)
      </label>
      <label className="flex items-center gap-2 text-sm text-ink-muted">
        <Radio.Root value="system" disabled>
          <Radio.Indicator />
        </Radio.Root>
        System (disabled)
      </label>
    </RadioGroup>
  ),
};

export const Cards: Story = {
  render: () => (
    <RadioGroup aria-label="Deployment strategy" variant="card" defaultValue="canary" className="max-w-md">
      <Radio.Root value="canary">
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium text-ink">Canary rollout</div>
          <div className="text-xs text-ink-muted">Shift 10% of traffic before full promotion.</div>
        </div>
        <Radio.Indicator className="mt-0.5 text-xs font-medium">Active</Radio.Indicator>
      </Radio.Root>
      <Radio.Root value="rolling">
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium text-ink">Rolling update</div>
          <div className="text-xs text-ink-muted">Replace pods gradually with zero downtime.</div>
        </div>
        <Radio.Indicator className="mt-0.5 text-xs font-medium">Active</Radio.Indicator>
      </Radio.Root>
    </RadioGroup>
  ),
};
