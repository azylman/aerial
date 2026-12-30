import '@aerial-theme/aerial-theme.js';

export type ThemeMode = 'dark' | 'light';

export const THEME_STORAGE_KEY = 'aerial-theme';

export const THEME_COLOR: Readonly<Record<ThemeMode, string>> = {
  dark: '#171324',
  light: '#ebe5da',
};

export function readDomTheme(): ThemeMode {
  return document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
}

export function readStoredTheme(): ThemeMode {
  return window.AerialTheme.get(THEME_STORAGE_KEY);
}

export function paintTheme(theme: ThemeMode): void {
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;

  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (meta) {
    meta.content = THEME_COLOR[theme];
  }

  try {
    window.localStorage.setItem(THEME_STORAGE_KEY, theme);
  } catch {
    // Storage access can fail in private or quota-exceeded contexts.
  }
}

export function applyTheme(theme: ThemeMode): void {
  paintTheme(theme);
  window.AerialTheme.set(theme);
}

export function nextTheme(theme: ThemeMode): ThemeMode {
  return theme === 'dark' ? 'light' : 'dark';
}

export function subscribeTheme(listener: (theme: ThemeMode) => void): () => void {
  const unsubShared = window.AerialTheme.subscribe((theme) => {
    paintTheme(theme);
    listener(theme);
  });

  const observer = new MutationObserver(() => {
    listener(readDomTheme());
  });
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['data-theme'],
  });

  return () => {
    unsubShared();
    observer.disconnect();
  };
}
