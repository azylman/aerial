import type { Meta, StoryObj } from '@storybook/react-vite';
import { BrandMark } from './BrandMark';

const meta: Meta<typeof BrandMark> = {
  title: 'Primitives/BrandMark',
  component: BrandMark,
  args: {
    variant: 'gradient',
    size: 'lg',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['gradient', 'flat', 'monochrome'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'lg'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Variants: Story = {
  render: () => (
    <div className="flex items-center gap-4 text-ink">
      <BrandMark variant="gradient" size="lg" aria-label="Aerial gradient mark" />
      <BrandMark variant="monochrome" size="lg" aria-label="Aerial flat mark" />
      <BrandMark variant="monochrome" size="lg" aria-label="Aerial monochrome mark" />
    </div>
  ),
};

export const Sizes: Story = {
  render: () => (
    <div className="flex items-center gap-4">
      <BrandMark size="sm" />
      <BrandMark size="sm" />
      <BrandMark size="md" />
      <BrandMark size="lg" />
    </div>
  ),
};
