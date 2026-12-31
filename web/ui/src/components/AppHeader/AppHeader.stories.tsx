import type { Meta, StoryObj } from '@storybook/react-vite';
import { BrandMark } from '../BrandMark/BrandMark';
import { Button } from '../Button/Button';
import { ThemeToggle } from '../ThemeToggle/ThemeToggle';
import { AppHeader } from './AppHeader';

const meta: Meta<typeof AppHeader> = {
  title: 'Layout/AppHeader',
  component: AppHeader,
  args: {
    variant: 'bar',
    sticky: true,
    maxWidth: 'xl',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['bar', 'floating', 'transparent'],
    },
    maxWidth: {
      control: 'select',
      options: ['sm', 'md', 'lg', 'xl', 'full'],
    },
    sticky: { control: 'boolean' },
    blur: { control: 'boolean' },
  },
  parameters: {
    layout: 'fullscreen',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  render: (args) => (
    <div className="min-h-48">
      <AppHeader {...args}>
        <div className="flex min-w-0 items-center gap-2.5">
          <BrandMark size="sm" />
          <span className="truncate text-sm font-semibold">Aerial</span>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="secondary" size="sm">
            Docs
          </Button>
          <ThemeToggle variant="icon" size="sm" />
        </div>
      </AppHeader>
    </div>
  ),
};

export const Variants: Story = {
  render: () => (
    <div className="space-y-6 p-4">
      <AppHeader variant="bar" sticky={false} maxWidth="full">
        <span className="text-sm font-semibold">Bar Header</span>
      </AppHeader>
      <AppHeader variant="floating" sticky={false} maxWidth="lg">
        <span className="text-sm font-semibold">Floating Header</span>
      </AppHeader>
      <AppHeader variant="transparent" sticky={false} maxWidth="md">
        <span className="text-sm font-semibold">Transparent Header</span>
      </AppHeader>
    </div>
  ),
};
