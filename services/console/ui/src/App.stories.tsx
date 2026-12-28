import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from './App';
import { withConsoleMock } from './storybook/mockFetch';

const meta: Meta<typeof App> = {
  title: 'Console/App',
  component: App,
  tags: ['!autodocs'],
  parameters: {
    layout: 'fullscreen',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Overview: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'telemetry' })],
};

export const Tasks: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'tasks' })],
};

export const Schedules: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'schedules' })],
};

export const Memory: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'memory' })],
};

export const Builds: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'builds' })],
};

export const Docket: Story = {
  decorators: [withConsoleMock({ scenario: 'populated', initialTab: 'docket' })],
};

export const Degraded: Story = {
  decorators: [withConsoleMock({ scenario: 'degraded', initialTab: 'telemetry' })],
};

export const Empty: Story = {
  decorators: [withConsoleMock({ scenario: 'empty', initialTab: 'telemetry' })],
};

export const ErrorState: Story = {
  decorators: [withConsoleMock({ scenario: 'error', initialTab: 'builds' })],
};
