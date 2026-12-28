import type { Meta, StoryObj } from '@storybook/react-vite';
import { Card, CardBody } from '../Card/Card';
import { Skeleton } from './Skeleton';

const meta: Meta<typeof Skeleton> = {
  title: 'Primitives/Skeleton',
  component: Skeleton,
  args: {
    variant: 'line',
    count: 1,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['line', 'block', 'circle'],
    },
    count: {
      control: { type: 'number', min: 1, max: 6 },
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Line: Story = {};

export const MultipleLines: Story = {
  args: {
    variant: 'line',
    count: 3,
    label: 'Loading details',
  },
};

export const Block: Story = {
  args: {
    variant: 'block',
    label: 'Loading panel',
  },
};

export const CardComposition: Story = {
  render: () => (
    <Card className="max-w-sm">
      <CardBody className="flex flex-col gap-4">
        <div className="flex items-center gap-3">
          <Skeleton variant="circle" />
          <div className="flex-1">
            <Skeleton variant="line" count={2} />
          </div>
        </div>
        <Skeleton variant="block" label="Loading card body" />
      </CardBody>
    </Card>
  ),
};
