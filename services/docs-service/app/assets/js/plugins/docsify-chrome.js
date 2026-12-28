/**
 * Docsify Proposal B Chrome Plugin
 *
 * Renders the elevated sheet header bar (.aerial-sheet-bar) above .markdown-section with a
 * breadcrumb ("Aerial Docs / <current H1>") and inline section jump pills built from h2[id]
 * headings, tracks active sections on scroll, wires Cmd/Ctrl+K search focus, and provides the
 * .aerial-sheet-actions slot for the theme toggle button.
 */
(function () {
  'use strict';

  var activeObserver = null;
  var activeScrollCleanup = null;
  var activeResizeObserver = null;
  var activeVm = null;
  var globalListenersBound = false;
  var SHEET_SCROLL_GAP_PX = 18;

  function prefersReducedMotion() {
    try {
      return typeof window.matchMedia === 'function' &&
        window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    } catch (_) {
      return false;
    }
  }

  function isMobileViewport() {
    try {
      return typeof window.matchMedia === 'function'
        ? window.matchMedia('(max-width: 1024px)').matches
        : window.innerWidth <= 1024;
    } catch (_) {
      return false;
    }
  }

  function updateSheetBarHeight(sheetBar, vm) {
    if (!sheetBar) return 0;
    var height = Math.ceil(sheetBar.getBoundingClientRect().height || 0);
    if (height > 0) {
      document.documentElement.style.setProperty('--aerial-sheet-bar-h', height + 'px');
    }
    var topMargin = (!isMobileViewport() && height > 0) ? (height + SHEET_SCROLL_GAP_PX) : 0;
    window.$docsify = window.$docsify || {};
    window.$docsify.topMargin = topMargin;
    var targetVm = vm || activeVm;
    if (targetVm && targetVm.config) {
      targetVm.config.topMargin = topMargin;
    }
    return topMargin;
  }

  function ensureSidebarBackdrop() {
    var existing = document.querySelector('.aerial-sidebar-backdrop');
    if (existing) return existing;

    var main = document.querySelector('main');
    if (!main) return null;

    var backdrop = document.createElement('button');
    backdrop.type = 'button';
    backdrop.className = 'aerial-sidebar-backdrop';
    backdrop.setAttribute('aria-label', 'Close navigation menu');
    backdrop.addEventListener('click', function () {
      document.body.classList.remove('close');
    });
    main.appendChild(backdrop);
    return backdrop;
  }

  function ensureSearchShortcutHint() {
    var inputWrap = document.querySelector('.sidebar .search .input-wrap');
    if (!inputWrap || inputWrap.querySelector('.aerial-search-kbd')) return;

    var isMac = false;
    try {
      var platform = (navigator.userAgentData && navigator.userAgentData.platform) ||
        navigator.platform || '';
      isMac = /mac|iphone|ipad|ipod/i.test(platform);
    } catch (_) {
      isMac = false;
    }

    var hint = document.createElement('kbd');
    hint.className = 'aerial-search-kbd';
    hint.setAttribute('aria-hidden', 'true');
    hint.textContent = isMac ? '\u2318K' : 'Ctrl K';
    inputWrap.appendChild(hint);
  }

  function ensureSheetBar() {
    var content = document.querySelector('.content');
    if (!content) return null;

    var sheetBar = content.querySelector(':scope > .aerial-sheet-bar');
    if (!sheetBar) {
      sheetBar = document.createElement('header');
      sheetBar.className = 'aerial-sheet-bar';
      sheetBar.setAttribute('aria-label', 'Page navigation');

      var topRow = document.createElement('div');
      topRow.className = 'aerial-sheet-bar-top';

      var breadcrumb = document.createElement('nav');
      breadcrumb.className = 'aerial-breadcrumb';
      breadcrumb.setAttribute('aria-label', 'Breadcrumb');

      var rootLink = document.createElement('a');
      rootLink.className = 'aerial-breadcrumb-root';
      rootLink.href = '#/';
      rootLink.textContent = 'Aerial Docs';

      var sep = document.createElement('span');
      sep.className = 'aerial-breadcrumb-sep';
      sep.setAttribute('aria-hidden', 'true');
      sep.textContent = '/';

      var current = document.createElement('span');
      current.className = 'aerial-breadcrumb-current';
      current.textContent = 'Home';

      breadcrumb.appendChild(rootLink);
      breadcrumb.appendChild(sep);
      breadcrumb.appendChild(current);

      var actions = document.createElement('div');
      actions.className = 'aerial-sheet-actions';

      topRow.appendChild(breadcrumb);
      topRow.appendChild(actions);

      var pills = document.createElement('nav');
      pills.className = 'aerial-jump-pills';
      pills.setAttribute('aria-label', 'On this page');

      sheetBar.appendChild(topRow);
      sheetBar.appendChild(pills);

      var article = content.querySelector(':scope > .markdown-section');
      if (article) {
        content.insertBefore(sheetBar, article);
      } else {
        content.insertBefore(sheetBar, content.firstChild);
      }
    }

    // Re-home the theme toggle if docsify-theme.js mounted before chrome created the slot.
    var actionsSlot = sheetBar.querySelector('.aerial-sheet-actions');
    var existingToggle = document.querySelector('.aerial-theme-toggle');
    if (actionsSlot && existingToggle && !actionsSlot.contains(existingToggle)) {
      existingToggle.classList.remove('aerial-theme-toggle--fixed');
      actionsSlot.appendChild(existingToggle);
    }

    return sheetBar;
  }

  function cleanupObservers() {
    if (activeObserver) {
      activeObserver.disconnect();
      activeObserver = null;
    }
    if (activeScrollCleanup) {
      activeScrollCleanup();
      activeScrollCleanup = null;
    }
  }

  function setActivePill(pillsContainer, targetId) {
    if (!pillsContainer) return;
    var buttons = pillsContainer.querySelectorAll('.aerial-jump-pill');
    for (var i = 0; i < buttons.length; i++) {
      var btn = buttons[i];
      var isMatch = btn.getAttribute('data-target-id') === targetId;
      btn.classList.toggle('is-active', isMatch);
      if (isMatch) {
        btn.setAttribute('aria-current', 'true');
      } else {
        btn.removeAttribute('aria-current');
      }
    }
  }

  function getHeadingText(heading) {
    if (!heading) return '';
    return heading.textContent.replace(/\s+/g, ' ').trim();
  }

  function updateSheetChrome(vm) {
    cleanupObservers();
    if (vm) activeVm = vm;

    var sheetBar = ensureSheetBar();
    ensureSidebarBackdrop();
    ensureSearchShortcutHint();
    if (!sheetBar) return;

    var prevTopMargin = (window.$docsify && typeof window.$docsify.topMargin === 'number')
      ? window.$docsify.topMargin
      : 0;

    var article = document.querySelector('.content > .markdown-section');
    var currentEl = sheetBar.querySelector('.aerial-breadcrumb-current');
    var pillsContainer = sheetBar.querySelector('.aerial-jump-pills');

    if (currentEl) {
      var h1 = article ? article.querySelector('h1') : null;
      var pageTitle = getHeadingText(h1) || document.title || 'Overview';
      currentEl.textContent = pageTitle;
    }

    if (!pillsContainer) return;
    pillsContainer.textContent = '';

    var headings = article ? Array.prototype.slice.call(article.querySelectorAll('h2[id]')) : [];
    var pillById = {};

    headings.forEach(function (h2) {
      var id = h2.id;
      var label = getHeadingText(h2);
      if (!id || !label) return;

      var pill = document.createElement('button');
      pill.type = 'button';
      pill.className = 'aerial-jump-pill';
      pill.setAttribute('data-target-id', id);
      pill.textContent = label;

      pill.addEventListener('click', function () {
        var target = document.getElementById(id);
        if (!target) return;
        updateSheetBarHeight(sheetBar, vm);
        setActivePill(pillsContainer, id);
        target.scrollIntoView({
          behavior: prefersReducedMotion() ? 'auto' : 'smooth',
          block: 'start'
        });
      });

      pillsContainer.appendChild(pill);
      pillById[id] = pill;
    });

    var nextTopMargin = updateSheetBarHeight(sheetBar, vm);

    // Docsify calls $resetEvents() (which reads topMargin to scroll to ?id=) before hook.doneEach,
    // so if rebuilding jump pills changed the sticky bar height, re-run it with the updated margin.
    if (!isMobileViewport() && prevTopMargin !== nextTopMargin &&
        vm && vm.route && vm.route.query && vm.route.query.id &&
        typeof vm.$resetEvents === 'function') {
      vm.$resetEvents();
    }

    if (typeof window.ResizeObserver === 'function' && !activeResizeObserver) {
      activeResizeObserver = new window.ResizeObserver(function () {
        updateSheetBarHeight(sheetBar, activeVm);
      });
      activeResizeObserver.observe(sheetBar);
    }

    if (headings.length === 0) return;

    setActivePill(pillsContainer, headings[0].id);

    var visibleIds = {};

    function pickActiveFromVisible() {
      for (var i = 0; i < headings.length; i++) {
        if (visibleIds[headings[i].id]) {
          setActivePill(pillsContainer, headings[i].id);
          return;
        }
      }
      // Fallback: pick the last heading that has scrolled above the trigger line.
      var barHeight = sheetBar.getBoundingClientRect().height || 0;
      var triggerY = (isMobileViewport() ? 24 : barHeight + 36);
      var currentId = headings[0].id;
      for (var j = 0; j < headings.length; j++) {
        if (headings[j].getBoundingClientRect().top <= triggerY) {
          currentId = headings[j].id;
        } else {
          break;
        }
      }
      setActivePill(pillsContainer, currentId);
    }

    if (typeof window.IntersectionObserver === 'function') {
      activeObserver = new window.IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          var id = entry.target.id;
          if (!pillById[id]) return;
          if (entry.isIntersecting) {
            visibleIds[id] = true;
          } else {
            delete visibleIds[id];
          }
        });
        pickActiveFromVisible();
      }, {
        rootMargin: '-14% 0px -68% 0px',
        threshold: [0, 1]
      });

      headings.forEach(function (h2) {
        if (pillById[h2.id]) activeObserver.observe(h2);
      });
    }

    var onScroll = function () {
      var docEl = document.documentElement;
      var atBottom = (window.innerHeight + window.scrollY) >= (docEl.scrollHeight - 24);
      if (atBottom) {
        setActivePill(pillsContainer, headings[headings.length - 1].id);
        return;
      }
      if (!activeObserver) {
        pickActiveFromVisible();
      }
    };

    window.addEventListener('scroll', onScroll, { passive: true });
    activeScrollCleanup = function () {
      window.removeEventListener('scroll', onScroll);
    };
  }

  function bindGlobalShortcuts() {
    if (globalListenersBound) return;
    globalListenersBound = true;

    document.addEventListener('keydown', function (event) {
      var key = event.key ? event.key.toLowerCase() : '';

      if ((event.metaKey || event.ctrlKey) && !event.altKey && key === 'k') {
        var searchInput = document.querySelector('.sidebar .search input');
        if (!searchInput) return;

        event.preventDefault();

        // Docsify's mobile CSS uses `body.close` to indicate the drawer is open.
        if (isMobileViewport()) {
          document.body.classList.add('close');
        } else {
          document.body.classList.remove('close');
        }

        searchInput.focus();
        if (typeof searchInput.select === 'function') {
          searchInput.select();
        }
        return;
      }

      if (key === 'escape') {
        var active = document.activeElement;
        if (active && active.matches && active.matches('.sidebar .search input')) {
          active.blur();
        }
      }
    });

    // Close the slide-over drawer when a navigation link is selected on mobile.
    document.addEventListener('click', function (event) {
      if (!isMobileViewport()) return;
      var link = event.target && event.target.closest ? event.target.closest('.sidebar-nav a') : null;
      if (link) {
        document.body.classList.remove('close');
      }
    });

    window.addEventListener('resize', function () {
      var sheetBar = document.querySelector('.content > .aerial-sheet-bar');
      updateSheetBarHeight(sheetBar, activeVm);
    }, { passive: true });
  }

  window.$docsify = window.$docsify || {};
  window.$docsify.plugins = [].concat(function (hook, vm) {
    hook.mounted(function () {
      activeVm = vm;
      bindGlobalShortcuts();
      var sheetBar = ensureSheetBar();
      ensureSidebarBackdrop();
      ensureSearchShortcutHint();
      updateSheetBarHeight(sheetBar, vm);
    });

    hook.doneEach(function () {
      updateSheetChrome(vm);
    });
  }, window.$docsify.plugins || []);
})();
