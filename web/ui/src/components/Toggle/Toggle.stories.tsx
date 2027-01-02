import type { Meta, StoryObj } from '@storybook/react-vite';
import { Toggle, ToggleGroup } from './Toggle';

const meta: Meta<typeof Toggle> = {
  title: 'Primitives/Toggle',
  component: Toggle,
  args: {
    children: 'Live tail',
    variant: 'segmented',
    size: 'md',
    disabled: false,
    defaultPressed: false,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['segmented', 'media'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
    touchTarget: {
      control: 'boolean',
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Groups: Story = {
  render: () => (
    <div className="flex flex-col items-start gap-6">
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Segmented (single)</p>
        <ToggleGroup aria-label="View mode" variant="segmented" defaultValue={['timeline']}>
          <Toggle value="timeline">Timeline</Toggle>
          <Toggle value="graph">Graph</Toggle>
          <Toggle value="table">Table</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Pill (multiple, small)</p>
        <ToggleGroup
          aria-label="Log severity"
          variant="segmented"
          size="sm"
          multiple
          defaultValue={['error', 'warn']}
        >
          <Toggle value="error">Error</Toggle>
          <Toggle value="warn">Warn</Toggle>
          <Toggle value="info">Info</Toggle>
          <Toggle value="debug" disabled>
            Debug
          </Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Segmented (touch)</p>
        <ToggleGroup aria-label="Touch mode" variant="segmented" size="md" touchTarget defaultValue={['auto']}>
          <Toggle value="auto">Auto</Toggle>
          <Toggle value="manual">Manual</Toggle>
          <Toggle value="sleep">Sleep</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Boxed (xs, touch target)</p>
        <ToggleGroup aria-label="Timeframe" variant="segmented" size="sm" touchTarget defaultValue={['day']}>
          <Toggle value="day">1D</Toggle>
          <Toggle value="week">1W</Toggle>
          <Toggle value="month">1M</Toggle>
        </ToggleGroup>
      </div>
      <div className="w-64 space-y-2">
        <p className="text-xs font-medium text-ink-muted">Segmented (scrollable, touch target)</p>
        <ToggleGroup
          aria-label="Room filter"
          variant="segmented"
          size="sm"
          touchTarget
          scrollable
          defaultValue={['all']}
        >
          <Toggle value="all">All rooms</Toggle>
          <Toggle value="living">Living room</Toggle>
          <Toggle value="kitchen">Kitchen</Toggle>
          <Toggle value="bedroom">Bedroom</Toggle>
          <Toggle value="office">Office</Toggle>
        </ToggleGroup>
      </div>
      <div className="w-64 space-y-2">
        <p className="text-xs font-medium text-ink-muted">Segmented (scrollable, compact)</p>
        <ToggleGroup
          aria-label="Range filter"
          variant="segmented"
          size="sm"
          scrollable
          defaultValue={['1h']}
        >
          <Toggle value="1h">1H</Toggle>
          <Toggle value="6h">6H</Toggle>
          <Toggle value="24h">24H</Toggle>
          <Toggle value="7d">7D</Toggle>
          <Toggle value="30d">30D</Toggle>
          <Toggle value="90d">90D</Toggle>
          <Toggle value="1y">1Y</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2 rounded-lg bg-media-stage p-4">
        <p className="text-xs font-medium text-media-ink">Media overlay controls</p>
        <div className="flex flex-wrap items-center gap-2">
          <Toggle variant="media" size="sm">
            Audio
          </Toggle>
          <Toggle variant="media" size="sm" defaultPressed>
            Live
          </Toggle>
          <ToggleGroup aria-label="Stream quality" variant="media" size="sm" defaultValue={['hd']}>
            <Toggle value="hd">HD</Toggle>
            <Toggle value="sd">SD</Toggle>
          </ToggleGroup>
        </div>
      </div>
    </div>
  ),
};
