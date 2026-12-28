import { useEffect, useState, type ReactNode } from 'react';
import type { Preview } from '@storybook/react-vite';
import { themes } from 'storybook/theming';
import { PortalContainerProvider } from '@aerial/ui';
import { applyTheme } from '../src/theme';
import '../src/index.css';

type ThemeMode = 'dark' | 'light' | 'both';

function resolveTheme(raw: unknown): ThemeMode {
  if (raw === 'light' || raw === 'both') {
    return raw;
  }
  return 'dark';
}

interface ThemeSyncProps {
  rootTheme: 'dark' | 'light';
  isSideBySide: boolean;
  children: ReactNode;
}

function ThemeSync({ rootTheme, isSideBySide, children }: ThemeSyncProps) {
  useEffect(() => {
    if (isSideBySide) {
      // Leave <html> unthemed so dark: ancestor variants do not leak into the Light pane.
      // :root still defaults to dark palette tokens for the outer Storybook shell.
      document.documentElement.removeAttribute('data-theme');
      document.documentElement.classList.remove('dark', 'light');
      document.documentElement.style.colorScheme = 'dark';
    } else {
      // Sync Aerial's shared theme store so App's useAerialTheme() toggle matches the toolbar.
      applyTheme(rootTheme);
      document.documentElement.classList.toggle('dark', rootTheme === 'dark');
      document.documentElement.classList.toggle('light', rootTheme === 'light');
    }
    document.body.classList.add('bg-canvas', 'text-ink', 'antialiased');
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
          { value: 'dark', title: 'Dark (Fairyfloss)' },
          { value: 'light', title: 'Light (Pastel Bento)' },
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
              subtitle="Fairyfloss"
              panePadding={panePadding}
            >
              <Story />
            </ThemePane>
            <ThemePane
              theme="light"
              label="Light"
              subtitle="Pastel Bento"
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
        <ThemeSync rootTheme={rootTheme} isSideBySide={isSideBySide}>
          {content}
        </ThemeSync>
      );
    },
  ],
};

export default preview;
