import type { StorybookConfig } from '@storybook/react-vite';

const config: StorybookConfig = {
  stories: ['../src/**/*.stories.@(ts|tsx)'],
  addons: ['@storybook/addon-docs'],
  framework: {
    name: '@storybook/react-vite',
    options: {},
  },
  core: {
    disableTelemetry: true,
  },
  viteFinal(viteConfig) {
    // Console's vite.config.ts sets base: '/console/', which breaks asset URLs
    // when hosted under /preview/storybook/console/.
    return {
      ...viteConfig,
      base: './',
    };
  },
};

export default config;
