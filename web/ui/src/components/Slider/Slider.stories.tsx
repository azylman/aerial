import type { Meta, StoryObj } from '@storybook/react-vite';
import { Slider } from './Slider';

const meta: Meta = {
  title: 'Primitives/Slider',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex max-w-md flex-col gap-6">
      <Slider.Root defaultValue={65} min={0} max={100}>
        <div className="flex items-center justify-between">
          <Slider.Label>Confidence threshold</Slider.Label>
          <Slider.Value />
        </div>
        <Slider.Control>
          <Slider.Track>
            <Slider.Indicator />
            <Slider.Thumb getAriaValueText={(formatted) => `${formatted} percent`} />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>

      <Slider.Root defaultValue={30} disabled>
        <div className="flex items-center justify-between">
          <Slider.Label>Locked threshold</Slider.Label>
          <Slider.Value />
        </div>
        <Slider.Control>
          <Slider.Track>
            <Slider.Indicator />
            <Slider.Thumb />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>
    </div>
  ),
};

export const Range: Story = {
  render: () => (
    <div className="max-w-md">
      <Slider.Root defaultValue={[20, 80]} min={0} max={100}>
        <div className="flex items-center justify-between">
          <Slider.Label>Active hours</Slider.Label>
          <Slider.Value />
        </div>
        <Slider.Control>
          <Slider.Track>
            <Slider.Indicator />
            <Slider.Thumb index={0} getAriaLabel={() => 'Start hour'} />
            <Slider.Thumb index={1} getAriaLabel={() => 'End hour'} />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>
    </div>
  ),
};

export const Touch: Story = {
  render: () => (
    <div className="max-w-md">
      <Slider.Root defaultValue={72} min={50} max={90} size="md" touchTarget>
        <div className="flex items-center justify-between">
          <Slider.Label>Target temperature</Slider.Label>
          <Slider.Value />
        </div>
        <Slider.Control>
          <Slider.Track>
            <Slider.Indicator />
            <Slider.Thumb getAriaValueText={(formatted) => `${formatted} degrees`} />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>
    </div>
  ),
};
