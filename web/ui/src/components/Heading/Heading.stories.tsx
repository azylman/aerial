import type { Meta, StoryObj } from '@storybook/react-vite';
import { Heading } from './Heading';

const meta: Meta<typeof Heading> = {
  title: 'Primitives/Heading',
  component: Heading,
  args: {
    children: 'Section Heading',
    level: 2,
    tone: 'default',
  },
  argTypes: {
    level: {
      control: 'select',
      options: [1, 2, 3, 4, 5, 6],
    },
    as: {
      control: 'select',
      options: ['h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'div', 'span'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'lg', 'xl', '2xl', '3xl'],
    },
    tone: {
      control: 'select',
      options: ['default', 'muted', 'accent', 'media'],
    },
    align: {
      control: 'select',
      options: ['left', 'center', 'right'],
    },
    truncate: { control: 'boolean' },
    mono: { control: 'boolean' },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Levels: Story = {
  render: () => (
    <div className="flex flex-col gap-3">
      <Heading level={1}>Level 1 (2xl default)</Heading>
      <Heading level={2}>Level 2 (xl default)</Heading>
      <Heading level={3}>Level 3 (lg default)</Heading>
      <Heading level={4}>Level 4 (md default)</Heading>
      <Heading level={5}>Level 5 (sm default)</Heading>
      <Heading level={6}>Level 6 (xs default)</Heading>
    </div>
  ),
};

export const TonesAndOverrides: Story = {
  render: () => (
    <div className="flex flex-col gap-3">
      <Heading level={2} size="3xl" tone="accent">
        Display 3xl Accent
      </Heading>
      <Heading level={3} tone="muted" mono>
        Muted Mono Heading
      </Heading>
      <div className="rounded-lg bg-media-stage px-3 py-2">
        <Heading level={4} tone="media">
          Media Overlay Heading
        </Heading>
      </div>
      <Heading level={2} as="div" size="sm" truncate className="max-w-xs">
        Visual heading rendered as div that truncates cleanly
      </Heading>
    </div>
  ),
};
