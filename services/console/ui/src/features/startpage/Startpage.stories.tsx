import type { Meta, StoryObj } from '@storybook/react-vite';
import { withConsoleMock } from '../../storybook/mockFetch';
import { StartpageApp } from './StartpageApp';

const meta: Meta<typeof StartpageApp> = {
  title: 'Startpage/Page',
  component: StartpageApp,
  tags: ['!autodocs'],
  parameters: {
    layout: 'fullscreen',
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Populated: Story = {
  decorators: [withConsoleMock({ scenario: 'populated' })],
};

export const Degraded: Story = {
  decorators: [withConsoleMock({ scenario: 'degraded' })],
};

export const Empty: Story = {
  decorators: [withConsoleMock({ scenario: 'empty' })],
};

export const ErrorState: Story = {
  decorators: [withConsoleMock({ scenario: 'error' })],
};
