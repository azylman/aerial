/**
 * Docsify Mermaid Plugin
 * Theme-aware async renderer with framed cards, expand/fullscreen modal, and error boundaries.
 */
(function () {
  var diagramCount = 0;
  var renderSeq = 0;
  var expandedCard = null;
  var expandedPlaceholder = null;
  var lastTriggerBtn = null;
  var backdropEl = null;
  var modalEventsBound = false;

  function getCurrentTheme() {
    if (typeof window !== 'undefined' && window.AerialTheme && typeof window.AerialTheme.get === 'function') {
      return window.AerialTheme.get();
    }
    if (typeof document !== 'undefined' && document.documentElement) {
      return document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
    }
    return 'dark';
  }

  function initMermaid(theme) {
    if (typeof window === 'undefined' || !window.mermaid) return;
    window.mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'loose',
      theme: theme === 'light' ? 'default' : 'dark',
      fontFamily: '"Geist", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif'
    });
  }

  function ensureBackdrop() {
    if (backdropEl) return backdropEl;
    backdropEl = document.createElement('div');
    backdropEl.className = 'mermaid-backdrop';
    backdropEl.setAttribute('aria-hidden', 'true');
    backdropEl.addEventListener('click', function () {
      closeExpandedCard();
    });
    return backdropEl;
  }

  function setButtonState(btn, isExpanded) {
    if (!btn) return;
    btn.textContent = isExpanded ? 'Close' : 'Expand';
    btn.setAttribute('aria-expanded', isExpanded ? 'true' : 'false');
    btn.setAttribute('aria-label', isExpanded ? 'Close expanded diagram' : 'Expand diagram');
  }

  function closeExpandedCard() {
    if (!expandedCard) return;
    var card = expandedCard;
    var btn = card.querySelector('.mermaid-expand-btn');

    card.classList.remove('is-expanded');
    card.removeAttribute('role');
    card.removeAttribute('aria-modal');
    card.removeAttribute('aria-label');
    setButtonState(btn, false);

    if (expandedPlaceholder && expandedPlaceholder.parentNode) {
      expandedPlaceholder.parentNode.removeChild(expandedPlaceholder);
    }
    expandedPlaceholder = null;

    if (backdropEl && backdropEl.parentNode) {
      backdropEl.parentNode.removeChild(backdropEl);
    }

    document.body.classList.remove('mermaid-modal-open');
    expandedCard = null;

    if (lastTriggerBtn && typeof lastTriggerBtn.focus === 'function') {
      lastTriggerBtn.focus();
    }
    lastTriggerBtn = null;
  }

  function openExpandedCard(card, btn) {
    if (!card) return;
    if (expandedCard && expandedCard !== card) {
      closeExpandedCard();
    }

    var rect = card.getBoundingClientRect();
    var placeholder = document.createElement('div');
    placeholder.className = 'mermaid-card-placeholder';
    placeholder.style.height = Math.max(0, Math.round(rect.height)) + 'px';
    placeholder.setAttribute('aria-hidden', 'true');
    if (card.parentNode) {
      card.parentNode.insertBefore(placeholder, card);
    }

    expandedCard = card;
    expandedPlaceholder = placeholder;
    lastTriggerBtn = btn || card.querySelector('.mermaid-expand-btn');

    var backdrop = ensureBackdrop();
    document.body.appendChild(backdrop);
    document.body.classList.add('mermaid-modal-open');

    card.classList.add('is-expanded');
    card.setAttribute('role', 'dialog');
    card.setAttribute('aria-modal', 'true');
    card.setAttribute('aria-label', 'Expanded Mermaid diagram');
    setButtonState(btn, true);

    if (btn && typeof btn.focus === 'function') {
      btn.focus();
    }
  }

  function getFocusableElements(container) {
    if (!container || typeof container.querySelectorAll !== 'function') return [];
    var nodes = container.querySelectorAll(
      'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])'
    );
    var focusable = [];
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var visible = el.offsetParent !== null ||
        (typeof el.getClientRects === 'function' && el.getClientRects().length > 0);
      if (visible) focusable.push(el);
    }
    return focusable;
  }

  function bindModalEvents() {
    if (modalEventsBound || typeof document === 'undefined') return;
    modalEventsBound = true;

    document.addEventListener('click', function (event) {
      var btn = event.target && event.target.closest ? event.target.closest('.mermaid-expand-btn') : null;
      if (!btn) return;
      var card = btn.closest('.mermaid-card');
      if (!card) return;

      if (card.classList.contains('is-expanded')) {
        closeExpandedCard();
      } else {
        openExpandedCard(card, btn);
      }
    });

    document.addEventListener('keydown', function (event) {
      if (!expandedCard) return;

      if (event.key === 'Escape') {
        event.preventDefault();
        closeExpandedCard();
        return;
      }

      if (event.key === 'Tab') {
        var focusable = getFocusableElements(expandedCard);
        if (focusable.length === 0) {
          event.preventDefault();
          return;
        }
        var first = focusable[0];
        var last = focusable[focusable.length - 1];
        if (focusable.length === 1) {
          event.preventDefault();
          first.focus();
          return;
        }
        var active = document.activeElement;
        if (!expandedCard.contains(active)) {
          event.preventDefault();
          (event.shiftKey ? last : first).focus();
        } else if (event.shiftKey && active === first) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && active === last) {
          event.preventDefault();
          first.focus();
        }
      }
    });
  }

  function renderAllDiagrams() {
    if (typeof window === 'undefined' || !window.mermaid || typeof document === 'undefined') return;

    var diagrams = document.querySelectorAll('.mermaid-diagram');
    diagrams.forEach(function (el, index) {
      var encoded = el.getAttribute('data-mermaid-code') || '';
      var rawCode = '';
      try {
        rawCode = decodeURIComponent(encoded);
      } catch (_) {
        rawCode = '';
      }
      if (!rawCode) return;

      var token = String(++renderSeq);
      el.setAttribute('data-render-token', token);
      var svgId = 'mermaid-svg-' + token + '-' + index;

      try {
        window.mermaid.render(svgId, rawCode)
          .then(function (result) {
            if (el.getAttribute('data-render-token') !== token) return;
            el.innerHTML = result.svg;
            var svg = el.querySelector('svg');
            if (svg) {
              svg.style.maxWidth = '100%';
              svg.style.height = 'auto';
              svg.style.display = 'block';
              svg.style.margin = '0 auto';
            }
          })
          .catch(function (error) {
            if (el.getAttribute('data-render-token') !== token) return;
            renderMermaidError(el, rawCode, error);
          });
      } catch (err) {
        if (el.getAttribute('data-render-token') !== token) return;
        renderMermaidError(el, rawCode, err);
      }
    });
  }

  initMermaid(getCurrentTheme());

  if (typeof window !== 'undefined' && window.AerialTheme && typeof window.AerialTheme.subscribe === 'function') {
    window.AerialTheme.subscribe(function (theme) {
      initMermaid(theme);
      renderAllDiagrams();
    });
  }

  // Custom Markdown Code Renderer for Mermaid
  window.$docsify = window.$docsify || {};
  window.$docsify.markdown = window.$docsify.markdown || {};
  var originalRenderer = window.$docsify.markdown.renderer || {};

  window.$docsify.markdown.renderer = Object.assign({}, originalRenderer, {
    code: function (code, lang) {
      if (lang === 'mermaid') {
        var id = 'mermaid-diagram-' + (++diagramCount);
        return (
          '<div class="mermaid-card">' +
          '  <div class="mermaid-card-head">' +
          '    <span class="mermaid-card-label">mermaid</span>' +
          '    <button type="button" class="mermaid-expand-btn" aria-expanded="false" aria-label="Expand diagram">Expand</button>' +
          '  </div>' +
          '  <div class="mermaid-diagram" id="' + id + '" data-mermaid-code="' + encodeURIComponent(code) + '">' +
          '    <div class="mermaid-loading">Rendering diagram...</div>' +
          '  </div>' +
          '</div>'
        );
      }
      return (originalRenderer.code || this.origin.code).apply(this, arguments);
    }
  });

  // Docsify Lifecycle Hooks
  window.$docsify.plugins = [].concat(function (hook) {
    hook.mounted(function () {
      bindModalEvents();
    });

    hook.doneEach(function () {
      closeExpandedCard();
      bindModalEvents();
      initMermaid(getCurrentTheme());
      renderAllDiagrams();
    });
  }, window.$docsify.plugins || []);

  function renderMermaidError(container, rawCode, error) {
    console.warn('[Docs] Mermaid Syntax Error:', error);
    var errorMsg = (error && error.message) ? error.message : 'Invalid Mermaid syntax';
    container.innerHTML =
      '<div class="mermaid-error-card">' +
      '  <div class="error-header">' +
      '    <span class="error-icon" aria-hidden="true">!</span>' +
      '    <span class="error-title">Diagram render failure</span>' +
      '  </div>' +
      '  <div class="error-msg">' + escapeHtml(errorMsg) + '</div>' +
      '  <details class="error-raw">' +
      '    <summary>View Mermaid Source</summary>' +
      '    <pre><code>' + escapeHtml(rawCode) + '</code></pre>' +
      '  </details>' +
      '</div>';
  }

  function escapeHtml(str) {
    return String(str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#039;');
  }
})();
