import type { Meta, StoryObj } from '@storybook/react-vite';
import { Separator } from './Separator';

const meta: Meta = {
  title: 'Primitives/Separator',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex w-72 flex-col gap-3 text-sm text-ink">
      <div>Above</div>
      <Separator />
      <div>Below</div>
      <div className="flex h-6 items-center gap-3">
        <span>Left</span>
        <Separator orientation="vertical" />
        <span>Right</span>
      </div>
    </div>
  ),
};
