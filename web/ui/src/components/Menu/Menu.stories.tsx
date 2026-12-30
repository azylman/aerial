import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Menu } from './Menu';

const meta: Meta = {
  title: 'Primitives/Menu',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Menu.Root>
      <Menu.Trigger render={<Button variant="secondary">Actions</Button>} />
      <Menu.Portal>
        <Menu.Positioner align="start">
          <Menu.Popup className="w-52">
            <Menu.Group>
              <Menu.GroupLabel>Service</Menu.GroupLabel>
              <Menu.Item>Restart</Menu.Item>
              <Menu.Item>Inspect logs</Menu.Item>
              <Menu.Item disabled>Delete</Menu.Item>
            </Menu.Group>
            <Menu.Separator />
            <Menu.RadioGroup defaultValue="auto">
              <Menu.GroupLabel>Mode</Menu.GroupLabel>
              <Menu.RadioItem value="auto">
                <span>Auto</span>
                <Menu.RadioItemIndicator />
              </Menu.RadioItem>
              <Menu.RadioItem value="manual">
                <span>Manual</span>
                <Menu.RadioItemIndicator />
              </Menu.RadioItem>
            </Menu.RadioGroup>
            <Menu.Separator />
            <Menu.CheckboxItem defaultChecked>
              <span>Follow output</span>
              <Menu.CheckboxItemIndicator />
            </Menu.CheckboxItem>
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  ),
};
