import type { Meta, StoryObj } from '@storybook/react-vite';
import { StatusDot } from './StatusDot';

const meta: Meta<typeof StatusDot> = {
  title: 'Primitives/StatusDot',
  component: StatusDot,
  args: {
    tone: 'ok',
    size: 'sm',
    pulse: false,
    ring: false,
  },
  argTypes: {
    tone: {
      control: 'select',
      options: ['neutral', 'accent', 'ok', 'info', 'warn', 'danger'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Tones: Story = {
  render: () => (
    <div className="flex items-center gap-4">
      <StatusDot tone="neutral" aria-label="Neutral" />
      <StatusDot tone="accent" aria-label="Accent" />
      <StatusDot tone="ok" aria-label="Online" />
      <StatusDot tone="info" aria-label="Info" />
      <StatusDot tone="warn" aria-label="Warning" />
      <StatusDot tone="danger" aria-label="Error" />
      <StatusDot color="#ff6b9d" aria-label="Custom color" />
    </div>
  ),
};

export const PulseAndRing: Story = {
  render: () => (
    <div className="flex items-center gap-4">
      <StatusDot tone="ok" size="md" pulse aria-label="Live" />
      <StatusDot tone="warn" size="md" ring aria-label="Degraded" />
      <StatusDot tone="accent" size="md" pulse ring aria-label="Syncing" />
    </div>
  ),
};
