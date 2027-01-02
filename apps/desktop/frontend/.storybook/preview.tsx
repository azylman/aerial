import { useEffect, useState, type CSSProperties, type ReactNode } from 'react';
import { PortalContainerProvider } from '@aerial/ui/portal-container';
import type { Preview } from '@storybook/react-vite';
import { themes } from 'storybook/theming';
import '../src/index.css';

type ThemeMode = 'dark' | 'light' | 'both';

function resolveTheme(raw: unknown): ThemeMode {
  if (raw === 'light' || raw === 'both') {
    return raw;
  }
  return 'dark';
}

interface ThemePaneProps {
  readonly theme: 'dark' | 'light';
  readonly label: string;
  readonly subtitle: string;
  readonly panePadding: string;
  readonly children: ReactNode;
}

const DARK_SCOPED_STYLE: CSSProperties = {
  colorScheme: 'dark',
};

const LIGHT_SCOPED_STYLE: CSSProperties = {
  colorScheme: 'light',
};

function ThemePane({ theme, label, subtitle, panePadding, children }: ThemePaneProps) {
  const [container, setContainer] = useState<HTMLElement | null>(null);

  return (
    <section
      ref={setContainer}
      data-theme={theme}
      aria-label={`${label} theme preview`}
      style={theme === 'light' ? LIGHT_SCOPED_STYLE : DARK_SCOPED_STYLE}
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

interface ThemeDocumentSyncProps {
  readonly isSideBySide: boolean;
  readonly rootTheme: 'dark' | 'light';
  readonly children: ReactNode;
}

function ThemeDocumentSync({ isSideBySide, rootTheme, children }: ThemeDocumentSyncProps) {
  useEffect(() => {
    if (isSideBySide) {
      // Leave <html> unthemed so dark: ancestor variants do not leak into the Light pane.
      document.documentElement.removeAttribute('data-theme');
      document.documentElement.classList.remove('dark', 'light');
      document.documentElement.style.colorScheme = 'dark';
    } else {
      document.documentElement.setAttribute('data-theme', rootTheme);
      document.documentElement.classList.toggle('dark', rootTheme === 'dark');
      document.documentElement.classList.toggle('light', rootTheme === 'light');
      document.documentElement.style.colorScheme = rootTheme;
    }
    document.body.classList.add('bg-canvas', 'text-ink', 'antialiased');
  }, [isSideBySide, rootTheme]);

  return <>{children}</>;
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
  },
  decorators: [
    (Story, context) => {
      const mode = resolveTheme(context.globals['theme']);
      const rootTheme = mode === 'light' ? 'light' : 'dark';
      const layout = context.parameters['layout'] ?? 'fullscreen';
      const isDocs = context.viewMode === 'docs';
      const isSideBySide = mode === 'both' && !isDocs;
      const isFullscreen = layout === 'fullscreen';
      const isCentered = layout === 'centered';

      let content: ReactNode;
      if (isDocs) {
        content = (
          <div
            data-theme={rootTheme}
            style={rootTheme === 'light' ? LIGHT_SCOPED_STYLE : DARK_SCOPED_STYLE}
            className={`${rootTheme} min-w-0 bg-canvas ae-ambient-backdrop text-ink antialiased`}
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
        <ThemeDocumentSync isSideBySide={isSideBySide} rootTheme={rootTheme}>
          {content}
        </ThemeDocumentSync>
      );
    },
  ],
};

export default preview;
