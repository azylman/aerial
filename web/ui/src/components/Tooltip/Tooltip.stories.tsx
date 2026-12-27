import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Tooltip } from './Tooltip';

const meta: Meta = {
  title: 'Primitives/Tooltip',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Tooltip.Provider delay={150}>
      <div className="flex items-center gap-4 p-8">
        <Tooltip.Root>
          <Tooltip.Trigger render={<Button variant="secondary">Hover for details</Button>} />
          <Tooltip.Portal>
            <Tooltip.Positioner side="top">
              <Tooltip.Popup>Gracefully reloads active configuration.</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </div>
    </Tooltip.Provider>
  ),
};
