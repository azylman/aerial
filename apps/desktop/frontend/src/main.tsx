import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import './index.css';

export function bindSystemTheme(): () => void {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    document.documentElement.dataset.theme = 'dark';
    document.documentElement.style.colorScheme = 'dark';
    return () => undefined;
  }
  const mq = window.matchMedia('(prefers-color-scheme: light)');
  const apply = (isLight: boolean) => {
    const theme = isLight ? 'light' : 'dark';
    document.documentElement.dataset.theme = theme;
    document.documentElement.style.colorScheme = theme;
  };
  apply(mq.matches);
  const handleChange = (event: MediaQueryListEvent) => {
    apply(event.matches);
  };
  mq.addEventListener('change', handleChange);
  return () => {
    mq.removeEventListener('change', handleChange);
  };
}

bindSystemTheme();

const rootEl = document.getElementById('root');
if (rootEl) {
  createRoot(rootEl).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}
