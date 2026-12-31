import type { Meta, StoryObj } from '@storybook/react-vite';
import { CopyButton } from './CopyButton';

const meta: Meta<typeof CopyButton> = {
  title: 'Primitives/CopyButton',
  component: CopyButton,
  args: {
    value: 'bazel test //web/ui:all',
    label: 'Copy command',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Labeled: Story = {};

export const Variants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <CopyButton value="bazel test //web/ui:all" />
      <CopyButton value="bazel test //web/ui:all" />
      <CopyButton value="bazel test //web/ui:all" label="Copy" />
      <CopyButton
        value="bazel test //web/ui:all"
        label="Copy command"
      />
    </div>
  ),
};
