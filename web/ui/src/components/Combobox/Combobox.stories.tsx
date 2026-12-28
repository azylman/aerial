import type { Meta, StoryObj } from '@storybook/react-vite';
import { Combobox } from './Combobox';

const meta: Meta = {
  title: 'Primitives/Combobox',
};

export default meta;
type Story = StoryObj;

const SERVICES = ['eri', 'synapse', 'haro', 'coven', 'vanadis', 'egress-proxy'];

export const Default: Story = {
  render: () => (
    <div className="max-w-xs">
      <Combobox.Root items={SERVICES} defaultValue="synapse">
        <div className="flex items-center gap-1">
          <Combobox.Input aria-label="Service" placeholder="Search services..." />
          <Combobox.Clear />
          <Combobox.Trigger />
        </div>
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup>
              <Combobox.Empty>No matching services</Combobox.Empty>
              <Combobox.List>
                {(item: string) => (
                  <Combobox.Item key={item} value={item}>
                    {item}
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>
    </div>
  ),
};

export const Small: Story = {
  render: () => (
    <div className="max-w-xs">
      <Combobox.Root items={SERVICES} size="sm">
        <div className="flex items-center gap-1">
          <Combobox.Input aria-label="Compact service" placeholder="Filter..." />
          <Combobox.Trigger />
        </div>
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup>
              <Combobox.Empty>No matching services</Combobox.Empty>
              <Combobox.List>
                {(item: string) => (
                  <Combobox.Item key={item} value={item}>
                    {item}
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>
    </div>
  ),
};
