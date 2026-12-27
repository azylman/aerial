import type { Meta, StoryObj } from '@storybook/react-vite';
import { CopyButton } from './CopyButton';

const meta: Meta<typeof CopyButton> = {
  title: 'Primitives/CopyButton',
  component: CopyButton,
  args: {
    value: 'bazel test //web/ui:all',
    variant: 'secondary',
    size: 'md',
    label: 'Copy command',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['ghost', 'secondary'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Labeled: Story = {};

export const Variants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <CopyButton value="bazel test //web/ui:all" variant="ghost" />
      <CopyButton value="bazel test //web/ui:all" variant="secondary" />
      <CopyButton value="bazel test //web/ui:all" variant="ghost" size="sm" label="Copy" />
      <CopyButton
        value="bazel test //web/ui:all"
        variant="secondary"
        size="md"
        label="Copy command"
      />
    </div>
  ),
};
