import type { Meta, StoryObj } from '@storybook/react-vite';
import { IconBadge } from './IconBadge';

const BELL_ICON = (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" aria-hidden="true">
    <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" strokeLinecap="round" strokeLinejoin="round" />
    <path d="M13.73 21a2 2 0 0 1-3.46 0" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const meta: Meta<typeof IconBadge> = {
  title: 'Primitives/IconBadge',
  component: IconBadge,
  args: {
    tone: 'accent',
    size: 'md',
    shape: 'rounded',
    children: BELL_ICON,
  },
  argTypes: {
    tone: {
      control: 'select',
      options: ['neutral', 'accent', 'ok', 'info', 'warn', 'danger'],
    },
    size: {
      control: 'select',
      options: ['xs', 'sm', 'md', 'lg', 'xl'],
    },
    shape: {
      control: 'select',
      options: ['rounded', 'circle'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Tones: Story = {
  render: () => (
    <div className="flex items-center gap-3">
      <IconBadge tone="neutral">{BELL_ICON}</IconBadge>
      <IconBadge tone="accent">{BELL_ICON}</IconBadge>
      <IconBadge tone="ok">{BELL_ICON}</IconBadge>
      <IconBadge tone="info">{BELL_ICON}</IconBadge>
      <IconBadge tone="warn">{BELL_ICON}</IconBadge>
      <IconBadge tone="danger">{BELL_ICON}</IconBadge>
    </div>
  ),
};

export const CirclesAndSizes: Story = {
  render: () => (
    <div className="flex items-center gap-3">
      <IconBadge tone="accent" shape="circle" size="xs">{BELL_ICON}</IconBadge>
      <IconBadge tone="ok" shape="circle" size="sm">{BELL_ICON}</IconBadge>
      <IconBadge tone="info" shape="circle" size="md">{BELL_ICON}</IconBadge>
      <IconBadge tone="warn" shape="circle" size="lg">{BELL_ICON}</IconBadge>
      <IconBadge tone="accent" size="xl">{BELL_ICON}</IconBadge>
    </div>
  ),
};
