import type { Meta, StoryObj } from '@storybook/react-vite';
import { Kbd } from './Kbd';

const meta: Meta<typeof Kbd> = {
  title: 'Primitives/Kbd',
  component: Kbd,
  args: {
    size: 'md',
    children: 'K',
  },
  argTypes: {
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const ShortcutCombo: Story = {
  render: () => (
    <div className="flex items-center gap-3 text-sm text-ink-muted">
      <span className="inline-flex items-center gap-1">
        <Kbd>Ctrl</Kbd>
        <span>+</span>
        <Kbd>K</Kbd>
      </span>
      <span className="inline-flex items-center gap-1">
        <Kbd size="sm">/</Kbd>
        <span>Search</span>
      </span>
      <Kbd size="sm">Esc</Kbd>
    </div>
  ),
};
