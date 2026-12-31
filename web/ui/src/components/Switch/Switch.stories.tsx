import type { Meta, StoryObj } from '@storybook/react-vite';
import { Switch } from './Switch';

const meta: Meta<typeof Switch> = {
  title: 'Primitives/Switch',
  component: Switch,
  args: {
    label: 'Enable notifications',
    size: 'md',
    disabled: false,
    defaultChecked: false,
  },
  argTypes: {
    size: {
      control: 'select',
      options: ['sm', 'md', 'touch'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const States: Story = {
  render: () => (
    <div className="flex flex-col gap-4">
      <Switch size="sm" label="Small unchecked" />
      <Switch size="sm" defaultChecked label="Small checked" />
      <Switch size="md" label="Medium unchecked" />
      <Switch size="md" defaultChecked label="Medium checked" />
      <Switch size="md" touchTarget label="Touch unchecked" />
      <Switch size="md" touchTarget defaultChecked label="Touch checked" />
      <Switch size="md" disabled label="Disabled unchecked" />
      <Switch size="md" disabled defaultChecked label="Disabled checked" />
    </div>
  ),
};
