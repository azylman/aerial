import type { StorybookConfig } from '@storybook/react-vite';

const config: StorybookConfig = {
  stories: [
    '../src/stories/Overview.stories.tsx',
    '../src/stories/Compositions.stories.tsx',
    '../src/components/**/*.stories.@(ts|tsx)',
  ],
  addons: ['@storybook/addon-docs'],
  framework: {
    name: '@storybook/react-vite',
    options: {},
  },
  core: {
    disableTelemetry: true,
  },
  refs: (_config, { configType }) =>
    configType === 'PRODUCTION'
      ? {
          console: { title: 'Console', url: '/preview/storybook/console' },
          'setup-wizard': { title: 'Setup Wizard', url: '/preview/storybook/setup-wizard' },
          site: { title: 'Site', url: '/preview/storybook/site' },
        }
      : {
          console: { title: 'Console', url: 'http://localhost:6007' },
          'setup-wizard': { title: 'Setup Wizard', url: 'http://localhost:6008' },
          site: { title: 'Site', url: 'http://localhost:6009' },
          desktop: { title: 'Desktop', url: 'http://localhost:6010' },
        },
};

export default config;
