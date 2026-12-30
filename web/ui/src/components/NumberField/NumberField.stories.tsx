import type { Meta, StoryObj } from '@storybook/react-vite';
import { NumberField } from './NumberField';

const meta: Meta = {
  title: 'Primitives/NumberField',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex flex-col gap-4">
      <NumberField.Root defaultValue={5} min={0} max={20}>
        <NumberField.ScrubArea>
          <span>Retries</span>
          <NumberField.ScrubAreaCursor />
        </NumberField.ScrubArea>
        <NumberField.Group>
          <NumberField.Decrement />
          <NumberField.Input aria-label="Retries" />
          <NumberField.Increment />
        </NumberField.Group>
      </NumberField.Root>
      <NumberField.Root size="sm" defaultValue={30} min={5} max={120} step={5}>
        <NumberField.Group>
          <NumberField.Decrement />
          <NumberField.Input aria-label="Timeout seconds" />
          <NumberField.Increment />
        </NumberField.Group>
      </NumberField.Root>
    </div>
  ),
};
