import type { Meta, StoryObj } from '@storybook/react-vite';
import { CodeBlock, InlineCode } from './CodeBlock';

const meta: Meta<typeof CodeBlock> = {
  title: 'Primitives/CodeBlock',
  component: CodeBlock,
  args: {
    language: 'bash',
    code: 'bazel test //web/ui/...',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const WithLabelAndMaxHeight: Story = {
  args: {
    label: 'web/ui/package.json',
    language: 'json',
    maxHeight: 160,
    code: JSON.stringify(
      {
        name: '@aerial/ui',
        private: true,
        exports: {
          './code-block': './src/components/CodeBlock/CodeBlock.tsx',
          './search-input': './src/components/SearchInput/SearchInput.tsx',
          './stepper': './src/components/Stepper/Stepper.tsx',
        },
      },
      null,
      2,
    ),
  },
};

export const Inline: Story = {
  render: () => (
    <p className="text-sm text-ink">
      Run <InlineCode>bazel test //web/ui/...</InlineCode> before submitting.
    </p>
  ),
};
