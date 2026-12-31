import type { Meta, StoryObj } from '@storybook/react-vite';
import { Link } from '../Link/Link';
import { Sidebar } from './Sidebar';

const meta: Meta<typeof Sidebar> = {
  title: 'Layout/Sidebar',
  component: Sidebar,
  args: {
    side: 'left',
    width: 'md',
    collapsed: false,
    sticky: false,
    'aria-label': 'Workspace navigation',
  },
  argTypes: {
    side: {
      control: 'select',
      options: ['left', 'right'],
    },
    width: {
      control: 'select',
      options: ['sm', 'md', 'lg'],
    },
    collapsed: { control: 'boolean' },
    sticky: { control: 'boolean' },
  },
  parameters: {
    layout: 'fullscreen',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  render: (args) => (
    <div className="flex min-h-72">
      <Sidebar {...args}>
        <nav aria-label="Primary" className="flex flex-col gap-1 p-3">
          <Link href="#overview" variant="subtle" active>
            {args.collapsed ? 'O' : 'Overview'}
          </Link>
          <Link href="#services" variant="subtle">
            {args.collapsed ? 'S' : 'Services'}
          </Link>
          <Link href="#logs" variant="subtle">
            {args.collapsed ? 'L' : 'Logs'}
          </Link>
        </nav>
      </Sidebar>
      <main className="flex-1 p-6 text-sm text-ink-muted">Main content area</main>
    </div>
  ),
};

export const RightInspector: Story = {
  args: {
    side: 'right',
    width: 'lg',
    'aria-label': 'Inspector panel',
  },
  render: (args) => (
    <div className="flex min-h-72">
      <main className="flex-1 p-6 text-sm text-ink-muted">Main workspace</main>
      <Sidebar {...args}>
        <div className="p-4 text-sm text-ink-muted">Inspector details</div>
      </Sidebar>
    </div>
  ),
};
