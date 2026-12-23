---
name: frontend-design
description: >-
  TRIGGER — read FIRST when building, implementing, refactoring, migrating,
  styling, optimizing, or verifying any web frontend, React or Vite application,
  TypeScript UI, console, operations feed, management UI, real-time operations
  or live telemetry dashboard, SSE/WebSocket streaming UI, legacy imperative
  DOM/OOP JavaScript UI rewrite, media/HUD control panel, kiosk display,
  analytics workbench, or interactive web UI or live React/SVG dashboard — load
  this skill before writing code even if you have already started exploring the
  workspace.
---

# React-First Frontend Design, Preview Server & Visual Verification

## 1. Mandatory Engineering Standards

Default stack: **Vite + React 19 + strict TypeScript + Zustand v5 + Vitest** with `babel-plugin-react-compiler`. Go-embedded UIs are **not** exempt—build to `dist/` and embed via `go:embed` (matching `services/console/ui/`). Never introduce imperative DOM templates for new features. See [references/typescript-vite.md](references/typescript-vite.md) for code patterns.

### 1.1 Build, Strict TypeScript & Resilient Boundary Parsing
- **React Compiler & Build**: Configure `babel-plugin-react-compiler` in `vite.config.ts` (`plugins: [react(), babel({ presets: [reactCompilerPreset()] })]` with `@vitejs/plugin-react` v6 + `@rolldown/plugin-babel`, or `plugins: [react({ babel: { plugins: ['babel-plugin-react-compiler'] } })]`) and verify `npx tsc --noEmit && npm run build` passes.
- **Strict `tsconfig.json`**: Enable `strict: true`, `noUncheckedIndexedAccess: true`, `exactOptionalPropertyTypes: true`, `verbatimModuleSyntax: true`, and `moduleResolution: "bundler"`.
- **Postel's Law Boundary Parsing**: Ban `any`, `@ts-ignore`, and blind assertions (`res.json() as T`, `JSON.parse(...) as T`) at HTTP/SSE/WebSocket/storage/URL boundaries. Narrow `unknown` with runtime guards or Zod:
  - Reject broken top-level envelopes so API failures trigger error + Retry; inside valid arrays, drop only items missing core render fields.
  - Accept `string | number` IDs (normalize via `String(v)`), tolerate extra keys and `null`/omitted optional metadata (`location`, `caption`, `taken_at`, `label`, `description`), and omit absent optional properties under `exactOptionalPropertyTypes`.
  - Apply safe per-field defaults on user-config lists. Fall back to the raw string on non-ISO/unparseable display timestamps; pre-parse timestamps, pre-compute lowercase search haystacks, and hoist `Intl.*Format` instances to module scope.
- **Zero Client Secrets**: Never put API keys, tokens, or secrets in `VITE_*` vars; proxy authenticated calls through same-origin `/api/...`.

### 1.2 Interaction-Gated Code Splitting & Async States
- **Interaction-Gated Code Splitting**: Wrap **both** secondary routes/pager panes **and** modals/editors/drawers in `React.lazy(() => import(...))` + `<Suspense>` (`>= 2` `.js` chunks in `dist/assets/`). Gate mounting strictly on user activation (`isActive || hasVisited` for secondary panes; `isOpen` for overlays). **Never** render a `React.lazy` pane unconditionally while offscreen, **never** preload or idle-warm lazy chunks on mount or via `requestIdleCallback`/`setTimeout` after `load` (cold boot must fetch only the entry JS bundle and zero secondary-route data), and never statically import runtime values from lazy targets into the entry bundle (use `import type` or shared `.ts` helpers). Use `<Suspense fallback={null}>` (or a minimal fixed-size placeholder) inside a `contain: layout style` pane.
- **Route-Scoped Lazy Data Loading**: Fetch independent active-view resources with `Promise.all`/`Promise.allSettled`. Defer heavy secondary-tab datasets until route/pane activation, caching across switches; use lightweight summary/count queries (`?limit=0`) for shell chrome badges.
- **Discriminated Async States & Effect-Safe Cancellation**: Model async views as tagged unions (`loading` | `error` | `ready`, plus `empty` for single-query views) with `AbortController` and a `role="alert"` error view + Retry. **Never** list a fetch's own `status` in the dependency array of a `useEffect` that aborts on cleanup (`idle -> loading` self-aborts).
- **Domain Empty States & Live Streams**: When a collection resolves with `length === 0`, always render visible negative domain wording **inside** the widget (e.g., `"No events scheduled today"`, `"No photos available"`, `"No matching records"`)—never a blank box, `"0"`, `"—"`, vague `"All clear"`, or whole-page replacement. For streaming dashboards, keep top-level boot to `loading` | `error` | `ready` (`Object.freeze({ status: 'ready' } as const)`), open the stream once hydration resolves (even when empty), never reopen on empty-to-populated transitions, and preserve last known good data during reconnects.

### 1.3 State Architecture, Render Isolation & Timers
- **Zustand v5 vs. Local State**: Use Zustand v5 (`create<Store>()(...)`) for push-driven state (SSE, WebSockets, media callbacks, timers) updated via `store.getState()`, or state shared across independent widgets. Use `useState` / `useReducer` for component-local state.
- **Minimal Diff Ingestion**: Coalesce stream bursts per frame (`requestAnimationFrame` + `16ms` hidden fallback) into one `store.getState().applyBatch(events)` call; replace only changed keys/slices and return `state` unchanged on no-ops so untouched entries and `view` stay referentially identical (`===`).
- **Atomic Selectors & Zero-Cascade Isolation**: Subscribe per-key with module-level `Object.freeze(...)` fallbacks (`useStore((s) => s.items[id] ?? EMPTY_ITEM)`) or `useShallow` (`'zustand/react/shallow'`). Never call bare `useStore()`, put live state in React `Context`, embed mutable streaming slices inside `view`, or subscribe a parent layout/grid to a mutable keyed map just to iterate keys. Colocate local timers and interaction hooks in leaf components so untouched siblings commit **0** times (verify with `React.Profiler`).
- **Precision-Matched Boundary Timers**: Never run a 1Hz `setInterval` for minute-resolution displays. Use `useSyncExternalStore` on `document.hidden` (`useDocumentVisible`) with a single boundary-aligned `setTimeout`, pausing when hidden and resyncing on `visibilitychange`. Reserve 1Hz intervals strictly for seconds or live playback timecodes.

### 1.4 Head, Override CSS, Motion & Accessibility
- **PWA & Head**: Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, `color-scheme` on `<html>`, and an explicit `<link rel="icon" href="data:image/svg+xml,..." />` (or `public/favicon.ico`) to prevent `/favicon.ico` 404s.
- **External Override CSS**: Wrap bundled CSS in `@layer app { ... }` so unlayered overrides win regardless of specificity, and append the override `<link rel="stylesheet">` via Vite `transformIndexHtml` (`order: 'post'`)—never inject `<link>` tags imperatively in React.
- **CSS Ergonomics & Reduced Motion**:
  - Set `overscroll-behavior: contain` on scrollable panes/lists/modals, `font-variant-numeric: tabular-nums` on clocks/timers/KPIs, and `min-width: 0` on flex/grid text children for ellipsis truncation.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`)—never `transition: all`, `transition-all`, or property-less `transition: 150ms ease`.
  - Under `@media (prefers-reduced-motion: reduce)`, use `transition: none !important; animation: none !important;`—never `transition-duration: 0.01ms !important` (activates `transition-property: all`).
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in offscreen panes.
- **Semantics, Contrast & Overlay Isolation**:
  - Meet WCAG AA against each element's **composited background** (incl. translucent `rgba` tints): **`>= 4.5:1`** normal text/badges/pills, **`>= 3.0:1`** large text and UI/chart marks.
  - Use `<button type="button">` (never `<div onClick>`), native `<button type="button" aria-current={isActive ? 'page' : undefined}>` inside `<nav>` (not `role="tab"`), `aria-label` on icon-only buttons, explicit `<label>`/`aria-label` on every input/toggle/checkbox, `role="toolbar"` on toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, one `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - Render blocking modals/lightboxes outside transformed ancestors via `<dialog>.showModal()` or `createPortal(..., document.body)`, setting `inert` on the app shell (capture trigger before `inert` for focus restore) with `Escape` dismissal. Keep non-modal side drawers/inspectors **modeless** (never mark canvas/workspace `inert`) with `Escape` + close button and focus restore.

### 1.5 Swipe Pagers, Large Tables & Interactive SVG
- **Horizontal Swipe Pagers** (copy pattern from [references/typescript-vite.md](references/typescript-vite.md)):
  - Keep `<header>` and clearly labeled `<nav>` buttons outside `<main className="pager-viewport">` (`touch-action: pan-y`). Track: `width: 100%; display: flex; transition-property: transform;`. Panes: `flex: 0 0 100%; width: 100%; height: 100%; contain: layout style;`.
  - Cache `viewportRef.current.clientWidth` **once** at start; update `trackRef.current.style.transform` inside one coalesced `requestAnimationFrame` (**zero** per-move `setState`/layout reads; toggle `dataset.dragging` for 1:1 follow and pane reveal). On release/cancel: `cancelAnimationFrame`, remove `dataset.dragging`, restore `style.transform`, commit `activeIndex` once.
  - Active-source Pointer/Touch dedup ref (`'pointer' | 'touch' | null` + ~400ms post-`touchend` mouse guard): **never** gate on `e.isPrimary`, **never** ignore `pointerType === 'touch'`, **never** abort on `e.buttons === 0`, **never** `preventDefault()` on `pointerdown`, and read `e.changedTouches[0]` (fallback `lastXRef`, never `e.touches[0]`) on `touchend`. Defer `try/catch` `setPointerCapture` past ~12px with cleanup-paired `window` move/up/cancel fallback listeners.
  - Keep active-pane state synchronous in render (never `inert`, `aria-hidden`, or `visibility: hidden`). Apply idle `visibility: hidden` only to inactive panes post-transition (`e.target === e.currentTarget && e.propertyName === 'transform'`; cancel settle timer on change/drag; immediate settle under reduced motion).
  - Size gallery cards with fixed `aspect-ratio` (`width: 100%; height: 100%; object-fit: cover; contain: layout style;`) for **0** decode reflows, set `loading={index < 8 ? 'eager' : 'lazy'}` + `decoding="async"`, never put `content-visibility: auto` on lazy-image cards in transformed panes, and label secondary controls clearly (`"Previous month"`, `"Next month"`, `"Edit layout"`) with a distinct calendar month-year heading.
- **Large-Table Windowing**: Use `contain: layout style;` and **always window/virtualize** tables/feeds with hundreds or thousands of rows (visible slice + overscan, fixed row heights + spacers/`translateY`, `ResizeObserver` + non-zero headless fallback, rAF scroll updates, reset scroll on filter change, `useDeferredValue`) to stay `< 50ms` Long Tasks under 4x CPU throttle. Never substitute `content-visibility: auto` for windowing on large tables; preserve semantics via `aria-rowcount`/`aria-rowindex`, match/total count, and pre-indexed search.
- **Interactive SVG Charts & Topologies**: Single `<path>` per chart series. For dense graphs: pan/zoom one `<g transform>` (`touch-action: none`, cleanup-paired `{ passive: false }` `wheel` zoom, drag threshold before `try/catch` capture, suppress background click-clear right after a pan drag). Batch non-highlighted background edges into one compound `<path>` for shafts + a companion compound `<path>` for clipped arrowheads (memoized on `[edges, selectedNodeId]`; `marker-end` draws only at a path's final vertex) for `O(1)` DOM cost. Combine viewport culling (keep selected + neighbors) with semantic zoom LOD: zoomed-out non-selected nodes render as a single shape (`role="button"`, `tabIndex={0}`, `aria-label`) with **unmounted** (never CSS-hidden) overview edge/node `<text>` labels. Stop click propagation on nodes, set `pointer-events: none` on edge layers/labels/markers, exclude incident edges from background compound paths, render incident edges as individual foreground `<path>` elements (`data-highlighted="true"`, accent stroke, thicker width, full opacity, arrowhead), and open a dismissible **modeless** inspector drawer.

### 1.6 React 19 Purity, Decomposition & User Chrome
- **Module Size & Declarative JSX**: Target `< 400–500` LOC (hard ceiling `<= 1,500` LOC) with single-responsibility `use*` hooks and pure `.ts` utilities. Render declaratively—zero `document.getElementById`/`createElement`/`appendChild`/`.innerHTML`/`.textContent` mutations or imperative listeners outside `useSyncExternalStore` / cleanup-paired `useEffect`. Reserve `.style.transform` ref writes strictly for rAF-coalesced continuous gestures.
- **React 19 Purity**: No prop/state/`ref.current` mutation during render; stable `key={item.id}`; derived values in render (not `useEffect(() => setX(...))`); no nested component declarations; hoist static JSX/SVG; `ref` as a normal prop (no `forwardRef`); ternaries over `count && <Badge />`. For React `>= 19.3` `<ViewTransition>`, read [references/view-transitions.md](references/view-transitions.md).
- **Zero-Reparenting & Legacy Cleanup**: Keep persistent `<video>`, `<canvas>`, `<iframe>` mounted in stable DOM slots (swap layout via `data-*` + CSS). Delete legacy imperative JS/DOM/OOP controller classes and files completely when migrating.
- **User Chrome & Wizards**: No `window.prompt()`/`alert()`/`confirm()`; no internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions); hydrate server-recoverable state from the API (never `sessionStorage`-only). Multi-step wizards: green checkmarks on completed/locked steps, auto-advance, explicit submit loading states.

## 2. Preview Server & Visual/Runtime Verification

Invoke via `python3` relative to the `frontend-design` skill directory (isolated `os.setsid` process group, polls HTTP readiness, prints URL to `stdout`, stops exact `pgid`):

```bash
URL=$(python3 scripts/preview_server.py serve ./web/ui)
python3 scripts/preview_server.py list
python3 scripts/preview_server.py stop --all
python3 scripts/preview_server.py selftest
```

**Gate**: No visible UI change is complete until screenshotted over live HTTP, inspected via vision (`read_file` / `view_file`), and attached in Discord (and PR body when applicable).

1. **Serve Over HTTP**: Point Playwright (`PLAYWRIGHT_CHROME_PATH=/usr/bin/google-chrome`), raw CDP, or browser tools at `preview_server.py serve`—never `file://`. Pair built `dist/` with a local mock HTTP/SSE fixture server when the backend is absent.
2. **Crop to Target**: Shoot at target viewport/DPR and crop (`locator.screenshot()` or CDP `clip`); save under `/tmp/` or `scratch/`.
3. **Runtime Audit**: Confirm zero console errors/404s (incl. `/favicon.ico`), only the entry `.js` chunk loaded on cold boot with zero eager secondary-route data fetches, and new deferred `.js` chunk(s) fetched only upon activating secondary panes and opening modals/editors. Exercise `loading`, explicit domain `empty`, `error` + Retry, `ready`/live updates, `overflow`, button + synthetic Pointer/Touch swipe (confirming decoded thumbnails with `naturalWidth > 0`), calendar navigation, modals, keyboard nav, windowed rows, SVG selection, `prefers-reduced-motion: reduce`, hidden-tab pause, and `before`/`mid`/`after` frames under CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })` (`<= 10` layout passes on swipe, `< 50ms` Long Tasks, zero forced reflows). Before claiming a UI is live, verify interactive flows, mobile viewport, `401`, and reload.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file`; clipping, overflow, wrapping, or broken states block completion.

## 3. Chart & Dashboard Design Method

- **Question-First Form**: *change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), *headline metric* (stat card).
- **Palette & Contrast**: Light mode (`#f6f5f1`/`#ffffff` surfaces, `#141413`/`#575652` text, `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents); dark mode (`#0f172a`/`#1e293b` surfaces, `#f8fafc`/`#cbd5e1` text, `#fca5a5` on `#3b1d24`, `#fde68a` on `#362b14`, `#86efac` on `#132f23`). Avoid dim grays or mid-tone reds on translucent dark pills. Verify every composited pair:
  ```bash
  python3 scripts/preview_server.py contrast "#141413" "#f6f5f1" --min 4.5
  python3 scripts/preview_server.py contrast "#fca5a5" "#3b1d24" --min 4.5
  python3 scripts/preview_server.py contrast "#c2410c" "#f6f5f1" --min 3.0
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and tooltip/focus rules once across panels.

## 4. Completion Gate

Re-verify after the final edit:
1. `npx tsc --noEmit && npm run build` passes with strict `tsconfig.json` and `babel-plugin-react-compiler` (`1.1`).
2. `npm test` passes, incl. `React.Profiler` tests asserting **0** commits on untouched siblings (`1.3`).
3. Live HTTP cold boot: zero errors/404s, only the entry `.js` chunk loaded and zero eager secondary-route data fetches; activating secondary panes and opening modals/editors each fetch deferred `.js` chunk(s) (`1.2`, `1.4`).
4. Resilience & scale: Postel's Law parsers, explicit negative domain empty copy, boundary timers, windowed large tables, compound-`<path>` SVG graphs with unmounted overview labels + foreground incident edges + modeless inspector (`1.1`–`1.5`).
5. Interaction & a11y: zero-reflow rAF swipe drags with release cleanup, Pointer/Touch dedup (synthetic-event safe), synchronous active-pane visibility, eager above-the-fold fixed-aspect thumbnails, `<dialog>`/portal modals, `prefers-reduced-motion: reduce`, labeled controls, composited WCAG AA (`1.4`, `1.5`).
6. Vision self-read of cropped HTTP screenshots (incl. 4x throttled transitions) inspected and attached (`2`).

## 5. High-Risk Traps to Avoid

- `file://` URLs, fixed `sleep` waits, or broad `pkill`/`killall` instead of `preview_server.py`.
- Over-strict boundary guards rejecting numeric IDs, `null`/omitted metadata, or non-ISO display timestamps; vague empty states (`"All clear"`, `"0"`, blank box) instead of explicit `"No <items>..."` wording.
- Rendering `React.lazy` panes unconditionally when offscreen, preloading/idle-warming lazy chunks on cold boot (`requestIdleCallback`/`setTimeout` after `load`), eagerly fetching heavy secondary-route data at boot, statically importing runtime values from lazy targets, or listing fetch `status` inside an `AbortController` `useEffect` dependency array.
- 1Hz polling for minute-resolution views, parent subscriptions to mutable maps, `transition: all` / `0.01ms` reduced-motion hacks, `<div onClick>`, `role="tab"` on screen nav buttons, astral emoji, or `window.alert`/`confirm`/`prompt`.
- Per-move `setState`/layout reads, stale inline `style.transform` on swipe cancel/snap-back, gating on `e.isPrimary`, ignoring `pointerType === 'touch'`, aborting on `e.buttons === 0`, reading `e.touches[0]` on `touchend`, unwrapped `setPointerCapture` without window move/up fallback, unguarded bubbling `onTransitionEnd` hiding active panes, setting `loading="lazy"` on all thumbnails (or omitting fixed `aspect-ratio`) inside transformed panes, or `content-visibility: auto` on large tables or lazy-image gallery cards inside transformed panes.
- Per-edge `<path>`s or mounted zoomed-out `<text>` labels on dense SVG graphs, `inert` canvas behind non-modal inspectors, reparented media elements, render-time `ref.current` mutation, or retained legacy OOP DOM controllers.
