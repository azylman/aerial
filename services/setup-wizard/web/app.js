(function () {
  'use strict';

  var state = {
    configuredKeys: {},
    engines: [],
    inviteURL: '',
    assistantName: 'Aerial',
    bskyAccounts: [{ alias: 'main', handle: '', appPassword: '', requireApproval: true, watchEvents: true, channelId: '' }],
    xAccounts: [{ alias: 'main', scopePreset: 'read_write', watchEvents: true, channelId: '' }],
  };

  var SCOPE_PRESETS = {
    read_write: ['tweet.read', 'tweet.write', 'users.read', 'offline.access'],
    read_only: ['tweet.read', 'users.read', 'offline.access'],
    full: ['tweet.read', 'tweet.write', 'users.read', 'dm.read', 'dm.write', 'offline.access'],
  };

  function $(id) {
    return document.getElementById(id);
  }

  function apiURL(path) {
    var base = window.location.pathname.endsWith('/') ? window.location.pathname : window.location.pathname + '/';
    return base + path.replace(/^\//, '');
  }

  async function apiFetch(path, options) {
    var opts = options || {};
    var method = (opts.method || 'GET').toUpperCase();
    var headers = Object.assign({}, opts.headers || {});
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
    var data = {};
    try {
      data = await resp.json();
    } catch (_) {
      data = {};
    }
    if (!resp.ok) {
      throw new Error(data.error || ('Request failed (' + resp.status + ')'));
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

  function updateThemeColorMeta(theme) {
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', theme === 'light' ? '#f8fafc' : '#181825');
    }
    var btn = $('theme-toggle');
    if (btn) {
      btn.textContent = theme === 'light' ? 'Dark mode' : 'Light mode';
    }
  }

  function initTheme() {
    if (window.AerialTheme) {
      var current = window.AerialTheme.get ? window.AerialTheme.get() : 'dark';
      updateThemeColorMeta(current);
      if (window.AerialTheme.subscribe) {
        window.AerialTheme.subscribe(updateThemeColorMeta);
      }
      var toggle = $('theme-toggle');
      if (toggle) {
        toggle.addEventListener('click', function () {
          if (window.AerialTheme.toggle) {
            window.AerialTheme.toggle();
          }
        });
      }
    }
  }

  function initTabs() {
    var buttons = document.querySelectorAll('.tab-btn');
    buttons.forEach(function (btn) {
      btn.addEventListener('click', function () {
        var target = btn.getAttribute('data-tab');
        buttons.forEach(function (b) {
          var active = b === btn;
          b.classList.toggle('active', active);
          b.setAttribute('aria-selected', active ? 'true' : 'false');
        });
        document.querySelectorAll('.panel').forEach(function (p) {
          p.classList.toggle('active', p.id === 'tab-' + target);
        });
        if (target === 'finish') {
          renderStarterPrompt();
        }
      });
    });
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

  function updateConfiguredBadges() {
    Object.keys(state.configuredKeys || {}).forEach(function (key) {
      var badge = $('badge-' + key);
      if (badge) {
        badge.classList.toggle('hidden', !state.configuredKeys[key]);
        if (state.configuredKeys[key]) {
          badge.classList.add('badge-ok');
        }
      }
    });
  }

  async function loadStatus() {
    try {
      var data = await apiFetch('api/status');
      var modeBadge = $('mode-badge');
      if (modeBadge) {
        modeBadge.textContent = data.mode === 'day2' ? 'Day-2 Mode' : 'First-Boot Mode';
      }
      var clusterBadge = $('cluster-badge');
      if (clusterBadge && data.cluster && Array.isArray(data.cluster.components)) {
        var ready = data.cluster.components.filter(function (c) { return c.ready; }).length;
        var total = data.cluster.components.length;
        clusterBadge.textContent = 'Ready: ' + ready + '/' + total;
        clusterBadge.classList.toggle('badge-ok', !!data.cluster.all_ready);
      }
      if (data.configured_keys) {
        state.configuredKeys = data.configured_keys;
        updateConfiguredBadges();
        updateEngineConfiguredBadges();
      }
    } catch (_) {
      var mb = $('mode-badge');
      if (mb) mb.textContent = 'Status unavailable';
    }
  }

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
    if (!token) {
      showStatus('discord-verify-status', 'Enter a Discord bot token first.', true);
      return;
    }
    try {
      var res = await apiFetch('api/discord/verify', {
        method: 'POST',
        body: { bot_token: token },
      });
      var badge = $('discord-verified-badge');
      if (badge) {
        badge.textContent = 'Verified @' + (res.username || 'bot');
        badge.classList.remove('hidden');
      }
      setInviteURL(res.invite_url || '');
      var nameInput = $('assistant-name');
      if (nameInput && res.suggested_name) {
        nameInput.value = res.suggested_name;
        state.assistantName = res.suggested_name;
        renderStarterPrompt();
      }
      showStatus('discord-verify-status', 'Verified Discord bot @' + (res.username || 'bot') + '.', false);
    } catch (err) {
      var b = $('discord-verified-badge');
      if (b) b.classList.add('hidden');
      setInviteURL('');
      showStatus('discord-verify-status', err.message, true);
    }
  }

  async function saveIdentity() {
    var name = ($('assistant-name').value || '').trim() || 'Aerial';
    state.assistantName = name;
    renderStarterPrompt();
    try {
      var res = await apiFetch('api/identity', {
        method: 'POST',
        body: Object.assign({ assistant_name: name }, getPRParams()),
      });
      var msg = res.pr && res.pr.html_url
        ? 'Opened identity PR: ' + res.pr.html_url
        : 'Rendered rules/common/01-identity.md for ' + name + ', but no config PR was opened (missing GitHub App or repo parameters).';
      showStatus('identity-status', msg, !!res.pr_skipped);
    } catch (err) {
      showStatus('identity-status', err.message, true);
    }
  }

  async function startGitHubManifest() {
    try {
      var callbackURL = new URL(apiURL('api/github/callback'), window.location.origin).toString();
      var manifest = await apiFetch('api/github/manifest', {
        method: 'POST',
        body: {
          name: (state.assistantName || 'Aerial') + ' Cluster App',
          url: window.location.origin,
          redirect_url: callbackURL,
          setup_url: window.location.href,
          public: false,
        },
      });
      var form = document.createElement('form');
      form.method = 'POST';
      form.action = 'https://github.com/settings/apps/new';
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

  async function bootstrapCluster() {
    var token = ($('discord-token').value || '').trim();
    var repoURL = ($('config-repo-url').value || '').trim();
    var name = ($('assistant-name').value || '').trim() || 'Aerial';
    state.assistantName = name;
    renderStarterPrompt();
    try {
      var body = Object.assign({
        discord_bot_token: token,
        assistant_name: name,
        config_repo_url: repoURL,
        system_channel_id: ($('system-channel-id').value || '').trim(),
        timezone: ($('cluster-timezone').value || '').trim(),
        provision_cluster_heartbeat: $('provision-cluster-hb').checked,
      }, getPRParams());
      var res = await apiFetch('api/bootstrap', { method: 'POST', body: body });
      var details = ['Cluster bootstrapped.'];
      var needsAttention = !!res.pr_skipped || !!res.overrides_warning;
      if (res.cluster_heartbeat_status) {
        details.push('Cluster telemetry heartbeat: ' + res.cluster_heartbeat_status + '.');
      }
      if (res.identity_pr && res.identity_pr.html_url) {
        if (res.overrides_pr_included) {
          details.push('Bootstrap config PR (merge required before core git-sync can pull aerial-config): ' + res.identity_pr.html_url);
          needsAttention = true;
        } else {
          details.push('Identity PR: ' + res.identity_pr.html_url);
        }
      } else if (res.pr_skipped) {
        details.push('Warning: no config PR was opened (missing GitHub App or repo parameters).');
      }
      if (res.overrides_warning) {
        details.push('Warning: ' + res.overrides_warning);
      }
      showStatus('bootstrap-status', details.join(' '), needsAttention);
      loadStatus();
    } catch (err) {
      showStatus('bootstrap-status', err.message, true);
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

  async function loadEngines() {
    try {
      var data = await apiFetch('api/engines');
      state.engines = data.engines || [];
    } catch (_) {
      state.engines = [
        { id: 'agy', display_name: 'Antigravity (Gemini)', secret_keys: ['GEMINI_HARNESS_API_KEY', 'ANTIGRAVITY_OAUTH_TOKEN'], default_model: 'gemini-2.5-pro' },
        { id: 'claude', display_name: 'Claude Code', secret_keys: ['CLAUDE_CODE_OAUTH_TOKEN'], default_model: 'claude-sonnet-4-6' },
        { id: 'codex', display_name: 'OpenAI Codex', secret_keys: ['CODEX_AUTH_JSON'], default_model: 'gpt-5.4' },
        { id: 'muse', display_name: 'Muse', secret_keys: ['MUSE_AUTH_JSON'], default_model: 'gemini-2.5-pro' },
      ];
    }
    var select = $('engine-select');
    if (!select) return;
    select.innerHTML = '';
    state.engines.forEach(function (eng) {
      var opt = document.createElement('option');
      opt.value = eng.id;
      opt.textContent = eng.display_name + ' (' + eng.id + ')';
      select.appendChild(opt);
    });
    select.addEventListener('change', renderEngineSecrets);
    renderEngineSecrets();
  }

  function currentEngineSpec() {
    var id = $('engine-select') ? $('engine-select').value : '';
    return state.engines.find(function (e) { return e.id === id; }) || state.engines[0] || null;
  }

  function renderEngineSecrets() {
    var spec = currentEngineSpec();
    var container = $('engine-secrets-container');
    if (!spec || !container) return;
    if ($('engine-model')) {
      $('engine-model').value = spec.default_model || '';
    }
    container.innerHTML = '';
    (spec.secret_keys || []).forEach(function (key) {
      var wrap = document.createElement('div');
      wrap.className = 'field';
      var row = document.createElement('div');
      row.className = 'field-label-row';
      var lbl = document.createElement('label');
      lbl.htmlFor = 'eng-secret-' + key;
      lbl.textContent = key + ' (write-only)';
      row.appendChild(lbl);
      if (state.configuredKeys && state.configuredKeys[key]) {
        var b = document.createElement('span');
        b.className = 'badge badge-ok';
        b.textContent = 'Configured';
        row.appendChild(b);
      }
      var input = document.createElement('input');
      input.id = 'eng-secret-' + key;
      input.type = 'password';
      input.autocomplete = 'off';
      input.dataset.secretKey = key;
      input.placeholder = 'Enter ' + key;
      wrap.appendChild(row);
      wrap.appendChild(input);
      container.appendChild(wrap);
    });
  }

  function updateEngineConfiguredBadges() {
    var container = $('engine-secrets-container');
    if (!container) return;
    container.querySelectorAll('input[data-secret-key]').forEach(function (inp) {
      var key = inp.dataset.secretKey;
      var row = inp.previousElementSibling;
      if (!row) return;
      var existing = row.querySelector('.badge-ok');
      var configured = !!(state.configuredKeys && state.configuredKeys[key]);
      if (configured && !existing) {
        var b = document.createElement('span');
        b.className = 'badge badge-ok';
        b.textContent = 'Configured';
        row.appendChild(b);
      } else if (!configured && existing) {
        existing.remove();
      }
    });
  }

  async function saveEngine() {
    var spec = currentEngineSpec();
    if (!spec) return;
    var secrets = {};
    document.querySelectorAll('#engine-secrets-container input[data-secret-key]').forEach(function (inp) {
      var val = (inp.value || '').trim();
      if (val) secrets[inp.dataset.secretKey] = val;
    });
    try {
      var res = await apiFetch('api/engines/auth', {
        method: 'POST',
        body: Object.assign({
          engine: spec.id,
          model: ($('engine-model').value || '').trim(),
          set_default: $('engine-set-default').checked,
          secrets: secrets,
        }, getPRParams()),
      });
      var msg = 'Saved credentials for ' + res.engine + '.';
      if (res.pr && res.pr.html_url) {
        msg += ' PR: ' + res.pr.html_url;
      } else if (res.pr_skipped) {
        msg += ' Warning: no config PR was opened (missing GitHub App or repo parameters).';
      }
      showStatus('engine-status', msg, !!res.pr_skipped);
      loadStatus();
    } catch (err) {
      showStatus('engine-status', err.message, true);
    }
  }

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
    } catch (err) {
      showStatus('google-status', err.message, true);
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
    } catch (err) {
      showStatus('ha-status', err.message, true);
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
    } catch (err) {
      showStatus('cf-status', err.message, true);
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
        (state.bskyAccounts.length > 1 ? '<button type="button" class="btn btn-sm" data-remove-bsky="' + idx + '">Remove</button>' : '') +
        '</div>' +
        '<div class="grid-2">' +
        '<div class="field"><label>Alias</label><input type="text" data-bsky-field="alias" data-idx="' + idx + '" value="' + escapeAttr(acct.alias) + '" placeholder="main" /></div>' +
        '<div class="field"><label>Handle</label><input type="text" data-bsky-field="handle" data-idx="' + idx + '" value="' + escapeAttr(acct.handle) + '" placeholder="user.bsky.social" /></div>' +
        '<div class="field"><label>App Password (write-only)</label><input type="password" autocomplete="off" data-bsky-field="appPassword" data-idx="' + idx + '" value="' + escapeAttr(acct.appPassword) + '" placeholder="xxxx-xxxx-xxxx-xxxx" /></div>' +
        '<div class="field"><label>Discord Alert Channel ID</label><input type="text" data-bsky-field="channelId" data-idx="' + idx + '" value="' + escapeAttr(acct.channelId) + '" placeholder="123456789012345678" /></div>' +
        '</div>' +
        '<label class="checkbox-row"><input type="checkbox" data-bsky-check="requireApproval" data-idx="' + idx + '"' + (acct.requireApproval ? ' checked' : '') + ' /><span>Require approval on writes</span></label>' +
        '<label class="checkbox-row"><input type="checkbox" data-bsky-check="watchEvents" data-idx="' + idx + '"' + (acct.watchEvents ? ' checked' : '') + ' /><span>Watch replies, mentions &amp; DMs</span></label>';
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
    } catch (err) {
      showStatus('bsky-status', err.message, true);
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
      var alias = (acct.alias || 'main').trim() || 'main';
      var connectURL = buildXConnectURL(alias);
      var row = document.createElement('div');
      row.className = 'account-row';
      row.innerHTML =
        '<div class="account-row-header"><strong>Account @' + escapeHTML(alias) + '</strong>' +
        '<div class="btn-row" style="margin:0;">' +
        (oauthBase
          ? '<a class="btn btn-sm" href="' + escapeAttr(connectURL) + '" target="_blank" rel="noopener noreferrer">Connect @' + escapeHTML(alias) + '</a>'
          : '<span class="badge badge-warn">Set HTTPS OAuth URL first</span>') +
        (state.xAccounts.length > 1 ? '<button type="button" class="btn btn-sm" data-remove-x="' + idx + '">Remove</button>' : '') +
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
        '<label class="checkbox-row"><input type="checkbox" data-x-check="watchEvents" data-idx="' + idx + '"' + (acct.watchEvents ? ' checked' : '') + ' /><span>Watch replies, mentions &amp; DMs</span></label>';
      container.appendChild(row);
    });
    container.querySelectorAll('[data-x-field]').forEach(function (el) {
      var evt = el.tagName === 'SELECT' ? 'change' : 'input';
      el.addEventListener(evt, function () {
        state.xAccounts[parseInt(el.dataset.idx, 10)][el.dataset.xField] = el.value;
        if (el.dataset.xField === 'alias') {
          var row = el.closest('.account-row');
          var link = row && row.querySelector('a.btn');
          var title = row && row.querySelector('.account-row-header strong');
          var a = (el.value || 'main').trim() || 'main';
          if (link) {
            link.href = buildXConnectURL(a);
            link.textContent = 'Connect @' + a;
          }
          if (title) title.textContent = 'Account @' + a;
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
      return;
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
    } catch (err) {
      showStatus('x-status', err.message, true);
    }
  }

  function buildStarterPrompt() {
    var name = (state.assistantName || 'Aerial').trim() || 'Aerial';
    return 'Hey ' + name + '! I just finished setting you up. Walk me through what you can help with, ask me a few quick questions to personalize your personality, suggest 2\u20133 easy daily routines to set up right now, and see what extra apps or tools we should connect.';
  }

  function renderStarterPrompt() {
    var box = $('starter-prompt');
    if (box) {
      box.textContent = buildStarterPrompt();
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

  function escapeHTML(str) {
    return String(str || '').replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function escapeAttr(str) {
    return escapeHTML(str);
  }

  function init() {
    initTheme();
    initTabs();

    var cbInput = $('x-callback-base-url');
    if (cbInput) {
      if (window.location.protocol === 'https:') {
        cbInput.value = window.location.origin;
      }
      cbInput.addEventListener('input', updateXCallbackDisplay);
    }
    updateXCallbackDisplay();

    $('btn-verify-discord').addEventListener('click', verifyDiscordToken);
    $('discord-token').addEventListener('blur', function () {
      if (($('discord-token').value || '').trim()) verifyDiscordToken();
    });
    $('discord-token').addEventListener('paste', function () {
      setTimeout(function () {
        if (($('discord-token').value || '').trim()) verifyDiscordToken();
      }, 0);
    });
    $('assistant-name').addEventListener('input', function () {
      state.assistantName = ($('assistant-name').value || '').trim() || 'Aerial';
      renderStarterPrompt();
    });
    $('btn-save-identity').addEventListener('click', saveIdentity);
    $('btn-github-manifest').addEventListener('click', startGitHubManifest);
    $('btn-bootstrap').addEventListener('click', bootstrapCluster);
    if ($('btn-provision-cluster-hb')) {
      $('btn-provision-cluster-hb').addEventListener('click', provisionClusterHeartbeat);
    }
    $('btn-save-engine').addEventListener('click', saveEngine);
    $('btn-save-google').addEventListener('click', saveGoogle);
    $('btn-save-ha').addEventListener('click', saveHA);
    $('btn-save-cf').addEventListener('click', saveCF);
    $('btn-add-bsky').addEventListener('click', function () {
      state.bskyAccounts.push({ alias: '', handle: '', appPassword: '', requireApproval: true, watchEvents: true, channelId: '' });
      renderBskyAccounts();
    });
    $('btn-save-bsky').addEventListener('click', saveBsky);
    $('btn-add-x').addEventListener('click', function () {
      state.xAccounts.push({ alias: '', scopePreset: 'read_write', watchEvents: true, channelId: '' });
      renderXAccounts();
    });
    $('btn-save-x').addEventListener('click', saveX);
    $('btn-copy-x-cb').addEventListener('click', function () {
      copyText($('x-callback-url').textContent, $('btn-copy-x-cb'), 'Copy');
    });
    $('btn-copy-prompt').addEventListener('click', function () {
      copyText(buildStarterPrompt(), $('btn-copy-prompt'), 'Copy Prompt');
    });

    renderBskyAccounts();
    renderXAccounts();
    renderStarterPrompt();
    loadEngines();
    loadStatus();
  }

  document.addEventListener('DOMContentLoaded', init);
})();
