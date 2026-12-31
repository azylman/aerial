import type { Meta, StoryObj } from '@storybook/react-vite';
import { Icon, ICON_NAMES } from './Icon';

const meta: Meta<typeof Icon> = {
  title: 'Primitives/Icon',
  component: Icon,
  args: {
    name: 'sparkle',
    size: 20,
  },
  argTypes: {
    name: {
      control: 'select',
      options: [...ICON_NAMES],
    },
    size: {
      control: { type: 'number', min: 10, max: 48, step: 2 },
    },
    label: {
      control: 'text',
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Gallery: Story = {
  render: () => (
    <div className="grid grid-cols-4 gap-3 sm:grid-cols-6 md:grid-cols-8">
      {ICON_NAMES.map((name) => (
        <div
          key={name}
          className="flex flex-col items-center gap-1.5 rounded-lg border border-border bg-surface p-3 text-ink"
        >
          <Icon name={name} size={20} />
          <span className="max-w-full truncate font-mono text-[10px] text-ink-muted">{name}</span>
        </div>
      ))}
    </div>
  ),
};
