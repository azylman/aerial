import type { Meta, StoryObj } from '@storybook/react-vite';
import { Stepper, type StepperItem } from './Stepper';

const SAMPLE_STEPS: readonly StepperItem[] = [
  { id: 'tokens', label: 'Tokens', description: 'Semantic CSS vars', status: 'done' },
  { id: 'primitives', label: 'Primitives', description: 'Search, Code, Stepper', status: 'active' },
  { id: 'adopt', label: 'Adopt', description: 'Migrate consumer apps', status: 'pending' },
  { id: 'verify', label: 'Verify', description: 'Visual audit blocked', status: 'blocked' },
];

const meta: Meta<typeof Stepper> = {
  title: 'Primitives/Stepper',
  component: Stepper,
  args: {
    steps: SAMPLE_STEPS,
    orientation: 'horizontal',
    variant: 'default',
  },
  argTypes: {
    orientation: {
      control: 'select',
      options: ['horizontal', 'vertical'],
    },
    variant: {
      control: 'select',
      options: ['default', 'pills'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Vertical: Story = {
  args: {
    orientation: 'vertical',
  },
};

export const Pills: Story = {
  args: {
    variant: 'pills',
    onStepSelect: () => undefined,
  },
};

export const VerticalPills: Story = {
  args: {
    orientation: 'vertical',
    variant: 'pills',
  },
};
