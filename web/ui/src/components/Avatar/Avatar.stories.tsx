import type { Meta, StoryObj } from '@storybook/react-vite';
import { Avatar } from './Avatar';

const meta: Meta<typeof Avatar> = {
  title: 'Primitives/Avatar',
  component: Avatar,
  args: {
    alt: 'Aerial Unit',
    size: 'md',
    shape: 'circle',
  },
  argTypes: {
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'lg'],
    },
    shape: {
      control: 'select',
      options: ['circle', 'rounded'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const SizesAndShapes: Story = {
  render: () => (
    <div className="flex items-center gap-3">
      <Avatar alt="Unit One" size="xs" />
      <Avatar alt="Unit Two" size="sm" />
      <Avatar alt="Unit Three" size="md" />
      <Avatar alt="Unit Four" size="lg" />
      <Avatar alt="Rounded Unit" size="md" shape="rounded" />
    </div>
  ),
};

export const WithImage: Story = {
  args: {
    alt: 'Sample Avatar',
    src: 'data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"%3E%3Crect width="64" height="64" fill="%236544c6"/%3E%3Ccircle cx="32" cy="24" r="12" fill="%23ffffff"/%3E%3Cpath d="M12 56c4-12 36-12 40 0" fill="%23ffffff"/%3E%3C/svg%3E',
  },
};
