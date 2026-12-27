import type { Meta, StoryObj } from '@storybook/react-vite';
import { Select } from './Select';

const meta: Meta = {
  title: 'Primitives/Select',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-4">
      <Select.Root defaultValue="dark" size="md">
        <Select.Trigger aria-label="Theme" className="w-48">
          <Select.Value />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner>
            <Select.Popup>
              <Select.Item value="dark">Dark (Mocha)</Select.Item>
              <Select.Item value="light">Light (Polar Slate)</Select.Item>
              <Select.Item value="system" disabled>
                System (Unavailable)
              </Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>

      <Select.Root defaultValue="sm" size="sm">
        <Select.Trigger aria-label="Density" className="w-40">
          <Select.Value />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner>
            <Select.Popup>
              <Select.Item value="sm">Compact</Select.Item>
              <Select.Item value="md">Comfortable</Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>
    </div>
  ),
};
