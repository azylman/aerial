import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { EmptyState } from './EmptyState';

const EMPTY_ICON = (
  <svg aria-hidden="true" className="size-8" viewBox="0 0 24 24" fill="none">
    <rect x="3" y="5" width="18" height="14" rx="2" stroke="currentColor" strokeWidth="1.5" />
    <path
      d="M3 10h18M8 15h4"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
    />
  </svg>
);

const meta: Meta<typeof EmptyState> = {
  title: 'Primitives/EmptyState',
  component: EmptyState,
  args: {
    variant: 'card',
    size: 'md',
    title: 'No schedules found',
    description: 'Create a recurring schedule or one-shot reminder to see it listed here.',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['card', 'inline', 'dashed'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
    layout: {
      control: 'select',
      options: ['vertical', 'horizontal'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  args: {
    icon: EMPTY_ICON,
    action: <Button size="sm">New schedule</Button>,
  },
};

export const DashedFilterEmpty: Story = {
  args: {
    variant: 'dashed',
    live: true,
    icon: EMPTY_ICON,
    title: 'No matching builds',
    description: 'Try clearing the status filter or searching with another term.',
    action: (
      <Button size="sm" variant="secondary">
        Clear filters
      </Button>
    ),
  },
};

export const HorizontalIdleCard: Story = {
  args: {
    variant: 'card',
    layout: 'horizontal',
    size: 'sm',
    pulse: true,
    title: 'Waiting for events',
    description: 'New deployments will appear here automatically.',
    action: (
      <Button size="sm" variant="ghost">
        Refresh
      </Button>
    ),
  },
};

export const Inline: Story = {
  args: {
    variant: 'inline',
    size: 'sm',
    title: 'No recent errors',
    description: 'All checks passed in the last 24 hours.',
  },
};
