import { cleanup, render, screen, within } from '@testing-library/react';
import { composeStories } from '@storybook/react-vite';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as siteStories from './App.stories';

const { Changelog, Comparison, Docs, Landing, SearchModal } = composeStories(siteStories);

describe('App.stories', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}`);
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
  });

  afterEach(() => {
    cleanup();
    // Storybook's composed story.run() mounts into document.body outside RTL's container registry.
    document.body.replaceChildren();
    window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}`);
    vi.restoreAllMocks();
  });

  it('renders the Docs view on initial mount and after switching from Landing', async () => {
    await Docs.run();
    expect(window.location.hash).toBe('#/docs');
    expect(screen.getByTestId('handbook-view')).toBeTruthy();

    document.body.replaceChildren();
    await Landing.run();
    expect(window.location.hash).toBe('');
    expect(screen.getByTestId('landing-view')).toBeTruthy();

    document.body.replaceChildren();
    await Docs.run();
    expect(window.location.hash).toBe('#/docs');
    expect(screen.getByTestId('handbook-view')).toBeTruthy();
  });

  it('renders the Changelog view', async () => {
    await Changelog.run();
    expect(window.location.hash).toBe('#/changelog');
    expect(screen.getByTestId('changelog-view')).toBeTruthy();
  });

  it('activates the requested landing section hash', async () => {
    await Comparison.run();
    expect(window.location.hash).toBe('#comparison');
    expect(screen.getByTestId('landing-view')).toBeTruthy();
    expect(screen.getByTestId('nav-link-comparison').getAttribute('aria-current')).toBe('location');
  });

  it('opens the handbook search modal on the SearchModal story', async () => {
    await SearchModal.run();
    expect(window.location.hash).toBe('');
    expect(screen.getByTestId('handbook-search-dialog')).toBeTruthy();
  });

  it('applies route hash when SiteRouteFrame renders without beforeEach', () => {
    const RenderDocs = siteStories.Docs.render;
    if (!RenderDocs) {
      throw new Error('Expected Docs story render function');
    }
    const { container } = render(RenderDocs({}, {} as never));
    expect(window.location.hash).toBe('#/docs');
    expect(within(container).getByTestId('handbook-view')).toBeTruthy();
  });
});
