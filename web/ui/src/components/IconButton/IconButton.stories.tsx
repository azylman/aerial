import type { Meta, StoryObj } from '@storybook/react-vite';
import { IconButton } from './IconButton';

const PlusIcon = () => (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <path
      d="M12 5v14M5 12h14"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const TrashIcon = () => (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <path
      d="M3 6h18M8 6V4h8v2m-9 0 1 14h8l1-14"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const meta: Meta<typeof IconButton> = {
  title: 'Primitives/IconButton',
  component: IconButton,
  args: {
    'aria-label': 'Add item',
    variant: 'ghost',
    size: 'md',
    disabled: false,
    children: <PlusIcon />,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['ghost', 'secondary', 'danger'],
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

export const Ghost: Story = {};

export const AllVariants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <IconButton aria-label="Add (ghost)" variant="ghost">
        <PlusIcon />
      </IconButton>
      <IconButton aria-label="Add (secondary)" variant="secondary">
        <PlusIcon />
      </IconButton>
      <IconButton aria-label="Delete (danger)" variant="danger">
        <TrashIcon />
      </IconButton>
      <IconButton aria-label="Add (extra small, touch target)" variant="ghost" size="xs" touchTarget>
        <PlusIcon />
      </IconButton>
      <IconButton aria-label="Add (small)" variant="secondary" size="sm">
        <PlusIcon />
      </IconButton>
      <IconButton aria-label="Add (touch)" variant="secondary" size="touch">
        <PlusIcon />
      </IconButton>
      <IconButton aria-label="Disabled" variant="secondary" disabled>
        <PlusIcon />
      </IconButton>
    </div>
  ),
};
