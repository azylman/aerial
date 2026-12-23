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

Default stack: **Vite + React 19 + strict TypeScript + Zustand v5 + Vitest** with `babel-plugin-react-compiler`. Go-embedded UIs are **not** exempt—build to `dist/` and embed via `go:embed` (matching `services/console/ui/`). Never introduce imperative DOM templates for new features. For concrete implementation patterns, read [references/typescript-vite.md](references/typescript-vite.md).

### 1.1 Build, Strict TypeScript & Resilient Boundary Parsing
- **React Compiler & Build**: Configure `babel-plugin-react-compiler` in `vite.config.ts` (`plugins: [react(), babel({ presets: [reactCompilerPreset()] })]` with `@vitejs/plugin-react` v6 + `@rolldown/plugin-babel`, or `plugins: [react({ babel: { plugins: ['babel-plugin-react-compiler'] } })]`) and verify `npx tsc --noEmit && npm run build` passes cleanly.
- **Strict `tsconfig.json`**: Enable `strict: true`, `noUncheckedIndexedAccess: true`, `exactOptionalPropertyTypes: true`, `verbatimModuleSyntax: true`, and `moduleResolution: "bundler"`.
- **Tolerant Boundary Parsing (Zero `any` or Blind Casts)**: Ban `any`, `@ts-ignore`, and blind assertions (`res.json() as T`, `JSON.parse(...) as T`) at HTTP/SSE/WebSocket/storage boundaries. Narrow `unknown` with runtime type guards or Zod following Postel's Law:
  - Reject invalid top-level envelopes so broken API responses surface the error + Retry state, while dropping only genuinely malformed items inside valid arrays.
  - Enforce core structural fields needed to render an item, while tolerating extra keys, `string | number` IDs (normalize via `String(v)`), and `null` or omitted optional metadata (`location`, `caption`, `taken_at`, `label`, `description`).
  - Fall back gracefully on unparseable display timestamps instead of discarding the record; pre-parse timestamps, pre-compute lowercase search haystacks, and hoist `Intl.*Format` instances to module scope.
- **Zero Client Secrets**: Never place API keys, tokens, or secrets in `VITE_*` variables; route authenticated calls through a same-origin backend proxy (`/api/...`).

### 1.2 Code Splitting, Lazy Data & Async States
- **True Deferred `React.lazy` Splitting**: Split **both** heavy secondary screens/panes and heavy modals/editors with `React.lazy(() => import(...))` + `<Suspense>` (`>= 2` JS chunks in `dist/assets/`):
  - **Conditionally gate mounting** behind `hasVisited` / `isOpen` so offscreen pager/tab slots never trigger `import()` on cold boot.
  - **Never statically import runtime values** (constants, helpers, icons) from a lazy-loaded module into the entry bundle—use `import type` only or move shared helpers to a separate `.ts` module, otherwise Rollup/Vite folds the lazy target back into the main chunk.
  - Never preload secondary chunks on cold mount; verify over live HTTP that initial load fetches only entry chunk(s) and navigating to a secondary view or modal fetches at least one new `.js` chunk afterward.
- **Route-Scoped Lazy Data Loading**: Fetch independent active-view resources concurrently with `Promise.all` / `Promise.allSettled`. Defer heavy secondary-tab/pane datasets (large galleries, tables, logs, topologies) until their route/pane activates, caching across switches; use lightweight summary/count queries (`?limit=0`) for persistent chrome badges.
- **Discriminated Async States & Effect-Safe Cancellation**: Model async views as a tagged union (`loading` | `error` | `ready`, plus `empty` for single-query views) with `AbortController` cancellation and a `role="alert"` error view with a Retry button. Never include the resource's own `status` in the dependency array of a `useEffect` that aborts its `AbortController` on cleanup, or transitioning `idle -> loading` will abort its own in-flight fetch.
- **Explicit Domain Empty States & Live Streams**: When any collection receives `length === 0`, render a clear, visible domain-worded empty-state message (e.g., `"No events scheduled today"`, `"No photos available"`, `"No items found"`) **inside** the widget—never a blank box, dash, vague idiom, or whole-page replacement. For streaming dashboards, keep the top-level boot union to `loading` | `error` | `ready` (`Object.freeze({ status: 'ready' } as const)`), open the stream once hydration resolves (even when empty), never reopen on empty-to-populated transitions, and preserve last known good data during reconnects.

### 1.3 State Architecture, Render Isolation & Timers
- **Zustand v5 vs. Local State**: Use Zustand v5 (`create<Store>()(...)`) for push-driven state (SSE, WebSockets, media callbacks, timers) updated via `store.getState()`, or state shared across independent widgets. Use `useState` / `useReducer` for strictly local component state.
- **Minimal Diff Ingestion**: Coalesce stream bursts per frame (`requestAnimationFrame` + `16ms` hidden fallback) into one `store.getState().applyBatch(events)` call, replacing only changed keys/slices and returning `state` unchanged on no-ops so untouched entries and `view` stay referentially identical (`===`).
- **Atomic Selectors & Zero-Cascade Isolation**: Subscribe per-key with module-level `Object.freeze(...)` fallbacks (`useStore((s) => s.items[id] ?? EMPTY_ITEM)`) or `useShallow` from `'zustand/react/shallow'` for multi-field slices. Never call bare `useStore()`, put live-updating state in React `Context`, embed mutable streaming slices inside `view`, or subscribe a parent layout/grid to a mutable keyed map just to iterate keys (pass a static tuple or `useShallow` key list). Colocate local timers and interaction hooks in leaf components so untouched siblings commit **0 times** (verify in Vitest with `React.Profiler`).
- **Precision-Matched Boundary Timers**: Never run a sub-minute polling interval (such as 1Hz `setInterval`) for minute-resolution displays. Subscribe to `document.hidden` via `useSyncExternalStore` (`useDocumentVisible`) and schedule a single `setTimeout` aligned to the next unit boundary, pausing when hidden and resyncing on `visibilitychange`. Reserve 1Hz intervals strictly for displays rendering seconds or live playback timecodes.

### 1.4 Head, Override CSS, Motion & Accessibility
- **PWA & Document Head**: Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, `color-scheme` on `<html>`, and an explicit `<link rel="icon" href="data:image/svg+xml,..." />` (or static `public/favicon.ico`) in `index.html` so cold page loads never 404 on `/favicon.ico`.
- **External Override Stylesheets**: Wrap built-in application CSS in `@layer app { ... }` so unlayered external overrides win regardless of specificity, and append the external `<link rel="stylesheet">` at the end of `<head>` via a Vite post-order `transformIndexHtml` plugin (`order: 'post'`)—never inject `<link>` elements imperatively in React.
- **CSS Ergonomics & Reduced Motion**:
  - Set `overscroll-behavior: contain` on scrollable panes, lists, and modals; `font-variant-numeric: tabular-nums` on clocks, timers, progress readouts, and KPI metrics; and `min-width: 0` on flex/grid text children so ellipsis truncation never overflows.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`)—never `transition: all`, Tailwind `transition-all`, or property-less `transition: 150ms ease`.
  - Under `@media (prefers-reduced-motion: reduce)`, disable motion with `transition: none !important; animation: none !important;`—never `transition-duration: 0.01ms !important` (non-zero durations activate `transition-property: all` on every node).
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in offscreen panes.
- **Semantics, Contrast & Modal Isolation**:
  - Guarantee WCAG AA computed contrast against each element's **actual composited background** (accounting for translucent `rgba` tints): **`>= 4.5:1`** for normal text (including filter buttons, status pills, and muted labels) and **`>= 3.0:1`** for large text and UI/chart marks.
  - Use `<button type="button">` for interactive actions (never `<div onClick>`), native `<button type="button" aria-current={isActive ? 'page' : undefined}>` inside `<nav>` for multi-screen navigation (avoid overriding button semantics with `role="tab"`), `aria-label` on icon-only buttons, explicit `<label>` or `aria-label` on every checkbox/toggle/input, `role="toolbar"` on HUD toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, a single `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - Render blocking modals/lightboxes outside any `transform`-creating ancestor via `<dialog>.showModal()` or `createPortal(..., document.body)`, setting React 19 `inert` on the underlying app shell (capturing the trigger before setting `inert` for focus restoration) with `Escape` dismissal. Keep non-modal side drawers/inspectors modeless (never mark the workspace/canvas `inert`) with `Escape` + close button dismissal and focus restoration.

### 1.5 Touch/Swipe Pagers, Large Tables & Interactive SVG
- **Horizontal Swipe Pagers**:
  - Keep `<header>` and screen nav buttons outside the swipe container in normal flex flow; attach swipe listeners strictly to the pager viewport below `<header>` with `touch-action: pan-y` (or `none` on 2D drag surfaces).
  - Size the flex track to `width: 100%` inside an `overflow: hidden` viewport with `flex: 0 0 100%; contain: layout style;` panes translated via compositor-only `translate3d`.
  - Cache viewport width **once** on gesture start (zero layout reads during moves). Update `trackRef.current.style.transform` inside a single coalesced `requestAnimationFrame` callback during active drags (zero per-move `setState` or layout passes); on release/cancel, `cancelAnimationFrame` and immediately restore/clear the inline transform so snap-back and subsequent button navigation never stick, committing screen state once on release.
  - Deduplicate Pointer and Touch events via an active-source ref (`'pointer' | 'touch' | null`): never unconditionally ignore `pointerType === 'touch'`, never abort `pointermove` on `e.buttons === 0`, defer `setPointerCapture` past ~10–12px, and wrap `setPointerCapture`/`releasePointerCapture` in `try/catch`.
  - Immediately clear `inert`, `aria-hidden`, and `visibility: hidden` on the active pane; apply `inert` + `aria-hidden` + post-transition idle `visibility: hidden` (cleared fallback timer, immediate settle under reduced motion) only to inactive panes.
  - In deferred gallery panes, render initial above-the-fold thumbnails eagerly (e.g., `loading={index < 8 ? 'eager' : 'lazy'}`) while keeping off-fold thumbnails `loading="lazy"`, and never apply `content-visibility: auto` to cards holding lazy images inside a transformed pane.
- **Large-List & Table Windowing**: Keep rows shallow with `contain: layout style;` on scroll containers. **Always window/virtualize** tables/feeds with hundreds or thousands of rows so only the visible slice + overscan mounts (fixed row heights + spacers/`translateY`, `ResizeObserver` + non-zero headless fallback, rAF scroll updates, scroll-to-top on filter change, `useDeferredValue`) to stay under `50ms` Long Tasks under 4x CPU throttling. Never substitute `content-visibility: auto` for windowing on large datasets; preserve full-table semantics and discoverability via `aria-rowcount`/`aria-rowindex`, a visible match/total count, and pre-indexed search.
- **Interactive SVG Charts & Topologies**: Render chart series as a single `<path>`. For dense interactive SVG graphs, pan/zoom one `<g transform>` (`touch-action: none`, cleanup-paired `{ passive: false }` `wheel` zoom, small drag threshold before `try/catch` pan capture, ignoring background click-clear right after a drag). Batch non-highlighted background edges into a **single compound `<path>`** per style (plus a companion compound `<path>` for clipped arrowheads, since `marker-end` draws only at a path's final vertex) so background edge DOM cost is `O(1)` and pan/zoom never recomputes geometry. Pair viewport culling (preserving selected node + neighbors) with semantic zoom (LOD): when zoomed out below legible text scale, render each non-selected node as a single shape (`<circle>`/`<rect>` with `role="button"`, `tabIndex={0}`, `aria-label`) and **unmount** (never CSS-hide) edge and dense non-selected node `<text>` labels—mounting labels on zoom-in or immediately for the selected node and its incident edges. Stop click propagation on nodes, set `pointer-events: none` on edge layers/labels/markers, exclude incident edges from the dimmed background compound `<path>`, mount each incident edge as an individual `<path>` in a foreground `<g>` layer (accent `stroke`, thicker `stroke-width`, full opacity, arrowhead, `data-highlighted="true"`), and open a dismissible **modeless** inspector drawer (`Escape` + close button, workspace interactive) with metadata and navigable neighbor links.

### 1.6 React 19 Purity, Decomposition, Zero-Reparenting & User Chrome
- **Module Size & Declarative JSX**: Keep modules focused (`< 400–500` LOC, hard ceiling `<= 1,500` LOC) with single-responsibility `use*` hooks and pure `.ts` utilities. Render declaratively via React state, props, `data-*` attributes, and React handlers—zero `document.getElementById`/`createElement`/`appendChild`/`.innerHTML`/`.textContent` mutations or imperative DOM listeners. Reserve `.style.transform` ref writes strictly for rAF-coalesced continuous gestures, and reserve global/non-passive listeners (`visibilitychange`, `keydown`, `matchMedia`, `wheel`) strictly for `useSyncExternalStore` or cleanup-paired `useEffect`.
- **React 19 Purity**: Never mutate props, state, or `ref.current` during render; use stable `key={item.id}`; compute derived values in render instead of `useEffect(() => setX(...), [y])`; never declare components inside another component's body; hoist static JSX/SVG constants; pass `ref` as a normal prop (never `forwardRef`); use ternaries (`count > 0 ? <Badge /> : null`) instead of `count && <Badge />`. For React `>= 19.3` `<ViewTransition>` morphs, read [references/view-transitions.md](references/view-transitions.md).
- **Zero-Reparenting & Legacy Cleanup**: Keep persistent media/stream elements (`<video>`, `<canvas>`, `<iframe>`) mounted in stable DOM slots and swap layouts via `data-*` + CSS. When refactoring legacy imperative JS/DOM/OOP controller classes to React, **delete the legacy classes and files completely**.
- **User-Facing Chrome & Wizards**: Never use `window.prompt()`/`alert()`/`confirm()`, keep internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions) out of user UI, hydrate server-recoverable state from the API (never `sessionStorage`-only), and for multi-step wizards show green checkmarks on completed/locked steps, auto-advance to the next unfinished step, and render explicit submit loading states.

## 2. Preview Server & Mandatory Visual/Runtime Verification

Invoke the bundled process-group preview server via `python3` (relative to the `frontend-design` skill directory):

```bash
URL=$(python3 scripts/preview_server.py serve ./web/ui)
python3 scripts/preview_server.py list
python3 scripts/preview_server.py stop --all
python3 scripts/preview_server.py selftest
```

Runs each server in an isolated `os.setsid` process group, polls HTTP readiness instead of sleeping, prints strictly the URL to `stdout` (diagnostics on `stderr`), and tears down the exact `pgid`.

**Rule**: No visible UI change is complete until screenshotted over live HTTP, inspected via vision (`read_file` / `view_file`), and attached directly in the Discord reply (and PR body when applicable).

1. **Serve Over HTTP**: Point Playwright (`PLAYWRIGHT_CHROME_PATH=/usr/bin/google-chrome`), raw CDP, or browser tools at `preview_server.py serve`—never `file://`. When the backend API/SSE endpoint is absent in the workspace, pair built `dist/` files with a local mock HTTP/SSE fixture server rather than skipping live browser checks.
2. **Target Viewport & Crop**: Shoot at target device resolution/DPR and crop to the modified element (`locator.screenshot()` or CDP `clip`), saving under `/tmp/` or `scratch/` for Discord attachments.
3. **Runtime Audit**: Verify cold boot (zero console errors, zero 404s including `/favicon.ico`, no eager secondary-route data fetches, and new deferred `.js` chunk(s) loaded on secondary view/modal navigation); exercise `loading`, domain-worded `empty`, `error` + Retry, `ready`/live updates, `overflow`, button + Pointer/Touch swipe, modals, keyboard nav, windowed row counts, and SVG selection; emulate `prefers-reduced-motion: reduce` and hidden-tab pausing; capture `before`/`mid`/`after` frames under CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })` (zero `> 50ms` Long Tasks, minimal layout passes, zero forced reflows during drags). Before claiming a UI is live, verify interactive flows, mobile viewport, `401`/unauthenticated handling, and page reload.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file` before posting; clipping, overflow, wrapping, or broken states are blocking defects.

## 3. Chart & Dashboard Design Method

- **Question-First Form**: Pick form from the question first—*change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), or *headline metric* (stat card).
- **Palette & Contrast Verification**: Use high-contrast palettes in light mode (`#f6f5f1`/`#ffffff` surfaces, `#141413`/`#575652` text, `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents) and dark mode (`#0f172a`/`#1e293b` surfaces, `#f8fafc`/`#cbd5e1` text, high-luminance badge foregrounds like `#fca5a5` on `#3b1d24`, `#fde68a` on `#362b14`, `#86efac` on `#132f23`). Avoid mid-tone reds (`#ef4444`/`#f87171`) or dim grays over translucent dark pills (often `< 4.5:1`), and verify WCAG contrast (`>= 4.5` text, `>= 3.0` marks) against every element's **actual composited background**:
  ```bash
  python3 scripts/preview_server.py contrast "#141413" "#f6f5f1" --min 4.5
  python3 scripts/preview_server.py contrast "#fca5a5" "#3b1d24" --min 4.5
  python3 scripts/preview_server.py contrast "#c2410c" "#f6f5f1" --min 3.0
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and hover/focus/tooltip rules once across all panels.

## 4. Completion Gate

Before finishing, re-run and confirm every gate after the final edit:

1. **Typecheck & Build**: `npx tsc --noEmit && npm run build` passes with strict `tsconfig.json` (`1.1`) and `babel-plugin-react-compiler` enabled.
2. **Unit & Isolation Tests**: `npm test` passes, including `React.Profiler` tests proving untouched siblings commit **0** times on single-widget updates/ticks (`1.3`).
3. **Cold-Boot & Split Audit**: Live HTTP boot shows zero console errors/404s (including `/favicon.ico`), zero eager secondary-route data fetches, and deferred `.js` chunk(s) fetched only after navigating to secondary views/modals (`1.2`, `1.4`).
4. **Resilience & Scale Audit**: Boundary parsers tolerate numeric IDs and nullable optional metadata (`1.1`); empty collections show explicit domain wording (`1.2`); timers match display precision (`1.3`); large tables are windowed (never full-DOM `content-visibility: auto`), and dense SVG graphs batch background edges into compound `<path>`s, use single-shape zoomed-out nodes with unmounted overview labels, and render foreground incident-edge highlights with a modeless inspector (`1.5`).
5. **Interaction, Motion & A11y Audit**: Swipe drags use rAF ref transforms with release cleanup and active-source Pointer/Touch dedup; modals render outside transformed tracks with `inert` backgrounds and `Escape`/focus restoration; `prefers-reduced-motion: reduce` disables transitions without `0.01ms` hacks; every control is labeled and clears WCAG AA composited contrast (`1.4`, `1.5`).
6. **Vision Self-Read**: Cropped HTTP screenshots (including 4x throttled transition checks) inspected via `read_file` / `view_file` and attached (`2`).

## 5. High-Risk Traps to Avoid

- Using `file://`, fixed `sleep` waits, or broad `pkill`/`killall` instead of `preview_server.py`.
- Over-strict boundary guards that drop valid records over numeric IDs, `null`/omitted optional metadata, or non-ISO display timestamps.
- Eagerly mounting `React.lazy` secondary panes in offscreen slots, statically importing runtime values from lazy modules into the entry bundle, splitting only dialogs, or listing fetch `status` inside an `AbortController` `useEffect` dependency array.
- Running 1Hz `setInterval` on minute-resolution views, subscribing parent shells to mutable maps, or hiding whole dashboards on empty collections.
- Using `transition: all`, property-less `transition`, `transition-duration: 0.01ms !important` in reduced-motion resets, `<div onClick>`, `role="tab"` on standard screen nav buttons, astral emoji, or `window.alert`/`confirm`/`prompt`.
- Calling `setState` or reading layout geometry during drag/move events, leaving stale inline `style.transform` after swipe release/cancel, ignoring `pointerType === 'touch'`, aborting on `e.buttons === 0`, calling `setPointerCapture` without `try/catch`, or applying `content-visibility: auto` to lazy-image gallery cards.
- Keeping legacy imperative OOP DOM controllers, reparenting `<video>`/`<canvas>`/`<iframe>`, mutating `ref.current` during render, using `content-visibility: auto` instead of windowing on large tables, mounting per-edge `<path>`s or zoomed-out `<text>` labels on dense SVG graphs, or marking the workspace `inert` behind a non-modal side inspector.
