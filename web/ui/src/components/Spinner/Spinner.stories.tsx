import type { Meta, StoryObj } from '@storybook/react-vite';
import { Spinner } from './Spinner';

const meta: Meta<typeof Spinner> = {
  title: 'Primitives/Spinner',
  component: Spinner,
  args: {
    size: 'md',
    srOnly: true,
  },
  argTypes: {
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'lg'],
    },
    srOnly: {
      control: 'boolean',
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  args: {
    label: 'Loading',
  },
};

export const WithVisibleLabel: Story = {
  args: {
    size: 'sm',
    label: 'Checking connection...',
    srOnly: false,
  },
};

export const AllSizes: Story = {
  render: () => (
    <div className="flex items-center gap-6 text-accent">
      <Spinner size="sm" label="Extra small" />
      <Spinner size="sm" label="Small" />
      <Spinner size="md" label="Medium" />
      <Spinner size="md" label="Large" />
    </div>
  ),
};
