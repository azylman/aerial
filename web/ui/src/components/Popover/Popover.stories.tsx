import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Popover } from './Popover';

const meta: Meta = {
  title: 'Primitives/Popover',
};

export default meta;
type Story = StoryObj;

export const Settings: Story = {
  render: () => (
    <Popover.Root>
      <Popover.Trigger render={<Button variant="secondary">Display settings</Button>} />
      <Popover.Portal>
        <Popover.Positioner>
          <Popover.Popup className="w-72 space-y-3 p-4">
            <div className="flex items-start justify-between gap-2">
              <div className="space-y-1">
                <Popover.Title>Display</Popover.Title>
                <Popover.Description>Tune the kiosk screen.</Popover.Description>
              </div>
              <Popover.Close />
            </div>
            <div className="flex justify-end">
              <Popover.Close>Done</Popover.Close>
            </div>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  ),
};

export const Menu: Story = {
  render: () => (
    <Popover.Root>
      <Popover.Trigger render={<Button variant="primary">Actions</Button>} />
      <Popover.Portal>
        <Popover.Positioner side="bottom" align="start">
          <Popover.Popup className="flex w-48 flex-col gap-1 p-2">
            <Popover.Arrow />
            {['Refresh', 'Mute', 'Restart'].map((label) => (
              <Popover.Close
                key={label}
                render={<Button variant="secondary">{label}</Button>}
              />
            ))}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  ),
};
