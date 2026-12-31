import type { Meta, StoryObj } from '@storybook/react-vite';
import { Checkbox, CheckboxGroup } from './Checkbox';

const meta: Meta = {
  title: 'Primitives/Checkbox',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex flex-col gap-3">
      <label className="flex items-center gap-2 text-sm text-ink">
        <Checkbox.Root defaultChecked>
          <Checkbox.Indicator />
        </Checkbox.Root>
        <span>Checked</span>
      </label>
      <label className="flex items-center gap-2 text-sm text-ink">
        <Checkbox.Root indeterminate>
          <Checkbox.Indicator />
        </Checkbox.Root>
        <span>Indeterminate</span>
      </label>
      <label className="flex items-center gap-2 text-sm text-ink">
        <Checkbox.Root disabled>
          <Checkbox.Indicator />
        </Checkbox.Root>
        <span>Disabled</span>
      </label>
    </div>
  ),
};

export const Sizes: Story = {
  render: () => (
    <CheckboxGroup aria-label="Sizes" defaultValue={['sm', 'md']}>
      {(['sm', 'md'] as const).map((size) => (
        <label key={size} className="flex items-center gap-2 text-sm text-ink">
          <Checkbox.Root value={size} size={size}>
            <Checkbox.Indicator />
          </Checkbox.Root>
          <span>{size}</span>
        </label>
      ))}
      <label className="flex items-center gap-2 text-sm text-ink">
        <Checkbox.Root value="touch" size="md" touchTarget>
          <Checkbox.Indicator />
        </Checkbox.Root>
        <span>touchTarget</span>
      </label>
    </CheckboxGroup>
  ),
};
