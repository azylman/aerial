import { PortalContainerProvider } from '@aerial/ui/portal-container';
import { type ReactNode, useLayoutEffect, useState } from 'react';
import type { Preview } from '@storybook/react-vite';
import { themes } from 'storybook/theming';
import '../src/index.css';

type ThemeMode = 'dark' | 'light' | 'both';
type ResolvedTheme = 'dark' | 'light';

interface AerialThemeApi {
  get: () => ResolvedTheme;
  set: (theme: ResolvedTheme) => void;
  subscribe: (listener: (theme: ResolvedTheme) => void) => () => void;
}

// In-memory AerialTheme shim installed before any story mounts @aerial/ui ThemeToggle (which
// delegates to window.AerialTheme when present). Keeps Storybook's toolbar authoritative
// regardless of OS preference, localStorage, or cookies, and prevents stories from mutating
// the parent domain's theme cookie.
let storybookTheme: ResolvedTheme = 'dark';
const themeSubscribers = new Set<(theme: ResolvedTheme) => void>();

function notifyThemeSubscribers(next: ResolvedTheme): void {
  for (const listener of themeSubscribers) {
    listener(next);
  }
}

function setAuthoritativeTheme(next: ResolvedTheme, notify = false): void {
  const changed = storybookTheme !== next;
  storybookTheme = next;
  if (notify && changed) {
    notifyThemeSubscribers(next);
  }
}

function installStorybookThemeShim(): void {
  if (typeof window === 'undefined') return;
  const api: AerialThemeApi = {
    get: () => storybookTheme,
    set: (next) => {
      if (next !== 'dark' && next !== 'light') return;
      setAuthoritativeTheme(next, true);
    },
    subscribe: (listener) => {
      themeSubscribers.add(listener);
      return () => {
        themeSubscribers.delete(listener);
      };
    },
  };
  Object.defineProperty(window, 'AerialTheme', {
    value: api,
    configurable: true,
    writable: true,
  });
}

installStorybookThemeShim();

function resolveTheme(raw: unknown): ThemeMode {
  if (raw === 'light' || raw === 'both') {
    return raw;
  }
  return 'dark';
}

function clearRootThemeAttributes(): void {
  const root = document.documentElement;
  if (root.hasAttribute('data-theme')) root.removeAttribute('data-theme');
  if (root.classList.contains('dark') || root.classList.contains('light')) {
    root.classList.remove('dark', 'light');
  }
  if (root.style.colorScheme !== 'dark') root.style.colorScheme = 'dark';
}

function applyRootThemeAttributes(theme: ResolvedTheme): void {
  const root = document.documentElement;
  root.setAttribute('data-theme', theme);
  root.classList.toggle('dark', theme === 'dark');
  root.classList.toggle('light', theme === 'light');
  root.style.colorScheme = theme;
}

interface ThemeBoundaryProps {
  readonly rootTheme: ResolvedTheme;
  readonly isSideBySide: boolean;
  readonly children: ReactNode;
}

function ThemeBoundary({ rootTheme, isSideBySide, children }: ThemeBoundaryProps) {
  useLayoutEffect(() => {
    document.body.classList.add('bg-canvas', 'text-ink', 'antialiased');

    if (isSideBySide) {
      // Production ThemeToggle writes data-theme to <html> during mount and on click; strip it
      // back after child renders so dark: ancestor variants never leak into the Light pane.
      clearRootThemeAttributes();
      const observer = new MutationObserver(() => {
        clearRootThemeAttributes();
      });
      observer.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['data-theme', 'class', 'style'],
      });
      return () => observer.disconnect();
    }

    setAuthoritativeTheme(rootTheme, false);
    notifyThemeSubscribers(rootTheme);
    applyRootThemeAttributes(rootTheme);
    return undefined;
  }, [rootTheme, isSideBySide]);

  return children;
}

interface ThemePaneProps {
  readonly theme: ResolvedTheme;
  readonly label: string;
  readonly subtitle: string;
  readonly panePadding: string;
  readonly children: ReactNode;
}

function ThemePane({ theme, label, subtitle, panePadding, children }: ThemePaneProps) {
  const [container, setContainer] = useState<HTMLElement | null>(null);

  return (
    <section
      ref={setContainer}
      data-theme={theme}
      style={{ colorScheme: theme }}
      className={`${theme} flex min-w-0 flex-col bg-canvas bg-[image:var(--ae-ambient-backdrop)] text-ink antialiased`}
    >
      <div className="flex items-center justify-between border-b border-border bg-surface px-4 py-2 text-xs font-medium text-ink-muted">
        <span>{label}</span>
        <span>{subtitle}</span>
      </div>
      <div className={`flex-1 ${panePadding}`}>
        <PortalContainerProvider container={container ?? undefined}>
          {children}
        </PortalContainerProvider>
      </div>
    </section>
  );
}

const preview: Preview = {
  tags: ['autodocs'],
  globalTypes: {
    theme: {
      description: 'Aerial color theme',
      toolbar: {
        title: 'Theme',
        icon: 'mirror',
        items: [
          { value: 'dark', title: 'Dark (Catppuccin Mocha)' },
          { value: 'light', title: 'Light (Catppuccin Latte)' },
          { value: 'both', title: 'Side-by-Side (Dark & Light)' },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: {
    theme: 'dark',
  },
  parameters: {
    layout: 'fullscreen',
    docs: {
      theme: themes.dark,
    },
    options: {
      storySort: {
        order: ['Console', ['App', '*'], 'Startpage', '*'],
      },
    },
  },
  decorators: [
    (Story, context) => {
      const mode = resolveTheme(context.globals['theme']);
      const rootTheme: ResolvedTheme = mode === 'light' ? 'light' : 'dark';
      const layout = context.parameters['layout'] ?? 'fullscreen';
      const isDocs = context.viewMode === 'docs';
      const isSideBySide = mode === 'both' && !isDocs;
      const isFullscreen = layout === 'fullscreen';
      const isCentered = layout === 'centered';

      // Set the shim synchronously before <Story /> mounts so ThemeToggle's initial
      // useAerialTheme() read sees the toolbar's authoritative theme.
      if (!isSideBySide) {
        setAuthoritativeTheme(rootTheme, false);
        applyRootThemeAttributes(rootTheme);
      } else {
        clearRootThemeAttributes();
      }

      let content: ReactNode;
      if (isDocs) {
        content = (
          <div
            data-theme={rootTheme}
            style={{ colorScheme: rootTheme }}
            className={`${rootTheme} bg-canvas bg-[image:var(--ae-ambient-backdrop)] text-ink antialiased`}
          >
            <Story />
          </div>
        );
      } else if (isSideBySide) {
        const panePadding = isFullscreen ? '' : 'p-6 sm:p-8';
        content = (
          <div className="grid min-h-screen grid-cols-1 divide-y divide-border xl:grid-cols-2 xl:divide-x xl:divide-y-0">
            <ThemePane
              theme="dark"
              label="Dark"
              subtitle="Catppuccin Mocha"
              panePadding={panePadding}
            >
              <Story />
            </ThemePane>
            <ThemePane
              theme="light"
              label="Light"
              subtitle="Catppuccin Latte"
              panePadding={panePadding}
            >
              <Story />
            </ThemePane>
          </div>
        );
      } else if (isFullscreen) {
        content = <Story />;
      } else if (isCentered) {
        content = (
          <div className="flex min-h-screen items-center justify-center p-6 sm:p-8">
            <Story />
          </div>
        );
      } else {
        content = (
          <div className="p-6 sm:p-8">
            <Story />
          </div>
        );
      }

      return (
        <ThemeBoundary rootTheme={rootTheme} isSideBySide={isSideBySide}>
          {content}
        </ThemeBoundary>
      );
    },
  ],
};

export default preview;
