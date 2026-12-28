import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from './App';
import {
  MOCK_CLUSTER_READY,
  MOCK_DISCORD_BOT,
  MOCK_DISCORD_CHANNEL,
  MOCK_STATUS_DAY2,
  MOCK_STATUS_FIRST_BOOT,
  withWizardStore,
} from './storybook/mockClient';

const meta = {
  title: 'Setup Wizard/App',
  component: App,
  parameters: {
    layout: 'fullscreen',
    docs: {
      story: {
        // Each story seeds the shared global useWizardStore; isolate Docs previews
        // in iframes so every preview renders and interacts with its own store instance.
        inline: false,
        iframeHeight: 720,
      },
    },
  },
} satisfies Meta<typeof App>;

export default meta;
type Story = StoryObj<typeof meta>;

export const WelcomeStep: Story = {
  name: '1. Welcome',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_FIRST_BOOT,
      activeView: 'step',
      currentStep: 1,
      discordChannelId: '',
      discordChannelName: '',
    }),
  ],
};

export const DiscordStep: Story = {
  name: '2. Discord Bot',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_DAY2,
      activeView: 'step',
      currentStep: 2,
    }),
  ],
};

export const RepoStep: Story = {
  name: '3. Config Repository',
  decorators: [
    withWizardStore({
      status: {
        ...MOCK_STATUS_FIRST_BOOT,
        configured_keys: {
          DISCORD_BOT_TOKEN: true,
          GITHUB_APP_PRIVATE_KEY: false,
        },
        discord_bot: MOCK_DISCORD_BOT,
        discord_channel: MOCK_DISCORD_CHANNEL,
      },
      activeView: 'step',
      currentStep: 3,
    }),
  ],
};

export const EnginesStep: Story = {
  name: '4. AI Engines',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_DAY2,
      activeView: 'step',
      currentStep: 4,
    }),
  ],
};

export const FunnelStep: Story = {
  name: '5. Public Webhooks',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_DAY2,
      activeView: 'step',
      currentStep: 5,
    }),
  ],
};

export const AddonsPickerStep: Story = {
  name: '6. Add-ons Picker',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_DAY2,
      activeView: 'step',
      currentStep: 6,
      selectedAddons: ['google', 'homeassistant'],
      savedAddons: { google: true, homeassistant: true, cloudflare: true },
    }),
  ],
};

export const ReadyStep: Story = {
  name: '7. Ready',
  decorators: [
    withWizardStore({
      status: {
        ...MOCK_STATUS_DAY2,
        cluster: MOCK_CLUSTER_READY,
      },
      activeView: 'step',
      currentStep: 8,
      savedAddons: { google: true, homeassistant: true },
    }),
  ],
};

export const Day2HubView: Story = {
  name: 'Day-2 Hub',
  decorators: [
    withWizardStore({
      status: MOCK_STATUS_DAY2,
      activeView: 'hub',
    }),
  ],
};

export const Loading: Story = {
  decorators: [
    withWizardStore({
      view: { kind: 'loading' },
      status: null,
      activeView: 'step',
      currentStep: 1,
      discordChannelId: '',
      discordChannelName: '',
    }),
  ],
};

export const ErrorState: Story = {
  name: 'Connection Error',
  decorators: [
    withWizardStore({
      view: {
        kind: 'error',
        message: 'Unable to reach Setup Wizard API (503 Service Unavailable).',
      },
      status: null,
      activeView: 'step',
      currentStep: 1,
      discordChannelId: '',
      discordChannelName: '',
    }),
  ],
};
