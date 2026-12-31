import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from './Badge';

const meta: Meta<typeof Badge> = {
  title: 'Primitives/Badge',
  component: Badge,
  args: {
    children: 'Healthy',
    tone: 'ok',
  },
  argTypes: {
    tone: {
      control: 'select',
      options: ['neutral', 'accent', 'ok', 'info', 'warn', 'danger', 'media'],
    },
    dot: {
      control: 'select',
      options: [false, true, 'pulse'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const AllTones: Story = {
  render: () => (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone="neutral">Neutral</Badge>
        <Badge tone="accent">Accent</Badge>
        <Badge tone="ok">Healthy</Badge>
        <Badge tone="info">Syncing</Badge>
        <Badge tone="warn">Degraded</Badge>
        <Badge tone="danger">Failed</Badge>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Badge dot tone="ok">
          Connected
        </Badge>
        <Badge dot="pulse" tone="info">
          Syncing
        </Badge>
        <Badge dot="pulse" tone="warn">
          Reconnecting
        </Badge>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone="accent">12</Badge>
        <Badge tone="info">BETA</Badge>
      </div>
      <div className="flex flex-wrap items-center gap-2 rounded-xl bg-media-stage p-3">
        <Badge tone="media" dot="pulse">
          LIVE
        </Badge>
        <Badge tone="media">1080p</Badge>
      </div>
    </div>
  ),
};
