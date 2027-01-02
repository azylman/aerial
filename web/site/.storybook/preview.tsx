import { useLayoutEffect, useState, type ReactNode } from 'react';
import type { Preview } from '@storybook/react-vite';
import { themes } from 'storybook/theming';
import { PortalContainerProvider } from '@aerial/ui/portal-container';
import '../src/index.css';

type ThemeMode = 'dark' | 'light' | 'both';
type ResolvedTheme = 'dark' | 'light';

// In-memory AerialTheme shim installed before any story loads web/theme/aerial-theme.js.
// Keeps Storybook's toolbar authoritative and prevents stories from overwriting the shared
// `theme` cookie or localStorage used by other Aerial apps.
let storybookTheme: ResolvedTheme = 'dark';
const themeSubscribers = new Set<(theme: ResolvedTheme) => void>();

function notifyThemeSubscribers(next: ResolvedTheme): void {
  for (const listener of [...themeSubscribers]) {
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

interface ThemeSyncProps {
  rootTheme: ResolvedTheme;
  isSideBySide: boolean;
  children: ReactNode;
}

function ThemeSync({ rootTheme, isSideBySide, children }: ThemeSyncProps) {
  useLayoutEffect(() => {
    document.body.classList.add('bg-canvas', 'text-ink', 'antialiased');

    if (isSideBySide) {
      // Leave <html> unthemed so dark: ancestor variants do not leak into the Light pane.
      // App's theme toggle writes data-theme to <html> on click; strip it back immediately.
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

    // Sync the in-memory theme store so App's useAerialTheme() toggle matches the toolbar
    // without persisting to the shared `theme` cookie or localStorage.
    setAuthoritativeTheme(rootTheme, true);
    applyRootThemeAttributes(rootTheme);

    // Keep <html> .dark/.light classes in sync when App's in-app ThemeToggle updates AerialTheme.
    return window.AerialTheme.subscribe((next) => {
      applyRootThemeAttributes(next);
    });
  }, [rootTheme, isSideBySide]);

  return <>{children}</>;
}

interface ThemePaneProps {
  theme: 'dark' | 'light';
  label: string;
  subtitle: string;
  panePadding: string;
  children: ReactNode;
}

function ThemePane({ theme, label, subtitle, panePadding, children }: ThemePaneProps) {
  const [container, setContainer] = useState<HTMLElement | null>(null);

  return (
    <section
      ref={setContainer}
      data-theme={theme}
      aria-label={`${label} theme preview`}
      className={`${theme} flex min-w-0 flex-col bg-canvas ae-ambient-backdrop text-ink antialiased`}
    >
      <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border bg-surface px-4 py-2 text-xs font-medium text-ink-muted">
        <span className="min-w-0 truncate">{label}</span>
        <span className="min-w-0 truncate">{subtitle}</span>
      </div>
      <div className={`min-w-0 flex-1 ${panePadding}`}>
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
          { value: 'light', title: 'Light (Polar Slate)' },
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
    layout: 'padded',
    docs: {
      theme: themes.dark,
    },
  },
  decorators: [
    (Story, context) => {
      const mode = resolveTheme(context.globals['theme']);
      const rootTheme = mode === 'light' ? 'light' : 'dark';
      const layout = context.parameters['layout'] ?? 'padded';
      const isDocs = context.viewMode === 'docs';
      const isSideBySide = mode === 'both' && !isDocs;
      const isFullscreen = layout === 'fullscreen';
      const isCentered = layout === 'centered';

      let content: ReactNode;
      if (isDocs) {
        content = (
          <div
            data-theme={rootTheme}
            className={`${rootTheme} bg-canvas ae-ambient-backdrop text-ink antialiased`}
          >
            <Story />
          </div>
        );
      } else if (isSideBySide) {
        const panePadding = isFullscreen ? '' : 'p-6 sm:p-8';
        content = (
          <div className="grid min-h-dvh grid-cols-1 divide-y divide-border xl:grid-cols-2 xl:divide-x xl:divide-y-0">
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
              subtitle="Polar Slate"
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
          <div className="flex min-h-dvh items-center justify-center p-6 sm:p-8">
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
        <ThemeSync rootTheme={rootTheme} isSideBySide={isSideBySide}>
          {content}
        </ThemeSync>
      );
    },
  ],
};

export default preview;
