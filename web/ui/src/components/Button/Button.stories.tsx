import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from './Button';

const meta: Meta<typeof Button> = {
  title: 'Primitives/Button',
  component: Button,
  args: {
    children: 'Save changes',
    variant: 'primary',
    size: 'md',
    loading: false,
    disabled: false,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['primary', 'secondary', 'ghost', 'danger', 'link'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'touch'],
    },
    touchTarget: {
      control: 'boolean',
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Primary: Story = {};

export const AllVariants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <Button variant="primary">Primary</Button>
      <Button variant="secondary">Secondary</Button>
      <Button variant="ghost">Ghost</Button>
      <Button variant="danger">Danger</Button>
      <Button variant="ghost">Link</Button>
      <Button loading>Loading</Button>
      <Button disabled>Disabled</Button>
    </div>
  ),
};

export const Sizes: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <Button size="sm">Extra small</Button>
      <Button size="sm">Small</Button>
      <Button size="md">Medium</Button>
      <Button size="md" touchTarget>Touch</Button>
      <Button size="sm" variant="secondary">
        Small secondary
      </Button>
      <Button size="md" variant="secondary">
        Medium secondary
      </Button>
      <Button size="md" touchTarget variant="secondary">
        Touch secondary
      </Button>
      <Button size="md" touchTarget loading>
        Touch loading
      </Button>
      <Button size="sm" variant="secondary" touchTarget>
        Expanded hit target
      </Button>
    </div>
  ),
};

export const AsLink: Story = {
  render: () => (
    <Button variant="secondary" nativeButton={false} render={<a href="#button-link" />}>
      Link styled as button
    </Button>
  ),
};
