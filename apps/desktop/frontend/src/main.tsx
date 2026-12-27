import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import './index.css';

export function bindSystemTheme(): () => void {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    document.documentElement.dataset.theme = 'dark';
    return () => undefined;
  }
  const mq = window.matchMedia('(prefers-color-scheme: light)');
  const apply = (isLight: boolean) => {
    document.documentElement.dataset.theme = isLight ? 'light' : 'dark';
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
