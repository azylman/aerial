import type { Meta, StoryObj } from '@storybook/react-vite';
import { ThemeToggle } from './ThemeToggle';

const meta: Meta<typeof ThemeToggle> = {
  title: 'Primitives/ThemeToggle',
  component: ThemeToggle,
  args: {
    variant: 'icon',
    includeAuto: false,
    size: 'md',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['icon', 'pill', 'segmented'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md', 'touch'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const AllVariants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-4">
      <ThemeToggle variant="icon" />
      <ThemeToggle variant="pill" includeAuto />
      <ThemeToggle variant="segmented" />
      <ThemeToggle variant="segmented" includeAuto />
    </div>
  ),
};
