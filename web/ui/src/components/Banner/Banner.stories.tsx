import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Banner } from './Banner';

const meta: Meta<typeof Banner> = {
  title: 'Primitives/Banner',
  component: Banner,
  args: {
    tone: 'info',
    size: 'md',
    title: 'Sync complete',
    children: 'All configuration changes are now live on the cluster.',
  },
  argTypes: {
    tone: {
      control: 'select',
      options: ['accent', 'info', 'ok', 'warn', 'danger'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Info: Story = {};

export const AllTones: Story = {
  render: () => (
    <div className="flex max-w-xl flex-col gap-3">
      <Banner tone="accent" title="Accent">
        New build pipeline is ready to preview.
      </Banner>
      <Banner tone="info" title="Info">
        Background refresh is scheduled in 5 minutes.
      </Banner>
      <Banner tone="ok" title="Healthy">
        All services passed readiness checks.
      </Banner>
      <Banner
        tone="warn"
        title="Retrying"
        action={
          <Button size="sm" variant="secondary">
            Retry now
          </Button>
        }
      >
        Transient network error encountered; retrying automatically.
      </Banner>
      <Banner tone="danger" title="Action required" onDismiss={() => {}}>
        Could not reach the upstream registry.
      </Banner>
    </div>
  ),
};

export const Compact: Story = {
  args: {
    size: 'sm',
    tone: 'warn',
    title: 'Compact banner',
    children: 'Useful inside dense cards and side panels.',
    onDismiss: () => {},
  },
};
