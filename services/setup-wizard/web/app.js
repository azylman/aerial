(function () {
  'use strict';

  var CONNECTORS = [
    {
      id: 'google',
      name: 'Google',
      sub: 'Gmail & Calendar',
      subtitle: 'Connect Gmail and Google Calendar with optional 30-minute inbox & calendar heartbeat alerts.',
      configuredKey: 'GOOGLE_OAUTH_CLIENT_ID',
      icon: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="2"></rect><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"></path></svg>',
    },
    {
      id: 'homeassistant',
      name: 'Home Assistant',
      sub: 'Smart home',
      subtitle: 'Control lights, sensors, and automations via your local Home Assistant instance.',
      configuredKey: 'HA_TOKEN',
      icon: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"></path><polyline points="9 22 9 12 15 12 15 22"></polyline></svg>',
    },
    {
      id: 'cloudflare',
      name: 'Cloudflare',
      sub: 'DNS & Tunnels',
      subtitle: 'Manage DNS records, Workers, and Zero Trust tunnels through Cloudflare.',
      configuredKey: 'CLOUDFLARE_MCP_TOKEN',
      icon: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z"></path></svg>',
    },
    {
      id: 'bluesky',
      name: 'Bluesky',
      sub: 'Posts & DMs',
      subtitle: 'Configure one or more Bluesky accounts with write approval gates and reply/mention/DM watches.',
      configuredPrefix: 'BSKY_',
      icon: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 10.8c-1.1-2.3-4.1-6.5-7-8.2C2.3 1 1 2.2 1 5.2c0 2.9 1.1 7.3 2.5 8.9 1.5 1.7 3.8 1.5 5.4.8-2.4.7-4.5 2.4-2.8 5.2 1.7 2.7 4.9.5 5.9-2.2 1 2.7 4.2 4.9 5.9 2.2 1.7-2.8-.4-4.5-2.8-5.2 1.6.7 3.9.9 5.4-.8 1.4-1.6 2.5-6 2.5-8.9 0-3-1.3-4.2-4-2.6-2.9 1.7-5.9 5.9-7 8.2Z"></path></svg>',
    },
    {
      id: 'x',
      name: 'X',
      sub: 'Posts & mentions',
      subtitle: 'Register a single OAuth 2.0 callback URL in the X Developer Portal, then connect as many accounts as you need.',
      configuredKey: 'X_OAUTH_CLIENT_SECRET',
      icon: '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4l16 16M20 4L4 20"></path></svg>',
    },
  ];

  var CUSTOM_MODEL_VALUE = '__custom__';

  var FALLBACK_ENGINES = [
    {
      id: 'agy',
      display_name: 'Gemini',
      subtitle: 'Antigravity · Recommended',
      secret_keys: ['GEMINI_HARNESS_API_KEY', 'ANTIGRAVITY_OAUTH_TOKEN'],
      default_model: 'gemini-4-neon-medium',
      models: [
        { id: 'gemini-4-neon-medium', display_name: 'Gemini 4 Neon (Medium)' },
        { id: 'gemini-4-neon-high', display_name: 'Gemini 4 Neon (High)' },
        { id: 'gemini-4-neon-low', display_name: 'Gemini 4 Neon (Low)' },
        { id: 'gemini-4-carbon-medium', display_name: 'Gemini 4 Carbon (Medium)' },
        { id: 'gemini-4-hydrogen-medium', display_name: 'Gemini 4 Hydrogen (Medium)' },
        { id: 'gemini-4-hydrogen-low', display_name: 'Gemini 4 Hydrogen (Low)' },
      ],
    },
    {
      id: 'claude',
      display_name: 'Claude',
      subtitle: 'Claude Code',
      secret_keys: ['CLAUDE_CODE_OAUTH_TOKEN'],
      default_model: 'claude-sonnet-4-6',
      models: [
        { id: 'claude-sonnet-4-6', display_name: 'Claude Sonnet 4.6' },
        { id: 'claude-opus-4-6', display_name: 'Claude Opus 4.6' },
        { id: 'claude-haiku-4-5', display_name: 'Claude Haiku 4.5' },
      ],
    },
    {
      id: 'codex',
      display_name: 'OpenAI',
      subtitle: 'Codex CLI',
      secret_keys: ['CODEX_AUTH_JSON'],
      default_model: 'gpt-5.4',
      models: [
        { id: 'gpt-5.4', display_name: 'GPT-5.4' },
        { id: 'gpt-5.4-mini', display_name: 'GPT-5.4 Mini' },
        { id: 'o3', display_name: 'o3' },
      ],
    },
    {
      id: 'muse',
      display_name: 'Muse',
      subtitle: 'Muse Harness',
      secret_keys: ['MUSE_AUTH_JSON'],
      default_model: 'muse-spark-1.3-contributor',
      models: [
        { id: 'muse-spark-1.3-contributor', display_name: 'Muse Spark 1.3 Contributor' },
      ],
    },
  ];

  var ENGINE_BRAND_ICONS = {
    agy: '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><defs><linearGradient id="ae-gemini-grad" x1="2" y1="2" x2="22" y2="22" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#4285f4"/><stop offset="55%" stop-color="#9b72cb"/><stop offset="100%" stop-color="#d96570"/></linearGradient></defs><path fill="url(#ae-gemini-grad)" d="M12 2c.6 5.2 4.8 9.4 10 10-5.2.6-9.4 4.8-10 10-.6-5.2-4.8-9.4-10-10 5.2-.6 9.4-4.8 10-10Z"/></svg>',
    claude: '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><g stroke="#d97757" stroke-width="2.2" stroke-linecap="round"><line x1="12" y1="2.5" x2="12" y2="21.5"/><line x1="2.5" y1="12" x2="21.5" y2="12"/><line x1="5.3" y1="5.3" x2="18.7" y2="18.7"/><line x1="18.7" y1="5.3" x2="5.3" y2="18.7"/></g></svg>',
    codex: '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M22.28 9.82a5.98 5.98 0 0 0-.52-4.91 6.05 6.05 0 0 0-6.51-2.9A6.07 6.07 0 0 0 4.98 4.18a5.98 5.98 0 0 0-4 2.9 6.05 6.05 0 0 0 .74 7.1 5.98 5.98 0 0 0 .51 4.91 6.05 6.05 0 0 0 6.51 2.9 5.98 5.98 0 0 0 4.5 2.01 6.06 6.06 0 0 0 5.77-4.21 5.99 5.99 0 0 0 4-2.9 6.06 6.06 0 0 0-.73-7.07Zm-9.02 12.61a4.48 4.48 0 0 1-2.88-1.04l.14-.08 4.78-2.76a.8.8 0 0 0 .39-.68v-6.74l2.02 1.17a.07.07 0 0 1 .04.05v5.58a4.5 4.5 0 0 1-4.49 4.5Zm-9.66-4.13a4.47 4.47 0 0 1-.53-3.01l.14.09 4.78 2.76a.77.77 0 0 0 .78 0l5.84-3.37v2.33a.08.08 0 0 1-.03.06L9.74 19.95a4.5 4.5 0 0 1-6.14-1.65ZM2.34 7.9a4.49 4.49 0 0 1 2.37-1.97V11.6a.77.77 0 0 0 .39.68l5.81 3.35-2.02 1.17a.08.08 0 0 1-.07 0l-4.83-2.79A4.5 4.5 0 0 1 2.34 7.9Zm16.6 3.86L13.1 8.36l2.02-1.16a.08.08 0 0 1 .07 0l4.83 2.79a4.49 4.49 0 0 1-.68 8.1v-5.67a.79.79 0 0 0-.4-.66Zm2.01-3.02-.14-.09-4.77-2.78a.78.78 0 0 0-.79 0L9.41 9.23V6.9a.07.07 0 0 1 .03-.06l4.83-2.79a4.5 4.5 0 0 1 6.68 4.66ZM8.31 12.86l-2.02-1.16a.08.08 0 0 1-.04-.06V6.07a4.5 4.5 0 0 1 7.38-3.45l-.14.08-4.78 2.76a.8.8 0 0 0-.39.68l-.01 6.72Zm1.1-2.37 2.6-1.5 2.6 1.5v3l-2.6 1.5-2.6-1.5v-3Z"/></svg>',
    muse: '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><path stroke="#0081fb" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" d="M6.4 17.5c-2.3 0-3.9-2-3.9-4.6 0-3.5 2.4-6.9 4.9-6.9 1.8 0 3.2 1.5 4.6 4.1 1.4-2.6 2.8-4.1 4.6-4.1 2.5 0 4.9 3.4 4.9 6.9 0 2.6-1.6 4.6-3.9 4.6-2 0-3.4-1.5-5.6-5.2-2.2 3.7-3.6 5.2-5.6 5.2Z"/></svg>',
  };

  var ENGINE_SIGNIN_NAMES = {
    agy: 'Antigravity',
    claude: 'Claude',
    codex: 'OpenAI Codex',
    muse: 'Muse',
  };

  var ENGINE_HELP = {
    agy: {
      summary: 'Need help getting a Gemini credential?',
      steps: [
        'For an API key, open <a href="https://aistudio.google.com/apikey" target="_blank" rel="noopener noreferrer">Google AI Studio API Keys</a> and click <strong>Create API key</strong>.',
        'Or switch to the <strong>OAuth Token</strong> tab and paste your Antigravity OAuth token.',
      ],
    },
    claude: {
      summary: 'Need help getting a Claude Code token?',
      steps: [
        'Install Claude Code using the <a href="https://docs.anthropic.com/en/docs/claude-code/overview" target="_blank" rel="noopener noreferrer">Claude Code documentation</a>.',
        'Run <code>claude setup-token</code> in your terminal and paste the generated OAuth token above.',
      ],
    },
    codex: {
      summary: 'Need help getting OpenAI Codex auth JSON?',
      steps: [
        'Install OpenAI Codex from <a href="https://github.com/openai/codex" target="_blank" rel="noopener noreferrer">github.com/openai/codex</a>.',
        'Run <code>codex login</code> in your terminal, then copy the contents of your Codex auth JSON file and paste it above.',
      ],
    },
    muse: {
      summary: 'Need help getting Muse auth JSON?',
      steps: [
        'Authenticate locally with the <code>muse</code> CLI so it writes its credentials JSON.',
        'Copy the generated Muse auth JSON contents and paste them above.',
      ],
    },
  };

  var SECRET_META = {
    GEMINI_HARNESS_API_KEY: { tab: 'API Key', label: 'Gemini API Key', placeholder: 'Paste Gemini API key' },
    ANTIGRAVITY_OAUTH_TOKEN: { tab: 'OAuth Token', label: 'Antigravity OAuth Token', placeholder: 'Paste Antigravity OAuth token' },
    CLAUDE_CODE_OAUTH_TOKEN: { tab: 'OAuth Token', label: 'Claude Code OAuth Token', placeholder: 'Paste Claude OAuth token' },
    CODEX_AUTH_JSON: { tab: 'Auth JSON', label: 'Codex Auth JSON', placeholder: 'Paste Codex auth JSON' },
    MUSE_AUTH_JSON: { tab: 'Auth JSON', label: 'Muse Auth JSON', placeholder: 'Paste Muse auth JSON' },
  };

  var SCOPE_PRESETS = {
    read_write: ['tweet.read', 'tweet.write', 'users.read', 'offline.access'],
    read_only: ['tweet.read', 'users.read', 'offline.access'],
    full: ['tweet.read', 'tweet.write', 'users.read', 'dm.read', 'dm.write', 'offline.access'],
  };

  var state = {
    mode: 'first_boot',
    currentScreen: 1,
    maxVisitedScreen: 1,
    hasAutoNavigated: false,
    tokenPromptPromise: null,
    configuredKeys: {},
    engines: [],
    selectedEngineId: 'agy',
    selectedSecretIdx: 0,
    agyAuthMode: 'oauth',
    cliLogin: null,
    cliLoginStarting: false,
    cliLoginStartSeq: 0,
    cliLoginSubmittingCode: false,
    cliLoginPollTimer: null,
    cliLoginAdvanceTimer: null,
    engineDirty: false,
    engineAwaitingContinue: false,
    bootstrapAwaitingContinue: false,
    walkthroughAwaitingContinue: false,
    savingBootstrap: false,
    savingEngine: false,
    savingWalkthrough: false,
    ghAppConfigured: false,
    ghRedirectedBack: false,
    ghRepoCount: 0,
    repoChangeExpanded: false,
    loadingGitHubInstallations: false,
    selectedConnectors: [],
    walkthroughIdx: 0,
    inviteURL: '',
    assistantName: 'Aerial',
    bskyAccounts: [{ alias: 'main', handle: '', appPassword: '', requireApproval: true, watchEvents: true, channelId: '' }],
    xAccounts: [{ alias: 'main', scopePreset: 'read_write', watchEvents: true, channelId: '' }],
  };

  function $(id) {
    return document.getElementById(id);
  }

  function getSetupToken() {
    try {
      return window.localStorage.getItem('aerial_setup_token') || window.sessionStorage.getItem('aerial_setup_token') || '';
    } catch (_) {
      return '';
    }
  }

  function setSetupToken(token) {
    try {
      if (token) {
        window.localStorage.setItem('aerial_setup_token', token);
        window.sessionStorage.setItem('aerial_setup_token', token);
      } else {
        window.localStorage.removeItem('aerial_setup_token');
        window.sessionStorage.removeItem('aerial_setup_token');
      }
    } catch (_) {
      // Ignore storage errors in restricted contexts.
    }
  }

  function promptForSetupToken() {
    if (state.tokenPromptPromise) {
      return state.tokenPromptPromise;
    }
    var modal = $('token-unlock-modal');
    var input = $('token-unlock-input');
    var submitBtn = $('btn-token-unlock-submit');
    var cancelBtn = $('btn-token-unlock-cancel');
    var errEl = $('token-unlock-err');
    if (!modal || !input || !submitBtn || !cancelBtn) {
      return Promise.resolve('');
    }
    state.tokenPromptPromise = new Promise(function (resolve) {
      function close(val) {
        modal.classList.add('hidden');
        submitBtn.removeEventListener('click', onSubmit);
        cancelBtn.removeEventListener('click', onCancel);
        input.removeEventListener('keydown', onKeyDown);
        state.tokenPromptPromise = null;
        resolve(val);
      }
      function onSubmit() {
        var val = (input.value || '').trim();
        if (!val) {
          if (errEl) {
            errEl.textContent = 'Paste a setup token to continue.';
            errEl.classList.remove('hidden');
          }
          input.focus();
          return;
        }
        close(val);
      }
      function onCancel() {
        close('');
      }
      function onKeyDown(ev) {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          onSubmit();
        } else if (ev.key === 'Escape') {
          ev.preventDefault();
          onCancel();
        }
      }
      if (errEl) errEl.classList.add('hidden');
      input.value = '';
      modal.classList.remove('hidden');
      submitBtn.addEventListener('click', onSubmit);
      cancelBtn.addEventListener('click', onCancel);
      input.addEventListener('keydown', onKeyDown);
      window.setTimeout(function () { input.focus(); }, 0);
    });
    return state.tokenPromptPromise;
  }

  function captureSetupTokenFromURL() {
    var params = new URLSearchParams(window.location.search);
    var token = params.get('token');
    if (token) {
      setSetupToken(token.trim());
      params.delete('token');
      var query = params.toString();
      var cleanURL = window.location.pathname + (query ? '?' + query : '') + window.location.hash;
      window.history.replaceState({}, '', cleanURL);
    }
  }

  function apiURL(path) {
    var base = window.location.pathname.endsWith('/') ? window.location.pathname : window.location.pathname + '/';
    return base + path.replace(/^\//, '');
  }

  async function apiFetch(path, options) {
    var opts = options || {};
    var method = (opts.method || 'GET').toUpperCase();
    var headers = Object.assign({}, opts.headers || {});
    var token = getSetupToken();
    if (token && !headers['X-Aerial-Setup-Token']) {
      headers['X-Aerial-Setup-Token'] = token;
    }
    if (method !== 'GET' && method !== 'HEAD') {
      headers['X-Aerial-Setup'] = '1';
      if (opts.body && !headers['Content-Type']) {
        headers['Content-Type'] = 'application/json';
      }
    }
    var resp = await fetch(apiURL(path), {
      method: method,
      headers: headers,
      body: opts.body ? JSON.stringify(opts.body) : undefined,
      credentials: 'same-origin',
    });
    if (resp.status === 401 && !opts._retriedAuth) {
      var entered = await promptForSetupToken();
      if (entered && entered.trim()) {
        setSetupToken(entered.trim());
        return apiFetch(path, Object.assign({}, opts, { _retriedAuth: true }));
      }
    }
    var data = {};
    try {
      data = await resp.json();
    } catch (_) {
      data = {};
    }
    if (!resp.ok) {
      throw new Error(data.error || ('Request failed (' + resp.status + ')'));
    }
    if (opts.includeHeaders) {
      return { data: data, headers: resp.headers };
    }
    return data;
  }

  function showStatus(elId, msg, isErr) {
    var el = $(elId);
    if (!el) return;
    el.textContent = msg;
    el.classList.remove('hidden', 'ok', 'err');
    el.classList.add(isErr ? 'err' : 'ok');
  }

  function clearStatus(elId) {
    var el = $(elId);
    if (!el) return;
    el.textContent = '';
    el.classList.add('hidden');
  }

  function escapeHTML(str) {
    return String(str || '').replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function escapeAttr(str) {
    return escapeHTML(str);
  }

  /* Theme */
  function applyTheme(theme) {
    var resolved = theme === 'light' ? 'light' : 'dark';
    document.documentElement.setAttribute('data-theme', resolved);
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', resolved === 'light' ? '#f8fafc' : '#181825');
    }
    var sun = $('theme-icon-sun');
    var moon = $('theme-icon-moon');
    if (sun && moon) {
      sun.classList.toggle('hidden', resolved === 'light');
      moon.classList.toggle('hidden', resolved !== 'light');
    }
  }

  function initTheme() {
    var current = 'dark';
    if (window.AerialTheme && window.AerialTheme.get) {
      current = window.AerialTheme.get();
    }
    applyTheme(current);
    if (window.AerialTheme && window.AerialTheme.subscribe) {
      window.AerialTheme.subscribe(applyTheme);
    }
    var toggle = $('theme-toggle');
    if (toggle) {
      toggle.addEventListener('click', function () {
        if (window.AerialTheme && typeof window.AerialTheme.toggle === 'function') {
          window.AerialTheme.toggle();
          if (window.AerialTheme.get) applyTheme(window.AerialTheme.get());
        } else if (window.AerialTheme && typeof window.AerialTheme.set === 'function') {
          var cur = window.AerialTheme.get ? window.AerialTheme.get() : (document.documentElement.getAttribute('data-theme') || 'dark');
          var next = cur === 'light' ? 'dark' : 'light';
          window.AerialTheme.set(next);
          applyTheme(next);
        } else {
          var curAttr = document.documentElement.getAttribute('data-theme') || 'dark';
          applyTheme(curAttr === 'light' ? 'dark' : 'light');
        }
      });
    }
  }

  function anyEngineConfigured() {
    var keys = state.configuredKeys || {};
    return !!(
      keys.GEMINI_HARNESS_API_KEY ||
      keys.ANTIGRAVITY_OAUTH_TOKEN ||
      keys.CLAUDE_CODE_OAUTH_TOKEN ||
      keys.CODEX_AUTH_JSON ||
      keys.MUSE_AUTH_JSON
    );
  }

  function isStepCompleted(step) {
    var keys = state.configuredKeys || {};
    if (step === 1) return state.mode === 'day2' || !!keys.DISCORD_BOT_TOKEN;
    if (step === 2) return !!keys.DISCORD_BOT_TOKEN;
    if (step === 3) return state.mode === 'day2';
    if (step === 4) return anyEngineConfigured();
    return false;
  }

  function nextUnfinishedStep() {
    var keys = state.configuredKeys || {};
    var hasDiscord = !!keys.DISCORD_BOT_TOKEN;
    var hasRepo = state.mode === 'day2';
    var hasEngine = anyEngineConfigured();
    if (!hasDiscord && !hasRepo && !hasEngine) {
      return 1;
    }
    if (!hasDiscord) return 2;
    if (!hasRepo) return 3;
    if (!hasEngine) return 4;
    return 7;
  }

  function syncStepDots() {
    document.querySelectorAll('.step-dot').forEach(function (dot) {
      var dotStep = parseInt(dot.dataset.step, 10);
      var isActive = dotStep === state.currentScreen;
      var isCompleted = dotStep < state.currentScreen || isStepCompleted(dotStep);
      dot.classList.toggle('active', isActive);
      dot.classList.toggle('completed', isCompleted);
      if (isActive) {
        dot.setAttribute('aria-current', 'step');
      } else {
        dot.removeAttribute('aria-current');
      }
    });
  }

  /* Navigation & Step Dots */
  function goToScreen(step) {
    var target = Math.max(1, Math.min(7, step));
    if (target === 6 && state.selectedConnectors.length === 0) {
      target = 7;
    }
    if (state.currentScreen === 4 && target !== 4) {
      cancelActiveCLILogin(true);
    }
    state.currentScreen = target;
    if (target > state.maxVisitedScreen) {
      state.maxVisitedScreen = target;
    }

    document.querySelectorAll('.screen').forEach(function (sec) {
      sec.classList.toggle('active', parseInt(sec.dataset.screen, 10) === target);
    });

    syncStepDots();

    if (target === 3) {
      var idVal = ($('github-installation-id') && $('github-installation-id').value || '').trim();
      loadGitHubInstallations(idVal);
    } else if (target === 5) {
      renderConnectorGrid();
    } else if (target === 6) {
      renderWalkthroughStep();
    } else if (target === 7) {
      renderReadyScreen();
      loadStatus();
    }

    window.scrollTo({ top: 0, behavior: 'smooth' });
  }

  function initStepDots() {
    document.querySelectorAll('.step-dot').forEach(function (dot) {
      dot.addEventListener('click', function () {
        var step = parseInt(dot.dataset.step, 10);
        if (state.mode === 'day2' || step <= state.maxVisitedScreen) {
          if (step === 6 && state.selectedConnectors.length === 0) {
            goToScreen(5);
            return;
          }
          goToScreen(step);
        }
      });
    });
  }

  /* Live Assistant Name & Brand Avatar Sync */
  function syncAssistantName(name) {
    var clean = (name || '').trim() || 'Aerial';
    state.assistantName = clean;
    try {
      window.localStorage.setItem('aerial_assistant_name', clean);
    } catch (_) {
      // Ignore storage errors in restricted contexts.
    }
    var brand = $('brand-name');
    if (brand) brand.textContent = clean;
    renderReadyScreen();
  }

  function syncBrandAvatar(avatarURL) {
    var valid = typeof avatarURL === 'string' && avatarURL.indexOf('https://cdn.discordapp.com/avatars/') === 0;
    try {
      if (valid) {
        window.localStorage.setItem('aerial_bot_avatar_url', avatarURL);
      } else {
        window.localStorage.removeItem('aerial_bot_avatar_url');
      }
    } catch (_) {
      // Ignore storage errors in restricted contexts.
    }

    var img = $('brand-avatar');
    var svg = $('brand-logo-svg');
    if (!img) return;
    if (valid) {
      img.onerror = function () {
        syncBrandAvatar('');
      };
      img.src = avatarURL;
      img.classList.remove('hidden');
      if (svg) svg.classList.add('hidden');
    } else {
      img.onerror = null;
      img.removeAttribute('src');
      img.classList.add('hidden');
      if (svg) svg.classList.remove('hidden');
    }
  }

  /* Repo URL Parsing & Advanced Summaries */
  function parseRepoURL(raw) {
    var val = (raw || '').trim();
    if (!val) return null;
    var match = val.match(/github\.com[:/]([^/\s]+)\/([^/\s]+?)(?:\.git)?\/?$/i);
    if (!match) return null;
    return { owner: match[1], name: match[2] };
  }

  function updateScreen3AdvancedSummary() {
    var summary = $('screen-3-advanced-summary');
    if (!summary) return;
    var tz = ($('cluster-timezone') && $('cluster-timezone').value || '').trim() || 'America/Los_Angeles';
    var hb = $('provision-cluster-hb') && $('provision-cluster-hb').checked ? '2h alerts on' : 'alerts off';
    summary.textContent = 'Advanced \u00b7 ' + tz + ' \u00b7 ' + hb;
  }

  function getSelectedEngineModel() {
    var sel = $('engine-model-select');
    var customInput = $('engine-model');
    if (sel && sel.value && sel.value !== CUSTOM_MODEL_VALUE) {
      return sel.value.trim();
    }
    return (customInput && customInput.value || '').trim();
  }

  function updateScreen4AdvancedSummary() {
    var summary = $('screen-4-advanced-summary');
    if (!summary) return;
    var sel = $('engine-model-select');
    var label = 'default model';
    if (sel && sel.value && sel.value !== CUSTOM_MODEL_VALUE) {
      var opt = sel.options[sel.selectedIndex];
      label = (opt && opt.textContent || sel.value).trim();
    } else {
      var customVal = ($('engine-model') && $('engine-model').value || '').trim();
      if (customVal) label = customVal;
    }
    summary.textContent = 'Advanced \u00b7 ' + label;
  }

  function getPRParams() {
    var installRaw = ($('github-installation-id') && $('github-installation-id').value || '').trim();
    var installID = installRaw ? parseInt(installRaw, 10) : 0;
    return {
      github_installation_id: isNaN(installID) ? 0 : installID,
      config_repo_owner: ($('config-repo-owner') && $('config-repo-owner').value || '').trim(),
      config_repo_name: ($('config-repo-name') && $('config-repo-name').value || '').trim(),
    };
  }

  function isConnectorConfigured(conn) {
    var keys = state.configuredKeys || {};
    if (conn.configuredKey) return !!keys[conn.configuredKey];
    if (conn.configuredPrefix) {
      return Object.keys(keys).some(function (k) {
        return k.indexOf(conn.configuredPrefix) === 0 && !!keys[k];
      });
    }
    return false;
  }

  function setStepBadgeState(numEl, cardEl, stepNum, done) {
    if (numEl) {
      numEl.textContent = done ? '\u2713' : String(stepNum);
      numEl.classList.toggle('done', !!done);
    }
    if (cardEl) {
      cardEl.classList.toggle('done', !!done);
    }
  }

  function updateStepCheckmarks() {
    var keys = state.configuredKeys || {};
    var isDay2 = state.mode === 'day2';
    var discordDone = !!keys.DISCORD_BOT_TOKEN;
    var ghConnected = !!keys.GITHUB_APP_PRIVATE_KEY || isDay2;
    var repoURL = ($('config-repo-url') && $('config-repo-url').value || '').trim();

    var s2Badge = $('screen-2-hero-badge');
    var s2Chat = $('screen-2-icon-chat');
    var s2Check = $('screen-2-icon-check');
    if (s2Badge) {
      s2Badge.classList.toggle('hero-badge-ok', discordDone);
      s2Badge.classList.toggle('hero-badge-info', !discordDone);
    }
    if (s2Chat) s2Chat.classList.toggle('hidden', discordDone);
    if (s2Check) s2Check.classList.toggle('hidden', !discordDone);

    setStepBadgeState($('gh-step-1-num'), $('gh-step-1-card'), 1, isDay2 || !!repoURL);
    setStepBadgeState($('gh-step-2-num'), $('gh-step-2-card'), 2, ghConnected);
    setStepBadgeState($('gh-step-3-num'), $('gh-step-3-card'), 3, isDay2);

    if ($('gh-step-1-required')) $('gh-step-1-required').classList.toggle('hidden', isDay2);
    if ($('gh-step-1-sub')) $('gh-step-1-sub').classList.toggle('hidden', isDay2);
    if ($('gh-step-1-actions')) $('gh-step-1-actions').classList.toggle('hidden', isDay2);
    if ($('gh-step-2-actions')) $('gh-step-2-actions').classList.toggle('hidden', isDay2);
    if ($('btn-refresh-repos')) $('btn-refresh-repos').classList.toggle('hidden', isDay2);

    syncStepDots();
  }

  function updateConfiguredBadges() {
    Object.keys(state.configuredKeys || {}).forEach(function (key) {
      var badge = $('badge-' + key);
      if (badge) {
        badge.classList.toggle('hidden', !state.configuredKeys[key]);
      }
    });

    var ghConnected = !!(state.configuredKeys && state.configuredKeys.GITHUB_APP_PRIVATE_KEY);
    var ghDot = $('gh-app-dot');
    var ghTitle = $('gh-app-title');
    var ghBtn = $('btn-github-manifest');
    if (ghDot) ghDot.classList.toggle('ok', ghConnected);
    if (ghTitle) ghTitle.textContent = ghConnected ? 'GitHub App connected' : 'GitHub App not connected';
    if (ghBtn) ghBtn.textContent = ghConnected ? 'Reconnect' : 'Connect GitHub App';

    renderEngineGrid();
    updateEngineConfiguredBadge();
    renderConnectorGrid();
    updateScreen3Disclosure();
    updateScreen4Disclosure();
    updateScreen6Disclosures();
    updateStepCheckmarks();
  }

  function updateEngineConfiguredBadge() {
    var input = $('eng-secret-active');
    if (!input) return;
    var activeKey = input.dataset.secretKey;
    var row = input.previousElementSibling;
    if (!row) return;
    var badges = row.querySelector('.label-badges');
    if (!badges) return;
    var existing = badges.querySelector('.badge-ok');
    var configured = !!(activeKey && state.configuredKeys && state.configuredKeys[activeKey]);
    if (configured && !existing) {
      var b = document.createElement('span');
      b.className = 'badge badge-ok';
      b.textContent = 'Configured';
      badges.appendChild(b);
    } else if (!configured && existing) {
      existing.remove();
    }
  }

  function updateDay2UI() {
    var isDay2 = state.mode === 'day2';
    var saveIdentityBtn = $('btn-save-identity');
    if (saveIdentityBtn) saveIdentityBtn.classList.toggle('hidden', !isDay2);

    var screen1Title = $('screen-1-title');
    var screen1Next = $('btn-screen-1-next');
    if (screen1Title) {
      screen1Title.textContent = isDay2
        ? 'Manage ' + (state.assistantName || 'Aerial')
        : "Hello. Let's set up your assistant.";
    }
    if (screen1Next) {
      screen1Next.textContent = isDay2 ? 'Continue \u2192' : 'Get Started \u2192';
    }

    var skipBootstrapBtn = $('btn-screen-3-skip');
    var bootstrapBtn = $('btn-bootstrap');
    var manifestBtn = $('btn-github-manifest');
    if (skipBootstrapBtn) {
      skipBootstrapBtn.classList.toggle('hidden', !isDay2);
      skipBootstrapBtn.classList.toggle('btn-primary', isDay2);
      skipBootstrapBtn.classList.toggle('btn-secondary', !isDay2);
    }
    if (bootstrapBtn) {
      bootstrapBtn.classList.toggle('hidden', isDay2);
    }
    if (manifestBtn) {
      manifestBtn.classList.toggle('hidden', isDay2);
    }
    if (isDay2) {
      showStatus(
        'github-manifest-status',
        'Connected during initial provisioning. The GitHub App and config repo cannot be changed here after setup\u2014click Continue to manage AI engines, apps, and schedules.',
        false
      );
    }
    updateScreen3Disclosure();
    updateScreen4Disclosure();
    updateScreen6Disclosures();
    updateBox3FieldsVisibility();
    updateStepCheckmarks();
  }

  function applyDiscordIdentity(identity) {
    if (!identity) return;
    var strip = $('discord-verified-strip');
    var text = $('discord-verified-text');
    if (text) text.textContent = 'Verified @' + (identity.username || 'bot');
    if (strip) strip.classList.remove('hidden');
    var intentWarn = $('discord-intent-warning');
    if (intentWarn) {
      intentWarn.classList.toggle('hidden', identity.message_content_intent !== false);
    }
    setInviteURL(identity.invite_url || '');
    syncBrandAvatar(identity.avatar_url || '');
    var nameInput = $('assistant-name');
    if (nameInput && identity.suggested_name && state.assistantName === 'Aerial') {
      nameInput.value = identity.suggested_name;
      syncAssistantName(identity.suggested_name);
    }
    if (state.mode === 'day2' && $('screen-1-title')) {
      $('screen-1-title').textContent = 'Manage ' + (state.assistantName || 'Aerial');
    }
  }

  /* API: Status */
  async function loadStatus() {
    try {
      var data = await apiFetch('api/status');
      state.mode = data.mode === 'day2' ? 'day2' : 'first_boot';
      updateDay2UI();

      var pill = $('status-pill');
      var pillText = $('status-pill-text');
      var modeLabel = state.mode === 'day2' ? 'Connected' : 'New Setup';
      var allReady = false;
      if (data.cluster && Array.isArray(data.cluster.components) && data.cluster.components.length > 0) {
        allReady = !!data.cluster.all_ready;
      }
      if (pillText) pillText.textContent = modeLabel;
      if (pill) pill.classList.toggle('ready', allReady);

      var readySummary = $('ready-cluster-summary');
      var readyDot = $('ready-cluster-dot');
      if (readySummary) {
        if (data.cluster && Array.isArray(data.cluster.components) && data.cluster.components.length > 0) {
          var rc = data.cluster.components.filter(function (c) { return c.ready; }).length;
          readySummary.textContent = allReady
            ? 'All ' + data.cluster.components.length + ' cluster components ready'
            : rc + ' of ' + data.cluster.components.length + ' cluster components ready';
        } else {
          readySummary.textContent = state.mode === 'day2' ? 'Cluster connected' : 'Initial setup';
        }
      }
      if (readyDot) readyDot.classList.toggle('ok', allReady);

      if (data.configured_keys) {
        state.configuredKeys = data.configured_keys;
        updateConfiguredBadges();
      }
      if (data.discord_bot) {
        applyDiscordIdentity(data.discord_bot);
      }
      if (data.mode_info && data.mode_info.config_repo_url) {
        var existingRepo = ($('config-repo-url') && $('config-repo-url').value || '').trim();
        if (!existingRepo) {
          applySelectedRepo(data.mode_info.config_repo_url, '');
        }
      }
      updateStepCheckmarks();
      if (!state.hasAutoNavigated) {
        state.hasAutoNavigated = true;
        var nextStep = nextUnfinishedStep();
        if (nextStep !== state.currentScreen) {
          goToScreen(nextStep);
        }
      }
    } catch (_) {
      var pt = $('status-pill-text');
      if (pt) pt.textContent = 'Offline';
      var rs = $('ready-cluster-summary');
      if (rs) rs.textContent = 'Cluster status unavailable';
    }
  }

  /* API: Discord Verify */
  function setInviteURL(url) {
    state.inviteURL = url || '';
    ['btn-invite-bot', 'btn-finish-invite-bot'].forEach(function (id) {
      var el = $(id);
      if (!el) return;
      if (state.inviteURL) {
        el.href = state.inviteURL;
        el.classList.remove('hidden');
      } else {
        el.classList.add('hidden');
      }
    });
  }

  async function verifyDiscordToken() {
    var token = ($('discord-token').value || '').trim();
    var hasStored = !!(state.configuredKeys && state.configuredKeys.DISCORD_BOT_TOKEN);
    if (!token && !hasStored) {
      showStatus('discord-verify-status', 'Enter a Discord bot token first.', true);
      return;
    }
    clearStatus('discord-verify-status');
    try {
      var res = await apiFetch('api/discord/verify', {
        method: 'POST',
        body: { bot_token: token },
      });
      applyDiscordIdentity(res);
    } catch (err) {
      var s = $('discord-verified-strip');
      if (s) s.classList.add('hidden');
      var iw = $('discord-intent-warning');
      if (iw) iw.classList.add('hidden');
      setInviteURL('');
      syncBrandAvatar('');
      showStatus('discord-verify-status', err.message, true);
    }
  }

  /* API: Identity */
  async function saveIdentity() {
    var name = ($('assistant-name').value || '').trim() || 'Aerial';
    syncAssistantName(name);
    try {
      var res = await apiFetch('api/identity', {
        method: 'POST',
        body: Object.assign({ assistant_name: name }, getPRParams()),
      });
      var msg = res.pr && res.pr.html_url
        ? 'Opened identity PR: ' + res.pr.html_url
        : 'Saved identity for ' + name + (res.pr_skipped ? ' (no config PR opened).' : '.');
      showStatus('identity-status', msg, !!res.pr_skipped);
    } catch (err) {
      showStatus('identity-status', err.message, true);
    }
  }

  /* API: GitHub Manifest & Installations */
  async function startGitHubManifest() {
    try {
      var callbackURL = new URL(apiURL('api/github/callback'), window.location.origin).toString();
      var setupURL = new URL(apiURL('api/github/setup-callback'), window.location.origin).toString();
      var res = await apiFetch('api/github/manifest', {
        method: 'POST',
        includeHeaders: true,
        body: {
          name: (state.assistantName || 'Aerial') + ' Cluster App',
          url: 'https://github.com/azylman/aerial',
          redirect_url: callbackURL,
          setup_url: setupURL,
          public: false,
        },
      });
      var manifest = res.data;
      var manifestState = (res.headers && res.headers.get('X-Aerial-Manifest-State')) || '';
      var form = document.createElement('form');
      form.method = 'POST';
      form.action = manifestState
        ? 'https://github.com/settings/apps/new?state=' + encodeURIComponent(manifestState)
        : 'https://github.com/settings/apps/new';
      var input = document.createElement('input');
      input.type = 'hidden';
      input.name = 'manifest';
      input.value = JSON.stringify(manifest);
      form.appendChild(input);
      document.body.appendChild(form);
      form.submit();
    } catch (err) {
      showStatus('github-manifest-status', err.message, true);
    }
  }

  function updateScreen3Disclosure() {
    var step3 = $('gh-step-3-card');
    var adv3 = $('screen-3-advanced');
    var repoURL = ($('config-repo-url') && $('config-repo-url').value || '').trim();
    var ghConnected = !!(state.configuredKeys && state.configuredKeys.GITHUB_APP_PRIVATE_KEY);
    var show = !!(
      state.ghAppConfigured ||
      state.ghRedirectedBack ||
      ghConnected ||
      repoURL ||
      state.mode === 'day2'
    );
    if (step3) step3.classList.toggle('hidden', !show);
    if (adv3) adv3.classList.toggle('hidden', !show);
  }

  function updateScreen4Disclosure() {
    var adv4 = $('screen-4-advanced');
    if (!adv4) return;
    var input = $('eng-secret-active');
    var hasInput = !!(input && (input.value || '').trim());
    var spec = currentEngineSpec();
    var hasConfigured = !!(spec && engineConfigured(spec));
    var show = hasInput || hasConfigured || state.mode === 'day2';
    adv4.classList.toggle('hidden', !show);
  }

  function updateScreen6Disclosures() {
    var keys = state.configuredKeys || {};
    var isDay2 = state.mode === 'day2';

    var googleAdv = $('google-advanced');
    if (googleAdv) {
      var gCid = ($('google-client-id') && $('google-client-id').value || '').trim();
      var gSec = ($('google-client-secret') && $('google-client-secret').value || '').trim();
      var showGoogle = !!(gCid || gSec || keys.GOOGLE_OAUTH_CLIENT_ID || isDay2);
      googleAdv.classList.toggle('hidden', !showGoogle);
    }

    var xSec = $('x-accounts-section');
    if (xSec) {
      var xCid = ($('x-client-id') && $('x-client-id').value || '').trim();
      var xCsec = ($('x-client-secret') && $('x-client-secret').value || '').trim();
      var showX = !!(xCid || xCsec || keys.X_OAUTH_CLIENT_SECRET || isDay2);
      xSec.classList.toggle('hidden', !showX);
    }
  }

  function repoCloneURL(repo) {
    return repo.clone_url || ('https://github.com/' + repo.full_name + '.git');
  }

  function repoShortName(repo) {
    if (!repo) return '';
    return String(repo.name || (repo.full_name || '').split('/')[1] || '').toLowerCase();
  }

  function parseRepoCreatedAt(repo) {
    if (!repo || !repo.created_at) return -Infinity;
    var ts = Date.parse(repo.created_at);
    return Number.isFinite(ts) ? ts : -Infinity;
  }

  function pickMostRecentRepo(candidates) {
    if (!candidates || candidates.length === 0) return null;
    var best = candidates[0];
    var bestTs = parseRepoCreatedAt(best);
    for (var i = 1; i < candidates.length; i++) {
      var ts = parseRepoCreatedAt(candidates[i]);
      if (ts > bestTs) {
        best = candidates[i];
        bestTs = ts;
      }
    }
    return best;
  }

  function pickBestRepo(repos) {
    if (!Array.isArray(repos) || repos.length === 0) return null;
    var exact = repos.filter(function (r) {
      return repoShortName(r) === 'aerial-config';
    });
    if (exact.length > 0) return pickMostRecentRepo(exact);
    var suffix = repos.filter(function (r) {
      return repoShortName(r).endsWith('-config');
    });
    if (suffix.length > 0) return pickMostRecentRepo(suffix);
    return pickMostRecentRepo(repos);
  }

  function updateRepoVerifiedStrip(repoURL, installID) {
    var strip = $('gh-repo-verified-strip');
    var textEl = $('gh-repo-verified-text');
    if (!strip || !textEl) return;
    var parsed = parseRepoURL(repoURL);
    if (!parsed || (state.ghRepoCount === 0 && state.mode !== 'day2')) {
      strip.classList.add('hidden');
      return;
    }
    var label = 'Linked ' + parsed.owner + '/' + parsed.name;
    var idStr = installID ? String(installID).trim() : (($('github-installation-id') && $('github-installation-id').value || '').trim());
    if (idStr) {
      label += ' \u00b7 Installation #' + idStr;
    }
    textEl.textContent = label;
    strip.classList.remove('hidden');
  }

  function updateBox3FieldsVisibility() {
    var wrap = $('config-repo-select-wrap');
    var manualFields = $('gh-repo-manual-fields');
    var changeBtn = $('btn-change-repo');
    var isLocked = state.mode === 'day2';
    var count = state.ghRepoCount || 0;
    var expanded = !isLocked && !!state.repoChangeExpanded;

    if (wrap) {
      var showSelect = !isLocked && (count > 1 || (count === 1 && expanded));
      wrap.classList.toggle('hidden', !showSelect);
    }
    if (manualFields) {
      var showManual = !isLocked && (count === 0 || expanded);
      manualFields.classList.toggle('hidden', !showManual);
    }
    if (changeBtn) {
      changeBtn.classList.toggle('hidden', isLocked);
      changeBtn.textContent = expanded ? 'Done' : 'Change';
    }
  }

  function maybeAutoRefreshInstallations() {
    if (state.currentScreen !== 3) return;
    var repoURL = ($('config-repo-url') && $('config-repo-url').value || '').trim();
    if (repoURL) return;
    var idVal = ($('github-installation-id') && $('github-installation-id').value || '').trim();
    loadGitHubInstallations(idVal);
  }

  async function loadGitHubInstallations(explicitInstallID) {
    if (state.loadingGitHubInstallations) return;
    state.loadingGitHubInstallations = true;
    try {
      var query = explicitInstallID ? ('?installation_id=' + encodeURIComponent(explicitInstallID)) : '';
      var data = await apiFetch('api/github/installations' + query);
      var tplBtn = $('btn-create-template-repo');
      if (tplBtn && data.template_create_url) {
        tplBtn.href = data.template_create_url;
      }
      var installBtn = $('btn-github-install-app');
      if (installBtn) {
        if (data.install_url) {
          installBtn.href = data.install_url;
          installBtn.classList.remove('hidden');
        } else {
          installBtn.classList.add('hidden');
        }
      }
      if (!data.configured) {
        updateScreen3Disclosure();
        return;
      }
      state.ghAppConfigured = true;
      updateScreen3Disclosure();
      if (data.installation_id && $('github-installation-id') && !$('github-installation-id').value) {
        $('github-installation-id').value = String(data.installation_id);
      }
      var repos = Array.isArray(data.repos) ? data.repos : [];
      state.ghRepoCount = repos.length;
      var sel = $('config-repo-select');
      var existingURL = ($('config-repo-url') && $('config-repo-url').value || '').trim();
      var matchedExisting = false;
      if (sel) {
        sel.innerHTML = '';
        repos.forEach(function (repo) {
          var opt = document.createElement('option');
          opt.value = repoCloneURL(repo);
          opt.textContent = repo.full_name + (repo.private ? ' (private)' : '');
          if (existingURL && opt.value === existingURL) {
            opt.selected = true;
            matchedExisting = true;
          }
          sel.appendChild(opt);
        });
      }
      if (repos.length === 1) {
        var onlyURL = repoCloneURL(repos[0]);
        if (!existingURL) {
          applySelectedRepo(onlyURL, data.installation_id);
        } else {
          updateRepoVerifiedStrip(existingURL, data.installation_id);
        }
      } else if (repos.length > 1) {
        if (!existingURL) {
          var best = pickBestRepo(repos);
          var bestURL = best ? repoCloneURL(best) : (sel ? sel.value : '');
          if (sel && bestURL) sel.value = bestURL;
          applySelectedRepo(bestURL, data.installation_id);
        } else if (sel && matchedExisting) {
          sel.value = existingURL;
          updateRepoVerifiedStrip(existingURL, data.installation_id);
        } else {
          if (sel) sel.selectedIndex = -1;
          updateRepoVerifiedStrip(existingURL, data.installation_id);
        }
      } else {
        updateRepoVerifiedStrip('', 0);
      }
      updateBox3FieldsVisibility();
    } catch (err) {
      showStatus('github-manifest-status', err.message, true);
    } finally {
      state.loadingGitHubInstallations = false;
    }
  }

  function applySelectedRepo(repoURL, installID) {
    if (repoURL && $('config-repo-url')) {
      $('config-repo-url').value = repoURL;
      var parsed = parseRepoURL(repoURL);
      if (parsed) {
        if ($('config-repo-owner')) $('config-repo-owner').value = parsed.owner;
        if ($('config-repo-name')) $('config-repo-name').value = parsed.name;
      }
    }
    if (installID && $('github-installation-id')) {
      $('github-installation-id').value = String(installID);
    }
    updateRepoVerifiedStrip(repoURL || ($('config-repo-url') && $('config-repo-url').value || ''), installID);
    updateScreen3Disclosure();
  }

  function showStatusWithPRLink(elId, prefixText, prURL, suffixText, isErr) {
    var el = $(elId);
    if (!el) return;
    el.textContent = '';
    if (prefixText) {
      el.appendChild(document.createTextNode(prefixText));
    }
    if (prURL) {
      var a = document.createElement('a');
      a.href = prURL;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.textContent = prURL;
      el.appendChild(a);
    }
    if (suffixText) {
      el.appendChild(document.createTextNode(suffixText));
    }
    el.classList.remove('hidden', 'ok', 'err');
    el.classList.add(isErr ? 'err' : 'ok');
  }

  /* API: Bootstrap */
  function setBootstrapAwaitingContinue(awaiting) {
    state.bootstrapAwaitingContinue = !!awaiting;
    var btn = $('btn-bootstrap');
    if (btn) {
      btn.textContent = awaiting ? 'Continue \u2192' : 'Connect & Continue \u2192';
    }
  }

  async function bootstrapCluster() {
    if (state.savingBootstrap) return;
    if (state.bootstrapAwaitingContinue) {
      setBootstrapAwaitingContinue(false);
      goToScreen(4);
      return;
    }
    var token = ($('discord-token').value || '').trim();
    var repoURL = ($('config-repo-url').value || '').trim();
    var name = ($('assistant-name').value || '').trim() || 'Aerial';
    syncAssistantName(name);
    var btn = $('btn-bootstrap');
    state.savingBootstrap = true;
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Connecting\u2026';
    }
    try {
      var body = Object.assign({
        discord_bot_token: token,
        assistant_name: name,
        config_repo_url: repoURL,
        system_channel_id: ($('system-channel-id').value || '').trim(),
        timezone: ($('cluster-timezone').value || '').trim(),
        admin_user: ($('admin-user') && $('admin-user').value || '').trim(),
        provision_cluster_heartbeat: $('provision-cluster-hb').checked,
      }, getPRParams());
      var res = await apiFetch('api/bootstrap', { method: 'POST', body: body });
      var details = ['Cluster bootstrapped.'];
      var needsAttention = !!res.pr_skipped || !!res.overrides_warning;
      var isDirectCommit = !!(res.direct_commit || (res.identity_pr && res.identity_pr.direct_commit));
      var hasPR = !isDirectCommit && !!(res.identity_pr && res.identity_pr.html_url);
      var hasDeferred = !!res.cluster_heartbeat_status;
      if (res.cluster_heartbeat_status) {
        details.push('Cluster telemetry heartbeat: ' + res.cluster_heartbeat_status + '.');
      }
      if (hasPR) {
        var prLabel = res.overrides_pr_included ? 'Bootstrap config PR: ' : 'Identity PR: ';
        var suffix = res.overrides_warning ? (' Warning: ' + res.overrides_warning) : '';
        showStatusWithPRLink('bootstrap-status', details.join(' ') + ' ' + prLabel, res.identity_pr.html_url, suffix, needsAttention);
      } else {
        if (res.pr_skipped) {
          details.push('Warning: no config PR was opened (missing GitHub App or repo parameters).');
        }
        if (res.overrides_warning) {
          details.push('Warning: ' + res.overrides_warning);
        }
        showStatus('bootstrap-status', details.join(' '), needsAttention);
      }
      loadStatus();
      if (hasPR || hasDeferred || needsAttention) {
        setBootstrapAwaitingContinue(true);
      } else {
        goToScreen(4);
      }
    } catch (err) {
      showStatus('bootstrap-status', err.message, true);
    } finally {
      state.savingBootstrap = false;
      if (btn) {
        btn.disabled = false;
        btn.textContent = state.bootstrapAwaitingContinue ? 'Continue \u2192' : 'Connect & Continue \u2192';
      }
    }
  }

  async function provisionClusterHeartbeat() {
    var channelID = ($('system-channel-id').value || '').trim();
    if (!channelID) {
      showStatus('bootstrap-status', 'Enter a System Alerts Discord Channel ID first.', true);
      return;
    }
    try {
      var res = await apiFetch('api/heartbeat/cluster', {
        method: 'POST',
        body: {
          system_channel_id: channelID,
          timezone: ($('cluster-timezone').value || '').trim(),
        },
      });
      showStatus('bootstrap-status', 'Cluster telemetry heartbeat: ' + (res.cluster_heartbeat_status || 'provisioned') + '.', false);
    } catch (err) {
      showStatus('bootstrap-status', err.message, true);
    }
  }

  /* API & UI: Engines (Screen 4) */
  function currentEngineSpec() {
    return state.engines.find(function (e) { return e.id === state.selectedEngineId; }) || state.engines[0] || null;
  }

  function engineConfigured(eng) {
    return (eng.secret_keys || []).some(function (k) {
      return !!(state.configuredKeys && state.configuredKeys[k]);
    });
  }

  function engineMeta(eng) {
    var fb = FALLBACK_ENGINES.find(function (f) { return f.id === eng.id; });
    var name = (fb && fb.display_name) || eng.display_name || eng.id;
    var glyph = name.charAt(0).toUpperCase();
    return {
      name: name,
      sub: (fb && fb.subtitle) || eng.id,
      glyph: glyph,
      icon: ENGINE_BRAND_ICONS[eng.id] || escapeHTML(glyph),
      signInName: ENGINE_SIGNIN_NAMES[eng.id] || name,
    };
  }

  async function loadEngines() {
    try {
      var data = await apiFetch('api/engines');
      state.engines = Array.isArray(data.engines) && data.engines.length > 0 ? data.engines : FALLBACK_ENGINES;
    } catch (_) {
      state.engines = FALLBACK_ENGINES;
    }
    if (!state.engines.some(function (e) { return e.id === state.selectedEngineId; }) && state.engines[0]) {
      state.selectedEngineId = state.engines[0].id;
    }
    syncEngineModelToDefault();
    renderEngineGrid();
    renderEngineSecrets();
  }

  function syncEngineModelToDefault() {
    var spec = currentEngineSpec();
    var sel = $('engine-model-select');
    var customInput = $('engine-model');
    if (!spec || !sel) return;

    var fb = FALLBACK_ENGINES.find(function (f) { return f.id === spec.id; });
    var models = Array.isArray(spec.models) && spec.models.length > 0
      ? spec.models
      : (fb && Array.isArray(fb.models) ? fb.models : []);

    sel.innerHTML = '';
    models.forEach(function (m) {
      var opt = document.createElement('option');
      opt.value = m.id;
      opt.textContent = m.display_name || m.id;
      sel.appendChild(opt);
    });

    var customOpt = document.createElement('option');
    customOpt.value = CUSTOM_MODEL_VALUE;
    customOpt.textContent = 'Custom model\u2026';
    sel.appendChild(customOpt);

    var defModel = (spec.default_model || '').trim();
    var hasDefault = models.some(function (m) { return m.id === defModel; });
    if (hasDefault) {
      sel.value = defModel;
      if (customInput) {
        customInput.value = '';
        customInput.classList.add('hidden');
      }
    } else if (defModel) {
      sel.value = CUSTOM_MODEL_VALUE;
      if (customInput) {
        customInput.value = defModel;
        customInput.classList.remove('hidden');
      }
    } else if (models.length > 0) {
      sel.value = models[0].id;
      if (customInput) {
        customInput.value = '';
        customInput.classList.add('hidden');
      }
    } else {
      sel.value = CUSTOM_MODEL_VALUE;
      if (customInput) {
        customInput.value = '';
        customInput.classList.remove('hidden');
      }
    }
    updateScreen4AdvancedSummary();
  }

  function renderEngineGrid() {
    var grid = $('engine-grid');
    if (!grid) return;
    grid.innerHTML = '';
    state.engines.forEach(function (eng) {
      var selected = eng.id === state.selectedEngineId;
      var meta = engineMeta(eng);
      var configured = engineConfigured(eng);
      var card = document.createElement('button');
      card.type = 'button';
      card.className = 'engine-card' + (selected ? ' selected' : '');
      card.setAttribute('role', 'radio');
      card.setAttribute('aria-checked', selected ? 'true' : 'false');
      card.innerHTML =
        '<div class="engine-card-main">' +
        '<div class="engine-icon engine-icon-' + escapeAttr(eng.id) + '" aria-hidden="true">' + meta.icon + '</div>' +
        '<div>' +
        '<div class="engine-name">' + escapeHTML(meta.name) +
        (configured ? ' <span class="badge badge-ok">Configured</span>' : '') +
        '</div>' +
        '<div class="engine-sub">' + escapeHTML(meta.sub) + '</div>' +
        '</div></div>' +
        '<span class="radio-dot" aria-hidden="true"></span>';
      card.addEventListener('click', function () {
        if (state.selectedEngineId !== eng.id) {
          cancelActiveCLILogin(true);
          state.selectedEngineId = eng.id;
          state.selectedSecretIdx = 0;
          state.agyAuthMode = 'oauth';
          state.engineDirty = true;
          setEngineAwaitingContinue(false);
          clearStatus('engine-status');
          syncEngineModelToDefault();
          renderEngineGrid();
          renderEngineAuthFields();
        }
      });
      grid.appendChild(card);
    });
  }

  function stopCLILoginPolling() {
    if (state.cliLoginPollTimer) {
      window.clearInterval(state.cliLoginPollTimer);
      state.cliLoginPollTimer = null;
    }
    if (state.cliLoginAdvanceTimer) {
      window.clearTimeout(state.cliLoginAdvanceTimer);
      state.cliLoginAdvanceTimer = null;
    }
  }

  function isCLILoginTerminal(status) {
    return status === 'completed' || status === 'failed' || status === 'cancelled';
  }

  function cancelActiveCLILogin(silent) {
    stopCLILoginPolling();
    state.cliLoginStartSeq += 1;
    var active = state.cliLogin;
    state.cliLogin = null;
    state.cliLoginStarting = false;
    state.cliLoginSubmittingCode = false;
    if (active && active.id && !isCLILoginTerminal(active.status)) {
      apiFetch('api/engines/login/' + encodeURIComponent(active.id), { method: 'DELETE' }).catch(function () {
        // Ignore cleanup errors when cancelling an in-flight login session.
      });
    }
    if (!silent) {
      clearStatus('engine-status');
      renderEngineAuthFields();
    }
  }

  async function startCLILogin(engineId) {
    if (state.cliLoginStarting) return;
    cancelActiveCLILogin(true);
    var seq = ++state.cliLoginStartSeq;
    clearStatus('engine-status');
    setEngineAwaitingContinue(false);
    state.cliLoginStarting = true;
    renderEngineAuthFields();
    try {
      var res = await apiFetch('api/engines/login/start', {
        method: 'POST',
        body: Object.assign({
          engine: engineId,
          model: getSelectedEngineModel(),
          set_default: $('engine-set-default').checked,
        }, getPRParams()),
      });
      if (seq !== state.cliLoginStartSeq || state.currentScreen !== 4 || state.selectedEngineId !== engineId) {
        if (res && res.id) {
          apiFetch('api/engines/login/' + encodeURIComponent(res.id), { method: 'DELETE' }).catch(function () {});
        }
        if (seq === state.cliLoginStartSeq) {
          state.cliLoginStarting = false;
        }
        return;
      }
      state.cliLogin = res;
      state.cliLoginStarting = false;
      renderEngineAuthFields();
      if (res && res.id && !isCLILoginTerminal(res.status)) {
        state.cliLoginPollTimer = window.setInterval(function () {
          pollCLILogin(res.id);
        }, 1500);
      } else if (res && res.status === 'completed') {
        handleCLILoginCompleted(res);
      }
    } catch (err) {
      if (seq !== state.cliLoginStartSeq) return;
      state.cliLoginStarting = false;
      state.cliLogin = null;
      showStatus('engine-status', err.message, true);
      renderEngineAuthFields();
    }
  }

  async function pollCLILogin(sessionId) {
    if (!state.cliLogin || state.cliLogin.id !== sessionId) {
      stopCLILoginPolling();
      return;
    }
    try {
      var res = await apiFetch('api/engines/login/' + encodeURIComponent(sessionId));
      if (!state.cliLogin || state.cliLogin.id !== sessionId) return;
      var prev = state.cliLogin;
      var changed = !prev ||
        prev.status !== res.status ||
        prev.auth_url !== res.auth_url ||
        prev.user_code !== res.user_code ||
        prev.needs_code !== res.needs_code ||
        prev.error !== res.error;
      state.cliLogin = res;
      if (changed) {
        var codeInput = $('cli-login-code-input');
        var savedCode = codeInput ? codeInput.value : '';
        var hadFocus = codeInput && document.activeElement === codeInput;
        renderEngineAuthFields();
        if (savedCode && $('cli-login-code-input')) {
          $('cli-login-code-input').value = savedCode;
          if (hadFocus) $('cli-login-code-input').focus();
        }
      }
      if (res.status === 'completed') {
        stopCLILoginPolling();
        handleCLILoginCompleted(res);
      } else if (res.status === 'failed') {
        stopCLILoginPolling();
        showStatus('engine-status', res.error || 'Sign-in failed. Try again or paste a credential manually.', true);
      } else if (res.status === 'cancelled') {
        stopCLILoginPolling();
      }
    } catch (_) {
      // Transient poll failure; retry on next interval.
    }
  }

  async function submitCLILoginCode() {
    var active = state.cliLogin;
    if (!active || !active.id || state.cliLoginSubmittingCode) return;
    var input = $('cli-login-code-input');
    var code = input ? (input.value || '').trim() : '';
    if (!code) {
      showStatus('engine-status', 'Paste the authorization code from your browser first.', true);
      if (input) input.focus();
      return;
    }
    clearStatus('engine-status');
    state.cliLoginSubmittingCode = true;
    var btn = $('btn-cli-login-submit-code');
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Completing\u2026';
    }
    try {
      var res = await apiFetch('api/engines/login/' + encodeURIComponent(active.id) + '/code', {
        method: 'POST',
        body: { code: code },
      });
      if (!state.cliLogin || state.cliLogin.id !== active.id) {
        return;
      }
      state.cliLogin = res;
      if (res.status === 'completed') {
        stopCLILoginPolling();
        handleCLILoginCompleted(res);
      }
    } catch (err) {
      if (!state.cliLogin || state.cliLogin.id !== active.id) {
        return;
      }
      showStatus('engine-status', err.message, true);
    } finally {
      if (state.cliLogin && state.cliLogin.id === active.id) {
        state.cliLoginSubmittingCode = false;
        renderEngineAuthFields();
      }
    }
  }

  function handleCLILoginCompleted(res) {
    state.engineDirty = false;
    var spec = currentEngineSpec();
    var meta = spec ? engineMeta(spec) : { signInName: res.engine || 'Engine' };
    var isDirectCommit = !!(res.direct_commit || (res.pr && res.pr.direct_commit));
    var hasPR = !isDirectCommit && !!(res.pr && res.pr.html_url);
    var prefix = res.storage === 'bootstrap_secret'
      ? 'Signed in with ' + meta.signInName + '. Staged credentials in bootstrap secrets.'
      : 'Signed in with ' + meta.signInName + ' and saved credentials.';
    if (hasPR) {
      showStatusWithPRLink('engine-status', prefix + ' PR: ', res.pr.html_url, '', false);
      setEngineAwaitingContinue(true);
    } else {
      showStatus('engine-status', prefix, false);
    }
    loadStatus();
    if (!hasPR) {
      state.cliLoginAdvanceTimer = window.setTimeout(function () {
        state.cliLoginAdvanceTimer = null;
        if (state.currentScreen === 4) {
          goToScreen(5);
        }
      }, 650);
    }
  }

  function buildManualSecretField(activeKey) {
    var activeMeta = SECRET_META[activeKey] || { label: activeKey, placeholder: 'Enter ' + activeKey };
    var isConfigured = !!(state.configuredKeys && state.configuredKeys[activeKey]);

    var wrap = document.createElement('div');
    wrap.className = 'field';
    var row = document.createElement('div');
    row.className = 'field-label-row';
    var lbl = document.createElement('label');
    lbl.htmlFor = 'eng-secret-active';
    lbl.textContent = activeMeta.label;
    row.appendChild(lbl);

    var badges = document.createElement('div');
    badges.className = 'label-badges';
    var hint = document.createElement('span');
    hint.className = 'hint-chip';
    hint.textContent = 'Stored write-only';
    badges.appendChild(hint);
    if (isConfigured) {
      var b = document.createElement('span');
      b.className = 'badge badge-ok';
      b.textContent = 'Configured';
      badges.appendChild(b);
    }
    row.appendChild(badges);

    var input = document.createElement('input');
    input.id = 'eng-secret-active';
    input.type = 'password';
    input.autocomplete = 'off';
    input.dataset.secretKey = activeKey;
    input.placeholder = activeMeta.placeholder;
    input.addEventListener('input', function () {
      setEngineAwaitingContinue(false);
      updateScreen4Disclosure();
    });

    wrap.appendChild(row);
    wrap.appendChild(input);
    return wrap;
  }

  function buildCLILoginPanel(spec) {
    var meta = engineMeta(spec);
    var panel = document.createElement('div');
    panel.id = 'cli-login-panel';
    panel.className = 'cli-login-panel';

    var header = document.createElement('div');
    header.className = 'cli-login-header';
    var title = document.createElement('div');
    title.className = 'cli-login-title';
    title.innerHTML = meta.icon + '<span>Sign in with ' + escapeHTML(meta.signInName) + '</span>';
    header.appendChild(title);

    if (engineConfigured(spec)) {
      var okBadge = document.createElement('span');
      okBadge.className = 'badge badge-ok';
      okBadge.textContent = 'Configured';
      header.appendChild(okBadge);
    }
    panel.appendChild(header);

    var session = state.cliLogin && state.cliLogin.engine === spec.id ? state.cliLogin : null;

    if (session && session.status === 'completed') {
      var success = document.createElement('div');
      success.className = 'cli-login-success';
      success.textContent = 'Signed in with ' + meta.signInName + ' \u2014 credentials saved securely.';
      panel.appendChild(success);
      return panel;
    }

    if (!session || session.status === 'failed' || session.status === 'cancelled') {
      var desc = document.createElement('p');
      desc.className = 'cli-login-desc';
      desc.textContent = 'Authenticate in your browser. Credentials are captured server-side and stored write-only.';
      panel.appendChild(desc);

      if (session && session.status === 'failed' && session.error) {
        var errBanner = document.createElement('div');
        errBanner.className = 'status-banner err';
        errBanner.setAttribute('role', 'alert');
        errBanner.textContent = session.error;
        panel.appendChild(errBanner);
      }

      var actions = document.createElement('div');
      actions.className = 'cli-login-actions';
      var startBtn = document.createElement('button');
      startBtn.id = 'btn-cli-login-start';
      startBtn.type = 'button';
      startBtn.className = 'btn btn-primary';
      startBtn.disabled = !!state.cliLoginStarting;
      startBtn.textContent = state.cliLoginStarting
        ? 'Starting sign-in\u2026'
        : ('Sign in with ' + meta.signInName);
      startBtn.addEventListener('click', function () {
        startCLILogin(spec.id);
      });
      actions.appendChild(startBtn);
      panel.appendChild(actions);
      return panel;
    }

    // Active session in progress.
    if (session.auth_url) {
      var linkRow = document.createElement('div');
      linkRow.className = 'cli-login-actions';
      var authLink = document.createElement('a');
      authLink.id = 'cli-login-auth-link';
      authLink.className = 'btn btn-primary';
      authLink.href = session.auth_url;
      authLink.target = '_blank';
      authLink.rel = 'noopener noreferrer';
      authLink.textContent = 'Open ' + meta.signInName + ' Sign-In \u2197';
      linkRow.appendChild(authLink);
      panel.appendChild(linkRow);
    }

    if (session.user_code) {
      var codeBox = document.createElement('div');
      codeBox.className = 'device-code-box';

      var codeMeta = document.createElement('div');
      codeMeta.className = 'device-code-meta';
      var codeLabel = document.createElement('span');
      codeLabel.className = 'device-code-label';
      codeLabel.textContent = 'Device Code';
      var codeVal = document.createElement('span');
      codeVal.id = 'cli-login-user-code';
      codeVal.className = 'device-code-value';
      codeVal.textContent = session.user_code;
      codeMeta.appendChild(codeLabel);
      codeMeta.appendChild(codeVal);
      codeBox.appendChild(codeMeta);

      var copyBtn = document.createElement('button');
      copyBtn.type = 'button';
      copyBtn.className = 'btn btn-secondary btn-sm';
      copyBtn.textContent = 'Copy';
      copyBtn.addEventListener('click', function () {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(session.user_code).then(function () {
            copyBtn.textContent = 'Copied!';
            window.setTimeout(function () { copyBtn.textContent = 'Copy'; }, 1500);
          }).catch(function () {});
        }
      });
      codeBox.appendChild(copyBtn);
      panel.appendChild(codeBox);

      var waitRow = document.createElement('div');
      waitRow.className = 'cli-login-status-row';
      waitRow.innerHTML = '<span class="cli-login-spinner" aria-hidden="true"></span><span>Waiting for browser approval\u2026</span>';
      panel.appendChild(waitRow);
    }

    if (session.needs_code) {
      var codeRow = document.createElement('div');
      codeRow.className = 'cli-login-code-row';
      var codeInput = document.createElement('input');
      codeInput.id = 'cli-login-code-input';
      codeInput.type = 'text';
      codeInput.autocomplete = 'off';
      codeInput.placeholder = 'Paste authorization code from browser';
      codeInput.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          submitCLILoginCode();
        }
      });
      var submitBtn = document.createElement('button');
      submitBtn.id = 'btn-cli-login-submit-code';
      submitBtn.type = 'button';
      submitBtn.className = 'btn btn-primary';
      submitBtn.disabled = !!state.cliLoginSubmittingCode;
      submitBtn.textContent = state.cliLoginSubmittingCode ? 'Completing\u2026' : 'Complete Sign-In';
      submitBtn.addEventListener('click', submitCLILoginCode);
      codeRow.appendChild(codeInput);
      codeRow.appendChild(submitBtn);
      panel.appendChild(codeRow);
    }

    if (!session.auth_url && !session.user_code && !session.needs_code) {
      var startingRow = document.createElement('div');
      startingRow.className = 'cli-login-status-row';
      startingRow.innerHTML = '<span class="cli-login-spinner" aria-hidden="true"></span><span>Starting sign-in\u2026</span>';
      panel.appendChild(startingRow);
    }

    var cancelRow = document.createElement('div');
    cancelRow.className = 'cli-login-actions';
    var cancelBtn = document.createElement('button');
    cancelBtn.id = 'btn-cli-login-cancel';
    cancelBtn.type = 'button';
    cancelBtn.className = 'btn btn-ghost btn-sm';
    cancelBtn.textContent = 'Cancel';
    cancelBtn.addEventListener('click', function () {
      cancelActiveCLILogin(false);
    });
    cancelRow.appendChild(cancelBtn);
    panel.appendChild(cancelRow);

    return panel;
  }

  function renderEngineAuthFields() {
    var spec = currentEngineSpec();
    var container = $('engine-secrets-container');
    if (!spec || !container) return;

    container.innerHTML = '';
    var keys = spec.secret_keys || [];
    if (keys.length === 0) return;

    if (spec.id === 'agy') {
      var seg = document.createElement('div');
      seg.className = 'segmented';
      seg.setAttribute('role', 'tablist');
      [
        { mode: 'oauth', label: 'Google Account (Sign in)' },
        { mode: 'api_key', label: 'Gemini API Key' },
      ].forEach(function (tab) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'segmented-btn' + (state.agyAuthMode === tab.mode ? ' active' : '');
        btn.setAttribute('role', 'tab');
        btn.setAttribute('aria-selected', state.agyAuthMode === tab.mode ? 'true' : 'false');
        btn.textContent = tab.label;
        btn.addEventListener('click', function () {
          if (state.agyAuthMode !== tab.mode) {
            cancelActiveCLILogin(true);
            state.agyAuthMode = tab.mode;
            renderEngineAuthFields();
          }
        });
        seg.appendChild(btn);
      });
      container.appendChild(seg);

      if (state.agyAuthMode === 'api_key') {
        container.appendChild(buildManualSecretField('GEMINI_HARNESS_API_KEY'));
        renderEngineHelp(spec.id);
        updateScreen4Disclosure();
        return;
      }
    }

    container.appendChild(buildCLILoginPanel(spec));

    var manualKey = spec.id === 'agy' ? 'ANTIGRAVITY_OAUTH_TOKEN' : keys[0];
    var details = document.createElement('details');
    details.className = 'manual-paste-disclosure';
    var summary = document.createElement('summary');
    summary.textContent = 'Or paste a token / JSON manually';
    var body = document.createElement('div');
    body.className = 'manual-paste-body';
    body.appendChild(buildManualSecretField(manualKey));
    details.appendChild(summary);
    details.appendChild(body);
    container.appendChild(details);

    renderEngineHelp(spec.id);
    updateScreen4Disclosure();
  }

  function renderEngineSecrets() {
    renderEngineAuthFields();
  }

  function renderEngineHelp(engineId) {
    var helpContainer = $('engine-help-container');
    if (!helpContainer) return;
    helpContainer.innerHTML = '';
    var help = ENGINE_HELP[engineId];
    if (!help) return;

    var details = document.createElement('details');
    details.className = 'help-disclosure';
    var summary = document.createElement('summary');
    summary.textContent = help.summary;
    var ol = document.createElement('ol');
    ol.className = 'help-steps';
    help.steps.forEach(function (stepHTML) {
      var li = document.createElement('li');
      li.innerHTML = stepHTML;
      ol.appendChild(li);
    });
    details.appendChild(summary);
    details.appendChild(ol);
    helpContainer.appendChild(details);
  }

  function setEngineAwaitingContinue(awaiting) {
    state.engineAwaitingContinue = !!awaiting;
    var btn = $('btn-save-engine');
    if (btn) {
      btn.textContent = awaiting ? 'Continue \u2192' : 'Save & Continue \u2192';
    }
  }

  async function saveEngine() {
    if (state.savingEngine) return;
    if (state.engineAwaitingContinue) {
      setEngineAwaitingContinue(false);
      goToScreen(5);
      return;
    }
    var spec = currentEngineSpec();
    if (!spec) return;
    var input = $('eng-secret-active');
    var secrets = {};
    var activeKey = input ? input.dataset.secretKey : '';
    var val = input ? (input.value || '').trim() : '';
    if (activeKey && val) {
      secrets[activeKey] = val;
    }

    if (!val && engineConfigured(spec)) {
      if (!state.engineDirty) {
        goToScreen(5);
        return;
      }
      showStatus('engine-status', 'Re-enter the credential for ' + engineMeta(spec).name + ' to apply engine or model changes.', true);
      return;
    }

    var btn = $('btn-save-engine');
    state.savingEngine = true;
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Saving\u2026';
    }
    try {
      var res = await apiFetch('api/engines/auth', {
        method: 'POST',
        body: Object.assign({
          engine: spec.id,
          model: getSelectedEngineModel(),
          set_default: $('engine-set-default').checked,
          secrets: secrets,
        }, getPRParams()),
      });
      var hasPR = !!(res.pr && res.pr.html_url);
      var msg = res.storage === 'bootstrap_secret'
        ? 'Staged credentials for ' + res.engine + ' in bootstrap secrets; they will sync automatically once Infisical starts.'
        : 'Saved credentials for ' + res.engine + '.';
      if (hasPR) {
        msg += ' PR: ' + res.pr.html_url;
      } else if (res.pr_skipped) {
        msg += ' Warning: no config PR was opened (missing GitHub App or repo parameters).';
      }
      showStatus('engine-status', msg, !!res.pr_skipped);
      state.engineDirty = false;
      loadStatus();
      if (hasPR) {
        setEngineAwaitingContinue(true);
      } else if (!res.pr_skipped) {
        goToScreen(5);
      }
    } catch (err) {
      showStatus('engine-status', err.message, true);
    } finally {
      state.savingEngine = false;
      if (btn) {
        btn.disabled = false;
        btn.textContent = state.engineAwaitingContinue ? 'Continue \u2192' : 'Save & Continue \u2192';
      }
    }
  }

  /* Screen 5: Connector Grid */
  function renderConnectorGrid() {
    var grid = $('connector-grid');
    if (!grid) return;
    grid.innerHTML = '';

    CONNECTORS.forEach(function (conn) {
      var selected = state.selectedConnectors.indexOf(conn.id) !== -1;
      var configured = isConnectorConfigured(conn);
      var tile = document.createElement('button');
      tile.type = 'button';
      tile.className = 'connector-tile' + (selected ? ' selected' : '');
      tile.setAttribute('aria-pressed', selected ? 'true' : 'false');
      tile.innerHTML =
        '<span class="tile-check" aria-hidden="true">' +
        '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6L9 17l-5-5"></path></svg>' +
        '</span>' +
        '<div class="connector-tile-icon" aria-hidden="true">' + conn.icon + '</div>' +
        '<div class="connector-tile-name">' + escapeHTML(conn.name) + '</div>' +
        '<div class="connector-tile-sub">' + escapeHTML(conn.sub) + '</div>' +
        (configured ? '<span class="badge badge-ok">Configured</span>' : '');
      tile.addEventListener('click', function () {
        var idx = state.selectedConnectors.indexOf(conn.id);
        if (idx === -1) {
          state.selectedConnectors.push(conn.id);
        } else {
          state.selectedConnectors.splice(idx, 1);
        }
        renderConnectorGrid();
      });
      grid.appendChild(tile);
    });

    var customTile = document.createElement('button');
    customTile.type = 'button';
    customTile.className = 'connector-tile connector-tile-dashed';
    customTile.innerHTML =
      '<div class="connector-tile-icon" aria-hidden="true">' +
      '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14M5 12h14"></path></svg>' +
      '</div>' +
      '<div class="connector-tile-name">+ Add your own</div>' +
      '<div class="connector-tile-sub">Any MCP or API</div>';
    customTile.addEventListener('click', function () {
      var card = $('custom-connector-card');
      if (card) card.classList.toggle('hidden');
    });
    grid.appendChild(customTile);

    var nextBtn = $('btn-screen-5-next');
    if (nextBtn) {
      var count = state.selectedConnectors.length;
      nextBtn.textContent = count > 0
        ? 'Set up ' + count + ' selected ' + (count === 1 ? 'app' : 'apps') + ' \u2192'
        : 'Continue \u2192';
    }
  }

  /* Screen 6: Guided Walkthrough */
  function currentWalkthroughConnector() {
    var id = state.selectedConnectors[state.walkthroughIdx];
    return CONNECTORS.find(function (c) { return c.id === id; }) || null;
  }

  function setWalkthroughAwaitingContinue(awaiting) {
    state.walkthroughAwaitingContinue = !!awaiting;
    var nextId = state.selectedConnectors[state.walkthroughIdx + 1];
    var nextConn = CONNECTORS.find(function (c) { return c.id === nextId; }) || null;
    var saveBtn = $('btn-screen-6-save');
    if (saveBtn) {
      if (awaiting) {
        saveBtn.textContent = nextConn ? 'Next: ' + nextConn.name + ' \u2192' : 'Finish \u2192';
      } else {
        saveBtn.textContent = nextConn ? 'Save & Next: ' + nextConn.name + ' \u2192' : 'Save & Finish \u2192';
      }
    }
  }

  function renderWalkthroughStep() {
    var conn = currentWalkthroughConnector();
    if (!conn) {
      goToScreen(7);
      return;
    }

    state.walkthroughAwaitingContinue = false;
    var total = state.selectedConnectors.length;
    var idx = state.walkthroughIdx;

    var progress = $('walkthrough-progress');
    if (progress) progress.textContent = 'App ' + (idx + 1) + ' of ' + total;
    var heroIcon = $('walkthrough-hero-icon');
    if (heroIcon) heroIcon.innerHTML = conn.icon;
    var title = $('screen-6-title');
    if (title) title.textContent = 'Connect ' + conn.name;
    var sub = $('screen-6-subtitle');
    if (sub) sub.textContent = conn.subtitle;

    document.querySelectorAll('.addon-panel').forEach(function (panel) {
      panel.classList.toggle('hidden', panel.id !== 'addon-panel-' + conn.id);
    });

    var skipBtn = $('btn-screen-6-skip');
    if (skipBtn) skipBtn.textContent = 'Skip ' + conn.name;

    setWalkthroughAwaitingContinue(false);
    updateScreen6Disclosures();
  }

  function advanceWalkthrough() {
    if (state.walkthroughIdx + 1 < state.selectedConnectors.length) {
      state.walkthroughIdx += 1;
      renderWalkthroughStep();
      window.scrollTo({ top: 0, behavior: 'smooth' });
    } else {
      goToScreen(7);
    }
  }

  /* API: Addons */
  async function saveGoogle() {
    var secrets = {};
    var cid = ($('google-client-id').value || '').trim();
    var csec = ($('google-client-secret').value || '').trim();
    if (cid) secrets.GOOGLE_OAUTH_CLIENT_ID = cid;
    if (csec) secrets.GOOGLE_OAUTH_CLIENT_SECRET = csec;
    try {
      var res = await apiFetch('api/addons/google', {
        method: 'POST',
        body: Object.assign({
          secrets: secrets,
          primary_email: ($('google-primary-email').value || '').trim(),
          assistant_email: ($('google-assistant-email').value || '').trim(),
          channel_id: ($('google-channel-id').value || '').trim(),
          timezone: ($('cluster-timezone') && $('cluster-timezone').value || '').trim(),
          enable_gmail: $('google-enable-gmail').checked,
          enable_calendar: $('google-enable-calendar').checked,
          provision_heartbeat: $('google-provision-hb').checked,
        }, getPRParams()),
      });
      var msg = 'Google Workspace secrets saved.';
      if (res.heartbeat_status) msg += ' Inbox & Calendar heartbeat: ' + res.heartbeat_status + '.';
      if (res.pr && res.pr.html_url) {
        msg += ' PR: ' + res.pr.html_url;
      } else if (res.pr_skipped) {
        msg += ' Warning: no config PR was opened (missing GitHub App or repo parameters).';
      }
      showStatus('google-status', msg, !!res.pr_skipped);
      loadStatus();
      return { ok: !res.pr_skipped, stay: !!(res.pr && res.pr.html_url) || !!res.heartbeat_status };
    } catch (err) {
      showStatus('google-status', err.message, true);
      return { ok: false, stay: false };
    }
  }

  async function saveHA() {
    var secrets = {};
    var url = ($('ha-url').value || '').trim();
    var tok = ($('ha-token').value || '').trim();
    if (url) secrets.HA_URL = url;
    if (tok) secrets.HA_TOKEN = tok;
    try {
      var res = await apiFetch('api/addons/homeassistant', {
        method: 'POST',
        body: Object.assign({ secrets: secrets }, getPRParams()),
      });
      var haMsg = res.pr && res.pr.html_url
        ? 'Saved. PR: ' + res.pr.html_url
        : (res.pr_skipped ? 'Home Assistant secrets saved, but no config PR was opened (missing GitHub App or repo parameters).' : 'Home Assistant saved.');
      showStatus('ha-status', haMsg, !!res.pr_skipped);
      loadStatus();
      return { ok: !res.pr_skipped, stay: !!(res.pr && res.pr.html_url) };
    } catch (err) {
      showStatus('ha-status', err.message, true);
      return { ok: false, stay: false };
    }
  }

  async function saveCF() {
    var secrets = {};
    var tok = ($('cf-token').value || '').trim();
    if (tok) secrets.CLOUDFLARE_MCP_TOKEN = tok;
    try {
      var res = await apiFetch('api/addons/cloudflare', {
        method: 'POST',
        body: Object.assign({ secrets: secrets }, getPRParams()),
      });
      var cfMsg = res.pr && res.pr.html_url
        ? 'Saved. PR: ' + res.pr.html_url
        : (res.pr_skipped ? 'Cloudflare secrets saved, but no config PR was opened (missing GitHub App or repo parameters).' : 'Cloudflare saved.');
      showStatus('cf-status', cfMsg, !!res.pr_skipped);
      loadStatus();
      return { ok: !res.pr_skipped, stay: !!(res.pr && res.pr.html_url) };
    } catch (err) {
      showStatus('cf-status', err.message, true);
      return { ok: false, stay: false };
    }
  }

  function renderBskyAccounts() {
    var container = $('bsky-accounts');
    if (!container) return;
    container.innerHTML = '';
    state.bskyAccounts.forEach(function (acct, idx) {
      var row = document.createElement('div');
      row.className = 'account-row';
      row.innerHTML =
        '<div class="account-row-header"><strong>Account #' + (idx + 1) + '</strong>' +
        (state.bskyAccounts.length > 1 ? '<button type="button" class="btn btn-secondary btn-sm" data-remove-bsky="' + idx + '">Remove</button>' : '') +
        '</div>' +
        '<div class="grid-2">' +
        '<div class="field"><label>Alias</label><input type="text" data-bsky-field="alias" data-idx="' + idx + '" value="' + escapeAttr(acct.alias) + '" placeholder="main" /></div>' +
        '<div class="field"><label>Handle</label><input type="text" data-bsky-field="handle" data-idx="' + idx + '" value="' + escapeAttr(acct.handle) + '" placeholder="user.bsky.social" /></div>' +
        '<div class="field"><label>App Password (write-only)</label><input type="password" autocomplete="off" data-bsky-field="appPassword" data-idx="' + idx + '" value="' + escapeAttr(acct.appPassword) + '" placeholder="xxxx-xxxx-xxxx-xxxx" /></div>' +
        '<div class="field"><label>Discord Alert Channel ID</label><input type="text" data-bsky-field="channelId" data-idx="' + idx + '" value="' + escapeAttr(acct.channelId) + '" placeholder="123456789012345678" /></div>' +
        '</div>' +
        '<label class="switch-row"><span class="switch-label">Require approval on writes</span><span class="switch"><input type="checkbox" data-bsky-check="requireApproval" data-idx="' + idx + '"' + (acct.requireApproval ? ' checked' : '') + ' /><span class="switch-track" aria-hidden="true"></span></span></label>' +
        '<label class="switch-row"><span class="switch-label">Watch replies, mentions &amp; DMs</span><span class="switch"><input type="checkbox" data-bsky-check="watchEvents" data-idx="' + idx + '"' + (acct.watchEvents ? ' checked' : '') + ' /><span class="switch-track" aria-hidden="true"></span></span></label>';
      container.appendChild(row);
    });
    container.querySelectorAll('[data-bsky-field]').forEach(function (el) {
      el.addEventListener('input', function () {
        state.bskyAccounts[parseInt(el.dataset.idx, 10)][el.dataset.bskyField] = el.value;
      });
    });
    container.querySelectorAll('[data-bsky-check]').forEach(function (el) {
      el.addEventListener('change', function () {
        state.bskyAccounts[parseInt(el.dataset.idx, 10)][el.dataset.bskyCheck] = el.checked;
      });
    });
    container.querySelectorAll('[data-remove-bsky]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        state.bskyAccounts.splice(parseInt(btn.dataset.removeBsky, 10), 1);
        captureSetupTokenFromURL();
        renderBskyAccounts();
      });
    });
  }

  async function saveBsky() {
    var secrets = {};
    var accounts = state.bskyAccounts.map(function (a) {
      var alias = (a.alias || '').trim();
      var envKey = 'BSKY_' + alias.toUpperCase().replace(/-/g, '_') + '_APP_PASSWORD';
      if ((a.appPassword || '').trim()) {
        secrets[envKey] = a.appPassword.trim();
      }
      return {
        alias: alias,
        handle: (a.handle || '').trim(),
        require_approval_on_writes: !!a.requireApproval,
        watch_events: !!a.watchEvents,
        channel_id: (a.channelId || '').trim(),
      };
    });
    try {
      var res = await apiFetch('api/addons/bluesky', {
        method: 'POST',
        body: Object.assign({ secrets: secrets, accounts: accounts }, getPRParams()),
      });
      var msg = 'Bluesky secrets saved.';
      if (res.watches_status) msg += ' Event watches: ' + res.watches_status + '.';
      if (res.pr && res.pr.html_url) {
        msg += ' PR: ' + res.pr.html_url;
      } else if (res.pr_skipped) {
        msg += ' Warning: no config PR was opened (missing GitHub App or repo parameters).';
      }
      showStatus('bsky-status', msg, !!res.pr_skipped);
      loadStatus();
      return { ok: !res.pr_skipped, stay: !!(res.pr && res.pr.html_url) || !!res.watches_status };
    } catch (err) {
      showStatus('bsky-status', err.message, true);
      return { ok: false, stay: false };
    }
  }

  function getXOAuthBaseURL() {
    var raw = ($('x-callback-base-url') && $('x-callback-base-url').value || '').trim().replace(/\/+$/, '');
    if (!raw && window.location.protocol === 'https:') {
      return window.location.origin;
    }
    if (!raw) {
      return '';
    }
    try {
      var parsed = new URL(raw);
      if (parsed.protocol !== 'https:') {
        return '';
      }
      return parsed.origin + parsed.pathname.replace(/\/+$/, '');
    } catch (_) {
      return '';
    }
  }

  function updateXCallbackDisplay() {
    var base = getXOAuthBaseURL();
    var cbEl = $('x-callback-url');
    if (cbEl) {
      cbEl.textContent = (base || 'https://oauth.your-domain.example') + '/oauth/x/callback';
    }
    renderXAccounts();
  }

  function buildXConnectURL(alias) {
    var oauthBase = getXOAuthBaseURL();
    if (!oauthBase || !/^https:\/\//i.test(oauthBase)) {
      return '#';
    }
    return oauthBase + '/oauth/x/' + encodeURIComponent(alias) + '/start';
  }

  function renderXAccounts() {
    var container = $('x-accounts');
    if (!container) return;
    container.innerHTML = '';
    var oauthBase = getXOAuthBaseURL();
    state.xAccounts.forEach(function (acct, idx) {
      var alias = (acct.alias || '').trim();
      var titleText = alias ? ('Account @' + alias) : ('Account #' + (idx + 1));
      var connectLabel = alias ? ('Connect @' + alias) : 'Connect';
      var connectURL = alias ? buildXConnectURL(alias) : '#';
      var row = document.createElement('div');
      row.className = 'account-row';
      row.innerHTML =
        '<div class="account-row-header"><strong>' + escapeHTML(titleText) + '</strong>' +
        '<div class="account-row-actions">' +
        (oauthBase
          ? '<a class="btn btn-secondary btn-sm' + (alias ? '' : ' hidden') + '" href="' + escapeAttr(connectURL) + '" target="_blank" rel="noopener noreferrer">' + escapeHTML(connectLabel) + '</a>' +
            '<span class="badge badge-warn' + (alias ? ' hidden' : '') + '" data-x-alias-hint>Enter an alias first</span>'
          : '<span class="badge badge-warn">Set HTTPS OAuth URL first</span>') +
        (state.xAccounts.length > 1 ? '<button type="button" class="btn btn-secondary btn-sm" data-remove-x="' + idx + '">Remove</button>' : '') +
        '</div></div>' +
        '<div class="grid-2">' +
        '<div class="field"><label>Alias</label><input type="text" data-x-field="alias" data-idx="' + idx + '" value="' + escapeAttr(acct.alias) + '" placeholder="main" /></div>' +
        '<div class="field"><label>Scope Preset</label><select data-x-field="scopePreset" data-idx="' + idx + '">' +
        '<option value="read_write"' + (acct.scopePreset === 'read_write' ? ' selected' : '') + '>Read &amp; Write</option>' +
        '<option value="read_only"' + (acct.scopePreset === 'read_only' ? ' selected' : '') + '>Read Only</option>' +
        '<option value="full"' + (acct.scopePreset === 'full' ? ' selected' : '') + '>Full (incl. DMs)</option>' +
        '</select></div>' +
        '<div class="field"><label>Discord Alert Channel ID</label><input type="text" data-x-field="channelId" data-idx="' + idx + '" value="' + escapeAttr(acct.channelId) + '" placeholder="123456789012345678" /></div>' +
        '</div>' +
        '<label class="switch-row"><span class="switch-label">Watch replies, mentions &amp; DMs</span><span class="switch"><input type="checkbox" data-x-check="watchEvents" data-idx="' + idx + '"' + (acct.watchEvents ? ' checked' : '') + ' /><span class="switch-track" aria-hidden="true"></span></span></label>';
      container.appendChild(row);
    });
    container.querySelectorAll('[data-x-field]').forEach(function (el) {
      var evt = el.tagName === 'SELECT' ? 'change' : 'input';
      el.addEventListener(evt, function () {
        var idx = parseInt(el.dataset.idx, 10);
        state.xAccounts[idx][el.dataset.xField] = el.value;
        if (el.dataset.xField === 'alias') {
          var row = el.closest('.account-row');
          var link = row && row.querySelector('a.btn');
          var hint = row && row.querySelector('[data-x-alias-hint]');
          var title = row && row.querySelector('.account-row-header strong');
          var a = (el.value || '').trim();
          if (link) {
            link.href = a ? buildXConnectURL(a) : '#';
            link.textContent = a ? ('Connect @' + a) : 'Connect';
            link.classList.toggle('hidden', !a);
          }
          if (hint) {
            hint.classList.toggle('hidden', !!a);
          }
          if (title) title.textContent = a ? ('Account @' + a) : ('Account #' + (idx + 1));
        }
      });
    });
    container.querySelectorAll('[data-x-check]').forEach(function (el) {
      el.addEventListener('change', function () {
        state.xAccounts[parseInt(el.dataset.idx, 10)][el.dataset.xCheck] = el.checked;
      });
    });
    container.querySelectorAll('[data-remove-x]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        state.xAccounts.splice(parseInt(btn.dataset.removeX, 10), 1);
        renderXAccounts();
      });
    });
  }

  async function saveX() {
    var callbackBase = getXOAuthBaseURL();
    if (!/^https:\/\//i.test(callbackBase)) {
      showStatus('x-status', 'Enter an https:// OAuth Callback Base URL routed to egress-proxy:4032 before saving X.', true);
      return false;
    }
    var secrets = {};
    var csec = ($('x-client-secret').value || '').trim();
    if (csec) secrets.X_OAUTH_CLIENT_SECRET = csec;
    var accounts = state.xAccounts.map(function (a) {
      return {
        alias: (a.alias || '').trim(),
        scopes: SCOPE_PRESETS[a.scopePreset] || SCOPE_PRESETS.read_write,
        watch_events: !!a.watchEvents,
        channel_id: (a.channelId || '').trim(),
      };
    });
    try {
      var res = await apiFetch('api/addons/x', {
        method: 'POST',
        body: Object.assign({
          client_id: ($('x-client-id').value || '').trim(),
          callback_base_url: callbackBase,
          secrets: secrets,
          accounts: accounts,
        }, getPRParams()),
      });
      var msg = 'X secrets saved.';
      if (res.watches_status) msg += ' Event watches: ' + res.watches_status + '.';
      if (res.pr && res.pr.html_url) {
        msg += ' PR: ' + res.pr.html_url;
      } else if (res.pr_skipped) {
        msg += ' Warning: no config PR was opened (missing GitHub App or repo parameters).';
      }
      showStatus('x-status', msg, !!res.pr_skipped);
      loadStatus();
      return { ok: !res.pr_skipped, stay: true };
    } catch (err) {
      showStatus('x-status', err.message, true);
      return { ok: false, stay: false };
    }
  }

  function setWalkthroughButtonsDisabled(disabled) {
    ['btn-screen-6-save', 'btn-screen-6-skip', 'btn-screen-6-back'].forEach(function (id) {
      var el = $(id);
      if (el) el.disabled = !!disabled;
    });
  }

  async function saveCurrentWalkthroughConnector() {
    if (state.savingWalkthrough) return;
    if (state.walkthroughAwaitingContinue) {
      setWalkthroughAwaitingContinue(false);
      advanceWalkthrough();
      return;
    }
    var conn = currentWalkthroughConnector();
    if (!conn) return;
    var startIdx = state.walkthroughIdx;
    var startScreen = state.currentScreen;
    var saveBtn = $('btn-screen-6-save');
    var prevSaveLabel = saveBtn ? saveBtn.textContent : '';
    state.savingWalkthrough = true;
    setWalkthroughButtonsDisabled(true);
    if (saveBtn) saveBtn.textContent = 'Saving\u2026';
    try {
      var result = { ok: false, stay: false };
      if (conn.id === 'google') result = await saveGoogle();
      else if (conn.id === 'homeassistant') result = await saveHA();
      else if (conn.id === 'cloudflare') result = await saveCF();
      else if (conn.id === 'bluesky') result = await saveBsky();
      else if (conn.id === 'x') result = await saveX();

      if (state.currentScreen !== startScreen || state.walkthroughIdx !== startIdx) {
        return;
      }
      if (result.ok) {
        if (result.stay) {
          setWalkthroughAwaitingContinue(true);
        } else {
          advanceWalkthrough();
        }
      }
    } finally {
      state.savingWalkthrough = false;
      setWalkthroughButtonsDisabled(false);
      if (saveBtn && !state.walkthroughAwaitingContinue && state.currentScreen === startScreen && state.walkthroughIdx === startIdx) {
        saveBtn.textContent = prevSaveLabel;
      }
    }
  }

  /* Screen 7: Ready */
  function buildStarterPrompt() {
    var name = (state.assistantName || 'Aerial').trim() || 'Aerial';
    return 'Hey ' + name + '! I just finished setting you up. Walk me through what you can help with, ask me a few quick questions to personalize your personality, suggest 2\u20133 easy daily routines to set up right now, and see what extra apps or tools we should connect.';
  }

  function renderReadyScreen() {
    var name = (state.assistantName || 'Aerial').trim() || 'Aerial';
    var heading = $('ready-heading');
    if (heading) heading.textContent = name + ' is ready!';
    var box = $('starter-prompt');
    if (box) box.textContent = buildStarterPrompt();
    var testCh = $('test-turn-channel-id');
    var sysCh = $('system-channel-id');
    if (testCh && !testCh.value && sysCh && sysCh.value) {
      testCh.value = sysCh.value.trim();
    }
  }

  async function sendTestTurn() {
    var channelID = ($('test-turn-channel-id') && $('test-turn-channel-id').value || '').trim();
    if (!channelID) {
      showStatus('test-turn-status', 'Enter a Discord Channel ID first.', true);
      return;
    }
    var btn = $('btn-send-test-turn');
    if (btn) btn.disabled = true;
    clearStatus('test-turn-status');
    try {
      var res = await apiFetch('api/test-turn', {
        method: 'POST',
        body: { channel_id: channelID },
      });
      showStatus('test-turn-status', 'Test message enqueued (' + (res.status || 'accepted') + ') to channel ' + channelID + '.', false);
    } catch (err) {
      showStatus('test-turn-status', err.message, true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function enableMorningBrief() {
    var channelID = ($('test-turn-channel-id') && $('test-turn-channel-id').value || '').trim() ||
      ($('system-channel-id') && $('system-channel-id').value || '').trim();
    if (!channelID) {
      showStatus('routines-status', 'Enter a Discord Channel ID above first.', true);
      return;
    }
    var btn = $('btn-routine-morning-brief');
    if (btn) btn.disabled = true;
    try {
      var res = await apiFetch('api/routines/morning-brief', {
        method: 'POST',
        body: {
          channel_id: channelID,
          timezone: ($('cluster-timezone') && $('cluster-timezone').value || '').trim(),
          assistant_name: state.assistantName || 'Aerial',
        },
      });
      if (res.status === 'deferred') {
        showStatus('routines-status', 'Morning Brief could not be provisioned yet (Haro unavailable) — retry once the cluster is ready.', true);
      } else {
        showStatus('routines-status', 'Morning Brief routine: ' + (res.status || 'provisioned') + '.', false);
      }
    } catch (err) {
      showStatus('routines-status', err.message, true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function enableClusterHeartbeatFromReady() {
    var channelID = ($('test-turn-channel-id') && $('test-turn-channel-id').value || '').trim() ||
      ($('system-channel-id') && $('system-channel-id').value || '').trim();
    if (!channelID) {
      showStatus('routines-status', 'Enter a Discord Channel ID above first.', true);
      return;
    }
    var btn = $('btn-routine-cluster-hb');
    if (btn) btn.disabled = true;
    try {
      var res = await apiFetch('api/bootstrap/cluster-heartbeat', {
        method: 'POST',
        body: {
          system_channel_id: channelID,
          timezone: ($('cluster-timezone') && $('cluster-timezone').value || '').trim(),
        },
      });
      showStatus('routines-status', 'Cluster Health Alert: ' + (res.cluster_heartbeat_status || 'provisioned') + '.', false);
    } catch (err) {
      showStatus('routines-status', err.message, true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function copyText(text, btn, defaultLabel) {
    try {
      await navigator.clipboard.writeText(text);
      if (btn) {
        btn.textContent = 'Copied!';
        setTimeout(function () { btn.textContent = defaultLabel; }, 1800);
      }
    } catch (_) {
      if (btn) btn.textContent = 'Copy failed';
    }
  }

  function init() {
    initTheme();
    initStepDots();

    // Auto-detect browser timezone
    var detectedTZ = 'America/Los_Angeles';
    try {
      detectedTZ = Intl.DateTimeFormat().resolvedOptions().timeZone || 'America/Los_Angeles';
    } catch (_) {
      detectedTZ = 'America/Los_Angeles';
    }
    var tzInput = $('cluster-timezone');
    if (tzInput && !tzInput.value) {
      tzInput.value = detectedTZ;
    }
    updateScreen3AdvancedSummary();

    // Screen 1
    $('assistant-name').addEventListener('input', function () {
      syncAssistantName($('assistant-name').value);
    });
    $('btn-save-identity').addEventListener('click', saveIdentity);
    $('btn-screen-1-next').addEventListener('click', function () { goToScreen(2); });

    // Screen 2
    $('btn-verify-discord').addEventListener('click', verifyDiscordToken);
    $('discord-token').addEventListener('blur', function () {
      if (($('discord-token').value || '').trim()) verifyDiscordToken();
    });
    $('discord-token').addEventListener('paste', function () {
      setTimeout(function () {
        if (($('discord-token').value || '').trim()) verifyDiscordToken();
      }, 0);
    });
    $('btn-screen-2-back').addEventListener('click', function () { goToScreen(1); });
    $('btn-screen-2-next').addEventListener('click', function () { goToScreen(3); });

    // Screen 3
    $('btn-github-manifest').addEventListener('click', startGitHubManifest);
    if ($('btn-refresh-repos')) {
      $('btn-refresh-repos').addEventListener('click', function () {
        var idVal = ($('github-installation-id') && $('github-installation-id').value || '').trim();
        loadGitHubInstallations(idVal);
      });
    }
    if ($('config-repo-select')) {
      $('config-repo-select').addEventListener('change', function () {
        applySelectedRepo($('config-repo-select').value, 0);
      });
    }
    if ($('btn-change-repo')) {
      $('btn-change-repo').addEventListener('click', function () {
        state.repoChangeExpanded = !state.repoChangeExpanded;
        updateBox3FieldsVisibility();
      });
    }
    $('config-repo-url').addEventListener('input', function () {
      var parsed = parseRepoURL($('config-repo-url').value);
      if (parsed) {
        if ($('config-repo-owner')) $('config-repo-owner').value = parsed.owner;
        if ($('config-repo-name')) $('config-repo-name').value = parsed.name;
      }
      updateRepoVerifiedStrip($('config-repo-url').value);
    });
    if ($('github-installation-id')) {
      $('github-installation-id').addEventListener('input', function () {
        updateRepoVerifiedStrip($('config-repo-url') ? $('config-repo-url').value : '');
      });
    }
    window.addEventListener('focus', maybeAutoRefreshInstallations);
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible') {
        maybeAutoRefreshInstallations();
      }
    });
    if (tzInput) tzInput.addEventListener('input', updateScreen3AdvancedSummary);
    $('provision-cluster-hb').addEventListener('change', updateScreen3AdvancedSummary);
    $('btn-provision-cluster-hb').addEventListener('click', provisionClusterHeartbeat);
    $('btn-bootstrap').addEventListener('click', bootstrapCluster);
    $('btn-screen-3-skip').addEventListener('click', function () { goToScreen(4); });
    $('btn-screen-3-back').addEventListener('click', function () { goToScreen(2); });
    $('screen-3').addEventListener('input', function () { setBootstrapAwaitingContinue(false); });

    // Screen 4
    var modelSelect = $('engine-model-select');
    if (modelSelect) {
      modelSelect.addEventListener('change', function () {
        var customInput = $('engine-model');
        var isCustom = modelSelect.value === CUSTOM_MODEL_VALUE;
        if (customInput) {
          customInput.classList.toggle('hidden', !isCustom);
          if (isCustom) customInput.focus();
        }
        state.engineDirty = true;
        setEngineAwaitingContinue(false);
        updateScreen4AdvancedSummary();
      });
    }
    $('engine-model').addEventListener('input', function () {
      state.engineDirty = true;
      setEngineAwaitingContinue(false);
      updateScreen4AdvancedSummary();
    });
    $('btn-save-engine').addEventListener('click', saveEngine);
    $('btn-screen-4-skip').addEventListener('click', function () { goToScreen(5); });
    $('btn-screen-4-back').addEventListener('click', function () { goToScreen(3); });

    // Screen 5
    $('btn-screen-5-back').addEventListener('click', function () { goToScreen(4); });
    $('btn-screen-5-skip').addEventListener('click', function () { goToScreen(7); });
    $('btn-screen-5-next').addEventListener('click', function () {
      if (state.selectedConnectors.length > 0) {
        state.walkthroughIdx = 0;
        goToScreen(6);
      } else {
        goToScreen(7);
      }
    });

    // Screen 6
    $('btn-screen-6-back').addEventListener('click', function () {
      if (state.walkthroughIdx > 0) {
        state.walkthroughIdx -= 1;
        renderWalkthroughStep();
      } else {
        goToScreen(5);
      }
    });
    $('btn-screen-6-skip').addEventListener('click', advanceWalkthrough);
    $('btn-screen-6-save').addEventListener('click', saveCurrentWalkthroughConnector);
    $('screen-6').addEventListener('input', function () {
      if (state.walkthroughAwaitingContinue) setWalkthroughAwaitingContinue(false);
    });

    var cbInput = $('x-callback-base-url');
    if (cbInput) {
      if (window.location.protocol === 'https:') {
        cbInput.value = window.location.origin;
      }
      cbInput.addEventListener('input', updateXCallbackDisplay);
    }
    updateXCallbackDisplay();

    $('btn-add-bsky').addEventListener('click', function () {
      state.bskyAccounts.push({ alias: '', handle: '', appPassword: '', requireApproval: true, watchEvents: true, channelId: '' });
      captureSetupTokenFromURL();
      renderBskyAccounts();
    });
    $('btn-add-x').addEventListener('click', function () {
      state.xAccounts.push({ alias: '', scopePreset: 'read_write', watchEvents: true, channelId: '' });
      renderXAccounts();
    });
    $('btn-copy-x-cb').addEventListener('click', function () {
      copyText($('x-callback-url').textContent, $('btn-copy-x-cb'), 'Copy');
    });
    ['google-client-id', 'google-client-secret', 'x-client-id', 'x-client-secret'].forEach(function (id) {
      if ($(id)) {
        $(id).addEventListener('input', updateScreen6Disclosures);
      }
    });

    // Screen 7
    if ($('btn-refresh-ready-status')) {
      $('btn-refresh-ready-status').addEventListener('click', loadStatus);
    }
    if ($('btn-send-test-turn')) {
      $('btn-send-test-turn').addEventListener('click', sendTestTurn);
    }
    if ($('btn-routine-morning-brief')) {
      $('btn-routine-morning-brief').addEventListener('click', enableMorningBrief);
    }
    if ($('btn-routine-cluster-hb')) {
      $('btn-routine-cluster-hb').addEventListener('click', enableClusterHeartbeatFromReady);
    }
    $('btn-copy-prompt').addEventListener('click', function () {
      copyText(buildStarterPrompt(), $('btn-copy-prompt'), 'Copy Starter Message');
    });
    $('btn-connect-more').addEventListener('click', function () { goToScreen(5); });

    // Keyboard navigation when not focused in an input/textarea/select
    document.addEventListener('keydown', function (e) {
      var tag = document.activeElement && document.activeElement.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || tag === 'BUTTON' || tag === 'A') {
        return;
      }
      if (e.key === 'ArrowLeft' && state.currentScreen > 1) {
        goToScreen(state.currentScreen - 1);
      }
    });

    captureSetupTokenFromURL();
    try {
      var savedAvatarURL = window.localStorage.getItem('aerial_bot_avatar_url') || window.sessionStorage.getItem('aerial_bot_avatar_url') || '';
      if (savedAvatarURL) syncBrandAvatar(savedAvatarURL);
      var savedName = window.localStorage.getItem('aerial_assistant_name') || window.sessionStorage.getItem('aerial_assistant_name') || '';
      if (savedName) {
        if ($('assistant-name')) $('assistant-name').value = savedName;
        syncAssistantName(savedName);
      }
    } catch (_) {
      // Ignore storage errors in restricted contexts.
    }
    renderBskyAccounts();
    renderXAccounts();
    renderConnectorGrid();
    renderReadyScreen();
    loadEngines();
    loadStatus();

    if ($('btn-copy-token-cmd')) {
      $('btn-copy-token-cmd').addEventListener('click', function () {
        var cmdEl = $('token-kubectl-cmd');
        if (cmdEl) copyText(cmdEl.textContent, $('btn-copy-token-cmd'), 'Copy');
      });
    }

    var params = new URLSearchParams(window.location.search);
    var stepParam = parseInt(params.get('step') || '', 10);
    var ghInstalled = params.get('github_installed') === '1';
    var ghCreated = params.get('github_created') === '1';
    var installIDParam = (params.get('installation_id') || '').trim();
    if (installIDParam && $('github-installation-id')) {
      $('github-installation-id').value = installIDParam;
    }
    if (ghInstalled || ghCreated) {
      state.ghRedirectedBack = true;
    }
    updateScreen3Disclosure();
    updateScreen4Disclosure();
    updateScreen6Disclosures();
    if (stepParam === 3 || ghInstalled || ghCreated) {
      state.hasAutoNavigated = true;
      goToScreen(3);
      if (ghInstalled) {
        showStatus('github-manifest-status', 'GitHub App installed (Installation ID ' + (installIDParam || 'detected') + ').', false);
      } else if (ghCreated) {
        showStatus('github-manifest-status', 'GitHub App created. Install it on your config repo or select it below.', false);
      }
    } else if (stepParam >= 1 && stepParam <= 7) {
      state.hasAutoNavigated = true;
      goToScreen(stepParam);
    }
  }

  document.addEventListener('DOMContentLoaded', init);
})();
