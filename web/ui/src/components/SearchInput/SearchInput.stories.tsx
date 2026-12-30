import type { Meta, StoryObj } from '@storybook/react-vite';
import { Kbd } from '../Kbd/Kbd';
import { SearchInput } from './SearchInput';

const meta: Meta<typeof SearchInput> = {
  title: 'Primitives/SearchInput',
  component: SearchInput,
  args: {
    placeholder: 'Search docs...',
    shape: 'default',
    size: 'md',
  },
  argTypes: {
    shape: {
      control: 'select',
      options: ['default', 'pill'],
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

export const WithShortcut: Story = {
  args: {
    placeholder: 'Quick search...',
    shortcut: '⌘K',
  },
};

export const PillAndSizes: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-3">
      <SearchInput size="sm" placeholder="Small search" shortcut={<Kbd size="sm">/</Kbd>} />
      <SearchInput size="md" placeholder="Medium search" defaultValue="fairyfloss" />
      <SearchInput size="touch" shape="pill" placeholder="Touch pill search" shortcut="⌘K" />
    </div>
  ),
};
