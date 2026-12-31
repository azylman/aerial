import type { Meta, StoryObj } from '@storybook/react-vite';
import { Text } from './Text';

const meta: Meta<typeof Text> = {
  title: 'Primitives/Text',
  component: Text,
  args: {
    children: 'Semantic typography keeps visual rules inside @aerial/ui.',
    size: 'sm',
    tone: 'default',
    weight: 'normal',
  },
  argTypes: {
    as: {
      control: 'select',
      options: ['p', 'span', 'div', 'label', 'strong', 'em', 'small', 'code'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'base', 'lg'],
    },
    tone: {
      control: 'select',
      options: ['default', 'muted', 'subtle', 'accent', 'ok', 'info', 'warn', 'danger', 'media'],
    },
    weight: {
      control: 'select',
      options: ['normal', 'medium', 'semibold', 'bold'],
    },
    align: {
      control: 'select',
      options: ['left', 'center', 'right'],
    },
    mono: { control: 'boolean' },
    tabular: { control: 'boolean' },
    truncate: { control: 'boolean' },
    uppercase: { control: 'boolean' },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Sizes: Story = {
  render: () => (
    <div className="flex flex-col gap-2">
      <Text size="xs">Extra small (xs) caption text</Text>
      <Text size="sm">Small (sm) default body text</Text>
      <Text size="base">Base (base) standard body copy</Text>
      <Text size="lg">Large (lg) lead paragraph text</Text>
    </div>
  ),
};

export const Tones: Story = {
  render: () => (
    <div className="flex flex-col gap-2">
      <Text tone="default">Default ink text</Text>
      <Text tone="muted">Muted secondary text</Text>
      <Text tone="subtle">Subtle helper text</Text>
      <Text tone="accent">Accent highlight text</Text>
      <Text tone="ok">Healthy status text</Text>
      <Text tone="info">Informational status text</Text>
      <Text tone="warn">Warning status text</Text>
      <Text tone="danger">Danger status text</Text>
      <div className="rounded-lg bg-media-stage px-3 py-2">
        <Text tone="media">Media overlay text</Text>
      </div>
    </div>
  ),
};

export const Modifiers: Story = {
  render: () => (
    <div className="flex max-w-xs flex-col gap-2">
      <Text as="span" size="xs" tone="muted" uppercase weight="semibold">
        Latency p95
      </Text>
      <Text as="span" size="lg" mono tabular weight="bold">
        142.8 ms
      </Text>
      <Text size="sm" tone="muted" truncate>
        Very long single-line label that truncates cleanly inside narrow containers
      </Text>
    </div>
  ),
};
