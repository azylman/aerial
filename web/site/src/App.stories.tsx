import { useEffect, useLayoutEffect } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from './App';

interface SiteRouteFrameProps {
  hash: string;
  openSearch?: boolean;
}

function setRouteHash(hash: string): void {
  if (window.location.hash === hash) {
    return;
  }
  const nextUrl = `${window.location.pathname}${window.location.search}${hash}`;
  window.history.replaceState(null, '', nextUrl);
  window.dispatchEvent(new HashChangeEvent('hashchange'));
}

function SiteRouteFrame({ hash, openSearch = false }: SiteRouteFrameProps) {
  useLayoutEffect(() => {
    setRouteHash(hash);
  }, [hash]);

  useEffect(() => {
    if (!openSearch) {
      return;
    }
    // Use '/' rather than Cmd/Ctrl+K so opening stays idempotent under StrictMode double-effects.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true }));
  }, [openSearch]);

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

export const Landing: Story = {
  render: () => <SiteRouteFrame hash="" />,
};

export const Comparison: Story = {
  render: () => <SiteRouteFrame hash="#comparison" />,
};

export const UseCases: Story = {
  render: () => <SiteRouteFrame hash="#use-cases" />,
};

export const SoftwareFactory: Story = {
  render: () => <SiteRouteFrame hash="#software-factory" />,
};

export const Quickstart: Story = {
  render: () => <SiteRouteFrame hash="#quickstart" />,
};

export const Docs: Story = {
  render: () => <SiteRouteFrame hash="#/docs" />,
};

export const Changelog: Story = {
  render: () => <SiteRouteFrame hash="#/changelog" />,
};

export const SearchModal: Story = {
  render: () => <SiteRouteFrame hash="" openSearch />,
};
