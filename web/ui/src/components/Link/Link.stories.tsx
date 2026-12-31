import type { Meta, StoryObj } from '@storybook/react-vite';
import { Link } from './Link';

const meta: Meta<typeof Link> = {
  title: 'Primitives/Link',
  component: Link,
  args: {
    href: '#example',
    variant: 'default',
    children: 'Read documentation',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['default', 'subtle', 'nav', 'skip'],
    },
    external: { control: 'boolean' },
    active: { control: 'boolean' },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Variants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-4">
      <Link href="#default" variant="default">
        Default link
      </Link>
      <Link href="#subtle" variant="subtle">
        Subtle link
      </Link>
      <Link href="#nav" variant="subtle">
        Nav link
      </Link>
      <Link href="#nav-active" variant="subtle" active>
        Active nav link
      </Link>
      <Link href="https://example.com" external>
        External link
      </Link>
    </div>
  ),
};

export const SkipLink: Story = {
  render: () => (
    <div className="space-y-2 text-sm text-ink-muted">
      <p>Focus the skip link with Tab to reveal it.</p>
      <Link href="#main-content" variant="subtle">
        Skip to main content
      </Link>
    </div>
  ),
};
