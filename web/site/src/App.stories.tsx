import { useEffect } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from './App';

function setRouteHash(hash: string): void {
  if (window.location.hash === hash) {
    return;
  }
  const nextUrl = `${window.location.pathname}${window.location.search}${hash}`;
  window.history.replaceState(null, '', nextUrl);
  window.dispatchEvent(new HashChangeEvent('hashchange'));
}

function SearchModalOpener() {
  useEffect(() => {
    // Use '/' rather than Cmd/Ctrl+K so opening stays idempotent under StrictMode double-effects.
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true }));
  }, []);

  return <App />;
}

const meta: Meta<typeof App> = {
  title: 'Pages/Site',
  component: App,
  tags: ['!autodocs'],
  parameters: {
    layout: 'fullscreen',
    options: {
      showPanel: false,
    },
  },
};

export default meta;
type Story = StoryObj<typeof App>;

function makeRouteStory(hash: string, openSearch = false): Story {
  return {
    beforeEach: () => {
      // Set the route hash before App mounts so useHashRoute's useState initializer reads it.
      setRouteHash(hash);
    },
    render: () => (openSearch ? <SearchModalOpener /> : <App />),
  };
}

export const Landing: Story = makeRouteStory('');

export const Comparison: Story = makeRouteStory('#comparison');

export const UseCases: Story = makeRouteStory('#use-cases');

export const SoftwareFactory: Story = makeRouteStory('#software-factory');

export const Quickstart: Story = makeRouteStory('#quickstart');

export const Docs: Story = makeRouteStory('#/docs');

export const Changelog: Story = makeRouteStory('#/changelog');

export const SearchModal: Story = makeRouteStory('', true);
