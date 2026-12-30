import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { OAuthApp, parseOAuthState } from './OAuthApp';
import './index.css';

const stateEl = document.getElementById('oauth-state');
const state = parseOAuthState(stateEl?.textContent);
const rootEl = document.getElementById('root');

if (rootEl) {
  createRoot(rootEl).render(
    <StrictMode>
      <OAuthApp state={state} />
    </StrictMode>,
  );
}
