import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from './Badge';

const meta: Meta<typeof Badge> = {
  title: 'Primitives/Badge',
  component: Badge,
  args: {
    children: 'Healthy',
    tone: 'ok',
    size: 'md',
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
    shape: {
      control: 'select',
      options: ['pill', 'square'],
    },
    surface: {
      control: 'select',
      options: ['default', 'media', 'media-strong'],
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
        <Badge size="sm" tone="neutral">
          Neutral
        </Badge>
        <Badge size="sm" tone="accent">
          Accent
        </Badge>
        <Badge size="sm" tone="ok">
          Healthy
        </Badge>
        <Badge size="sm" tone="info">
          Syncing
        </Badge>
        <Badge size="sm" tone="warn">
          Degraded
        </Badge>
        <Badge size="sm" tone="danger">
          Failed
        </Badge>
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
        <Badge size="xs" tone="accent">
          12
        </Badge>
        <Badge size="xs" shape="square" tone="info">
          BETA
        </Badge>
      </div>
      <div className="flex flex-wrap items-center gap-2 rounded-xl bg-media-stage p-3">
        <Badge surface="media" size="sm" dot="pulse">
          LIVE
        </Badge>
        <Badge surface="media-strong" size="sm">
          1080p
        </Badge>
      </div>
    </div>
  ),
};
