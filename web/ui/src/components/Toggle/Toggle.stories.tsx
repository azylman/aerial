import type { Meta, StoryObj } from '@storybook/react-vite';
import { Toggle, ToggleGroup } from './Toggle';

const meta: Meta<typeof Toggle> = {
  title: 'Primitives/Toggle',
  component: Toggle,
  args: {
    children: 'Live tail',
    variant: 'pill',
    size: 'md',
    disabled: false,
    defaultPressed: false,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['pill', 'segmented', 'boxed', 'ghost', 'media'],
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
          variant="pill"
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
        <ToggleGroup aria-label="Touch mode" variant="segmented" size="touch" defaultValue={['auto']}>
          <Toggle value="auto">Auto</Toggle>
          <Toggle value="manual">Manual</Toggle>
          <Toggle value="sleep">Sleep</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Boxed (xs, touch target)</p>
        <ToggleGroup aria-label="Timeframe" variant="boxed" size="xs" touchTarget defaultValue={['day']}>
          <Toggle value="day">1D</Toggle>
          <Toggle value="week">1W</Toggle>
          <Toggle value="month">1M</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2">
        <p className="text-xs font-medium text-ink-muted">Ghost legend filters</p>
        <ToggleGroup aria-label="Series filters" variant="ghost" size="xs" multiple defaultValue={['cpu']}>
          <Toggle value="cpu">CPU</Toggle>
          <Toggle value="mem">Memory</Toggle>
          <Toggle value="disk">Disk</Toggle>
        </ToggleGroup>
      </div>
      <div className="space-y-2 rounded-xl bg-media-stage p-4">
        <p className="text-xs font-medium text-media-ink">Media overlay controls</p>
        <div className="flex flex-wrap items-center gap-2">
          <Toggle variant="media" size="sm">
            Audio
          </Toggle>
          <Toggle variant="media" size="sm" defaultPressed>
            Live
          </Toggle>
          <ToggleGroup aria-label="Stream quality" variant="media" size="xs" defaultValue={['hd']}>
            <Toggle value="hd">HD</Toggle>
            <Toggle value="sd">SD</Toggle>
          </ToggleGroup>
        </div>
      </div>
    </div>
  ),
};
