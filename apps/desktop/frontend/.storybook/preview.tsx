import { useState, type CSSProperties, type ReactNode } from 'react';
import { PortalContainerProvider } from '@aerial/ui';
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

const LIGHT_SCOPED_STYLE = {
  colorScheme: 'light',
  '--ae-segmented-track': 'rgb(0 0 0 / 0.06)',
  '--ae-segmented-active-bg': 'rgb(var(--ae-surface-rgb) / 0.94)',
  '--ae-segmented-active-shadow':
    '0 1px 2px rgb(0 0 0 / 0.1), 0 0 0 0.5px rgb(0 0 0 / 0.06)',
} as CSSProperties;

function ThemePane({ theme, label, subtitle, panePadding, children }: ThemePaneProps) {
  const [container, setContainer] = useState<HTMLElement | null>(null);

  return (
    <section
      ref={setContainer}
      data-theme={theme}
      style={theme === 'light' ? LIGHT_SCOPED_STYLE : DARK_SCOPED_STYLE}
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

      if (isDocs) {
        return (
          <div
            data-theme={rootTheme}
            style={rootTheme === 'light' ? LIGHT_SCOPED_STYLE : DARK_SCOPED_STYLE}
            className={`${rootTheme} bg-canvas bg-[image:var(--ae-ambient-backdrop)] text-ink antialiased`}
          >
            <Story />
          </div>
        );
      }

      if (isSideBySide) {
        const panePadding = isFullscreen ? '' : 'p-6 sm:p-8';
        return (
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
      }

      if (isFullscreen) {
        return <Story />;
      }

      if (isCentered) {
        return (
          <div className="flex min-h-screen items-center justify-center p-6 sm:p-8">
            <Story />
          </div>
        );
      }

      return (
        <div className="p-6 sm:p-8">
          <Story />
        </div>
      );
    },
  ],
};

export default preview;
