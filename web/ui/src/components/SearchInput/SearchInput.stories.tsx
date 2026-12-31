import type { Meta, StoryObj } from '@storybook/react-vite';
import { Kbd } from '../Kbd/Kbd';
import { SearchInput } from './SearchInput';

const meta: Meta<typeof SearchInput> = {
  title: 'Primitives/SearchInput',
  component: SearchInput,
  args: {
    placeholder: 'Search docs...',
    size: 'md',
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

export const WithShortcut: Story = {
  args: {
    placeholder: 'Quick search...',
    shortcut: '⌘K',
  },
};

export const PillAndSizes: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-3">
      <SearchInput size="sm" placeholder="Small search" shortcut={<Kbd>/</Kbd>} />
      <SearchInput size="md" placeholder="Medium search" defaultValue="mocha" />
      <SearchInput size="md" placeholder="Touch pill search" shortcut="⌘K" />
    </div>
  ),
};
