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

## 1. Non-Negotiable Defaults Checklist

Verify every item before considering any frontend build, dashboard, media panel, or refactor complete:

- **Build & React Compiler**: Configure `babel-plugin-react-compiler` in `vite.config.ts` (`plugins: [react(), babel({ presets: [reactCompilerPreset()] })]` with `@vitejs/plugin-react` v6 + `@rolldown/plugin-babel`, or `plugins: [react({ babel: { plugins: ['babel-plugin-react-compiler'] } })]`) and verify `npx tsc --noEmit && npm run build` passes cleanly.
- **TypeScript & Vite Hygiene**: Enforce strict `tsconfig.json` (`noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`), zero `any` or unsafe boundary casts (`unknown` + type guards/Zod), discriminated async view states, parallel `Promise.all` + `React.lazy` code splitting, and zero secrets in `VITE_*` — see [references/typescript-vite.md](references/typescript-vite.md).
- **Zero-Cascade Render Isolation**: Store push-driven or shared state in Zustand v5 (`create<Store>()(...)`) and subscribe with atomic per-key selectors (`useStore((s) => s.items[id] ?? EMPTY_ITEM)` or `useShallow` for multi-field slices). Never call bare `useStore()`, never put live-updating state in React `Context`, never embed mutable streaming slices inside a top-level `view` object (reuse a frozen `READY_VIEW` singleton or select primitive `s.view.status`), and never subscribe a parent grid/layout component to a mutable keyed map (`s.items`) just to iterate keys—pass primitive keys from a static tuple or `useShallow` key list. Match timer cadence to displayed precision: never poll with a 1-second `setInterval` for minute-resolution or coarser readouts (schedule a boundary-aligned `setTimeout` + `visibilitychange` resync returning formatted display strings so idle views incur zero unnecessary wakes or no-op commits). Colocate genuinely high-frequency hooks (seconds-level timers, playback progress, drag/hover state) in leaf components and pause them when `document.hidden` is `true` so untouched siblings commit **0 times** during bursts or ticks.
- **PWA, Head Hygiene, Touch & CSS Ergonomics**:
  - Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, and an explicit `<link rel="icon" ...>` (an inline `data:image/svg+xml` URI or static icon in `public/`) in `index.html` so cold boot produces zero `/favicon.ico` 404 requests.
  - Set `color-scheme` (e.g., `color-scheme: dark` or `light dark`) on `<html>`.
  - For external or operator-supplied override stylesheets, wrap default application styles in a named CSS `@layer` (so unlayered override rules always win without specificity hacks) and, when source-order placement after Vite's bundled CSS is required, append the override `<link rel="stylesheet">` declaratively via a Vite `transformIndexHtml` plugin (`order: 'post'`)—never via imperative `document.createElement` in React.
  - Keep persistent headers and navigation chrome in a dedicated non-overlapping layout track (e.g., CSS Grid `auto minmax(0, 1fr)`) rather than floating over scrollable pane content where they can intercept pointer clicks on interactive controls.
  - Set `overscroll-behavior: contain` on scrollable panes, lists, and modals.
  - Set explicit `touch-action: none` (or `pan-y`) on custom `onPointerDown`/`onPointerMove` drag/swipe surfaces. For swipeable multi-pane carousels or pagers, support both Pointer and Touch Events (deduplicating the active source), lock horizontal drag only after a small directional slop so vertical scrolling stays native, defer `setPointerCapture` until drag locks so taps reach child buttons (suppressing only the trailing synthetic click after a committed drag), move a `width: 100%` flex track (`flex: 0 0 100%; min-width: 100%` panes) via compositor-only `transform: translate3d(...)` with container width cached at drag start, and isolate settled off-screen panes with React 19 boolean `inert`, `aria-hidden="true"`, and `visibility: hidden` (restoring `visibility: visible` while dragging/transitioning) — see [references/typescript-vite.md](references/typescript-vite.md).
  - Apply `font-variant-numeric: tabular-nums` to live clocks, timers, progress readouts, and KPI metrics, and `min-width: 0` on flex/grid text children so ellipsis truncation never overflows.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`) — **never** use `transition: all`, Tailwind `transition-all`, or property-less shorthand (`transition: 150ms ease`). Inside `@media (prefers-reduced-motion: reduce)`, disable motion with `transition: none !important; animation: none !important;` — **never** `*, *::before, *::after { transition-duration: 0.01ms !important; }`, because any non-zero duration activates the browser default `transition-property: all` on every DOM node.
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in off-screen panes.
- **Frame Budget & List Performance**: Coalesce high-frequency stream bursts per animation frame (`requestAnimationFrame` with a `16ms` hidden-tab fallback) into a single `applyBatch` store call. Pre-parse numeric timestamps, pre-compute lowercase search text, and hoist `Intl.DateTimeFormat`/`Intl.NumberFormat` instances to module scope (never construct formatters or call `.toLocaleString()` per row in render). Apply `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on scrollable feed/list rows and `contain: layout style;` on scroll containers, render SVG series as a single `<path>` (avoiding hundreds of per-point `<circle>` nodes), and derive filtered lists from `useDeferredValue` so large-list renders and filter clicks stay well under the `50ms` Long Task budget even under 4x CPU throttling.
- **Accessibility, Semantics & Contrast**:
  - Guarantee WCAG AA computed contrast: **`>= 4.5:1`** for normal text (including filter buttons, status badges, and secondary labels) and **`>= 3.0:1`** for large text and UI/chart marks.
  - Use `<button type="button">` for all interactive actions (never `<div onClick>`), `aria-label` on icon-only buttons, programmatic accessible labels (`<label htmlFor>`, wrapping `<label>`, or `aria-label`/`aria-labelledby`) on every form input, checkbox, and toggle, `role="toolbar"` on HUD/control toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, a single `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - Isolate open modal dialogs and overlays from background content: prefer native `<dialog>` with `.showModal()`, or pair a `role="dialog"` + `aria-modal="true"` portal with boolean `inert` and `aria-hidden="true"` on the background app shell so background controls cannot intercept keyboard focus, pointer hits, or accessible role queries. Support `Escape` dismissal and restore focus to the triggering element on close.
- **Zero-Reparenting & Legacy Cleanup**: Keep persistent media/stream elements (`<video>`, `<canvas>`, `<iframe>`) mounted in stable DOM slots and swap layouts via `data-*` attributes + CSS rather than unmounting/reparenting. When refactoring legacy imperative JS/DOM/OOP controller classes to React, **delete the legacy controller classes and files completely**.
- **User-Facing Chrome, State Hydration & Wizards**:
  - **No Blocking Dialogs or Internal Jargon**: Never use native blocking dialogs (`window.prompt()`, `window.alert()`, `window.confirm()`), and keep internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions) out of user-facing UI chrome.
  - **Server-Authoritative Hydration**: Never store server-recoverable state only in `sessionStorage`; hydrate authoritative state from the server API on load.
  - **Multi-Step Wizard UX Defaults**: Show green checkmarks on completed/locked steps, auto-advance to the next unfinished step, and render explicit submit loading states.

## 2. React-First Architecture, Zustand State & Render Discipline

- **Default Stack**: **Vite + React 19 + TypeScript (strict) + Zustand v5 + Vitest** with `babel-plugin-react-compiler`. Go-embedded UIs are **not** exempt from this stack—build to `dist/` and embed via `go:embed` (matching `services/console/ui/`). Never introduce imperative DOM templates for new features.
- **Zustand v5 vs. Local State**:
  - Use **Zustand** when state is push-driven from outside React (SSE/`EventSource`, WebSockets, media callbacks, timers) via `store.getState()`, or shared across independent widgets that must update without cascading re-renders.
  - Use **`useState` / `useReducer`** for state strictly local to one component.
  - **Minimal Diff Ingestion & Frame Coalescing**: Buffer incoming SSE/WebSocket events and flush at most once per animation frame (`requestAnimationFrame`, with a `16ms` fallback timer when hidden) through `store.getState().applyBatch(events)`. Inside `applyBatch`, replace only changed keys/slices so every untouched keyed entry, sibling slice, and `view` reference remains strictly referentially identical (`===`); return `state` unchanged on no-ops. Pre-parse numeric timestamps and pre-format or module-hoist `Intl` formatters so rendering or sorting 100+ rows never creates `> 50ms` Long Tasks.
  - **Streaming Boot & Empty-State Lifecycle**: For multi-widget dashboards, keep the top-level boot union to `loading` | `error` | `ready` (guarding initial `fetch` with `AbortController`, rendering a `role="alert"` error view with a Retry button, and reusing a module-level `Object.freeze({ status: 'ready' } as const)` singleton). Render unmistakable, human-readable empty-state messages **inside** individual collection widgets when their arrays are empty (never a blank box, silent omission, or cryptic symbol) instead of replacing the whole page with an empty screen. Open the live stream once initial hydration resolves (even when collections are empty), do not tear down and reopen the stream on empty-to-populated transitions, and preserve last known good data during transient reconnects while updating connection status.
  - **Selector Discipline**: Use top-level `Object.freeze(...)` fallbacks for missing keyed lookups (`useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)`), wrap multi-field selectors in `useShallow` from `'zustand/react/shallow'`, select primitive `s.view.status` in layout shells rather than mutable data maps, and read non-rendered state or store actions inside callbacks via `store.getState()`.
  - **Large-List Rendering Discipline**: Keep scrollable feed/table rows shallow and style-cheap (avoid per-row `backdrop-filter` or multi-layer shadows), set `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on list items and `contain: layout style;` on scroll containers, and keep filter buttons/search inputs urgently responsive while driving filtered list rendering with `useDeferredValue`.
  - **Verification**: Verify full-tree sibling isolation in Vitest (`@testing-library/react` + `React.Profiler`) by mounting the app shell, firing a multi-event burst on one key, and asserting that the targeted widget commits at most once while untouched sibling widgets commit **0** additional times.
- **Component & Hook Decomposition (`< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **Declarative JSX**: Render all UI declaratively via React state, props, `data-*` attributes, and React JSX event props—zero `document.getElementById` outside the single entrypoint mount, zero `document.createElement`, `appendChild`, or `.innerHTML`/`.textContent`/`.style` mutations, and zero imperative element-level `addEventListener` wiring (encapsulate global `window`/`document` browser-lifecycle subscriptions such as `visibilitychange`, `resize`, or document-level `Escape` handling inside focused hooks using `useEffect`/`useSyncExternalStore` with cleanup).
  - **Single-Responsibility Hooks (`use*`)**: Isolate external browser/media `ref` sync (`useWebRTCStream`, `useHlsStream`), `AbortController` fetching, inactivity/HUD auto-fade timers, visibility-gated boundary-aligned clocks (`useDocumentVisible`), and dual pointer/touch gestures into focused hooks. Keep pure API, geometry, and date utilities in standalone `.ts` modules.
- **React 19 Purity & Compiler Hygiene**:
  - Obey Rules of React purity so the React Compiler never bails out: never mutate props, state, or `ref.current` during render; use stable `key={item.id}` on dynamic lists; compute derived values during render instead of `useEffect(() => setX(...), [y])`; run user side effects in event handlers.
  - Never declare components inside another component's body; hoist static JSX/SVG constants to module scope; depend on primitives in hook dependency arrays.
  - Pass `ref` as a standard prop (never `forwardRef`), and use ternaries (`count > 0 ? <Badge /> : null`) instead of `count && <Badge />`.
  - For React `>= 19.3` `<ViewTransition>` morphs and directional navigation, read [references/view-transitions.md](references/view-transitions.md).

## 3. One-Command Process-Group Preview Server

Invoke the bundled preview server via `python3` (run relative to the `frontend-design` skill directory):

```bash
URL=$(python3 scripts/preview_server.py serve ./web/ui)
python3 scripts/preview_server.py list
python3 scripts/preview_server.py stop --all
python3 scripts/preview_server.py selftest
```

Runs each server in an isolated `os.setsid` process group, polls HTTP readiness instead of sleeping, prints strictly the URL to `stdout` (diagnostics on `stderr`), and tears down the exact `pgid`.

## 4. Mandatory Cropped Screenshot & Vision Self-Read Gate

**Rule**: No visible UI change is complete until screenshotted over live HTTP, inspected via vision, and attached directly in the Discord reply (and PR body when applicable).

1. **Serve Over HTTP**: Point Playwright (using pre-installed `PLAYWRIGHT_CHROME_PATH=/usr/bin/google-chrome`), raw CDP, or browser tools at the URL from `preview_server.py serve` — never `file://`. Use an isolated browser context. When an app's backend API/SSE endpoint is not running in the workspace, pair the built `dist/` files with a lightweight local mock HTTP/SSE fixture server during Playwright verification rather than skipping live browser checks.
2. **Target Viewport & Crop**: Shoot at target device resolution/DPR (e.g., `1920x1080` kiosk or mobile viewport) and crop to the modified element (`locator.screenshot()` or CDP `clip`). Save under `/tmp/` or `scratch/` for Discord multipart attachments.
3. **Exhaustive State & Animation Verification**: Verify zero console errors and zero failed (`>= 400`) network responses on cold boot (including favicon), verify all reachable component states (`loading`, `empty`, `error` + Retry recovery, `ready` + live updates, and `overflow` / long-text bounds) across target viewports, exercise interactive pane switches, overlays/dialogs, and form controls, emulate `prefers-reduced-motion: reduce` (confirming zero active elements with `transition-property: all` and disabled animations), verify hidden-tab timer/animation pausing and idle timer/commit quietness on coarse-precision views, and capture `before`, `mid`, and `after` frames plus frame timing with realistic list sizes (100+ rows) under 4x CPU throttling (CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })`: zero `> 50ms` Long Tasks or forced reflows). Before claiming any UI is live, run interactive, mobile viewport, `401`/unauthenticated, and page-reload verification in a live browser.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file` before posting. Clipping, overflow, wrapping, or broken states are blocking defects.

## 5. Chart & Dashboard Design Method

- **Question-First Form**: Pick form from the question first — *change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), or *headline metric* (stat card).
- **Palette & Contrast Verification**: Use high-contrast palettes (e.g., `#f6f5f1` / `#ffffff` backgrounds, `#141413` / `#575652` text, and `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents, or dark-mode equivalents) and verify WCAG contrast (`>= 4.5` text, `>= 3.0` marks, run relative to the `frontend-design` skill directory):
  ```bash
  python3 scripts/preview_server.py contrast "#141413" "#f6f5f1" --min 4.5
  python3 scripts/preview_server.py contrast "#c2410c" "#f6f5f1" --min 3.0
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and hover/focus/tooltip rules once across all panels.

## 6. Completion Gate (Verify Before Finishing)

Before finishing any Vite + React + TypeScript build, verify all six invariants:

1. **`tsconfig.json`**: Enables `strict: true`, `noUncheckedIndexedAccess: true`, `exactOptionalPropertyTypes: true`, `verbatimModuleSyntax: true`, and `moduleResolution: "bundler"`.
2. **`vite.config.ts` & Head Hygiene**: Configures `babel-plugin-react-compiler`; `index.html` includes `<link rel="icon" ...>` for zero cold-boot 404s; external override stylesheets use CSS `@layer` defaults + Vite `transformIndexHtml` (`order: 'post'`) rather than imperative DOM injection.
3. **Type, Boundary & DOM Safety**: Zero `any`, zero unsafe `.json()`/`JSON.parse()` `as` casts (narrow `unknown` via guards/Zod, tolerant of optional/extra fields and dropping bad items cleanly), zero `VITE_*` secrets, discriminated union boot/view states with clear per-collection empty states, and zero imperative DOM creation/mutation (`document.getElementById` outside entrypoint, `document.createElement`, `appendChild`, `.innerHTML`).
4. **Render, Timer, Motion & Interactive Isolation**: Atomic per-key Zustand selectors, frame-coalesced `applyBatch` preserving untouched references, precision-matched timers (boundary-aligned `setTimeout` + `visibilitychange` for minute/coarse displays), hoisted `Intl` formatters + `content-visibility: auto` + `useDeferredValue`, compositor-only `translate3d` dual pointer+touch pagers with settled off-screen `inert` + `visibility: hidden`, modal background isolation (`<dialog>.showModal()` or `inert` shell), accessible form control labels, and `transition: none !important; animation: none !important;` under `prefers-reduced-motion: reduce`.
5. **Code Splitting**: Heavy secondary views, tabs, drawers, and inspectors use `React.lazy(() => import(...))` + `<Suspense>`, producing `>= 2` JS chunks in `dist/assets/`.
6. **Checks (Re-Run After Final Edit)**: After the final edit, `npx tsc --noEmit`, `npm run build`, `npm test` (including `React.Profiler` sibling isolation), and live HTTP browser checks (zero cold-boot 404s/console errors, interactive pane/modal/form flows, error/retry, empty states, reduced-motion, and 4x CPU throttled Long Task checks) all pass cleanly.

## Avoid

- Do not claim a visible UI change is complete without rendering over HTTP, capturing a cropped screenshot, inspecting it via `read_file` / `view_file`, and attaching it directly in the Discord reply, or claim a UI is live without interactive, mobile, `401`, and reload live browser verification.
- Do not use native blocking dialogs (`window.prompt()`, `window.alert()`, `window.confirm()`), internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions) in user-facing chrome, or `sessionStorage`-only persistence for server-recoverable state.
- Do not point headless browsers at `file://` URLs or use fixed `sleep` commands waiting for dev servers to boot.
- Do not run broad `pkill` or `killall` to stop local preview servers; always use `preview_server.py stop`.
- Do not allow unrelated components to re-render when a single widget's SSE data or timer updates, poll with a 1-second `setInterval` on minute-resolution or coarser displays, embed mutable streaming slices inside a top-level `view` object, subscribe parent layout components to mutable keyed maps, or hide the whole dashboard / skip opening live streams when collections are empty.
- Do not omit `<link rel="icon">` in `index.html` (causing cold-boot `/favicon.ico` 404s), leave background shells interactive behind open modals, leave settled off-screen carousel panes un-isolated, float fixed headers over clickable pane controls, or leave form inputs/checkboxes without programmatic accessible labels.
- Do not use `transition: all` / `transition-all`, property-less `transition: 150ms ease`, `*, *::before, *::after { transition-duration: 0.01ms !important; }` in reduced-motion resets, `<div onClick>`, or astral emoji icons in UI chrome.
- Do not instantiate `Intl.*Format` or call `.toLocaleString()` / `Date.parse()` sort comparators inside repeating list renders, or render 100+ scrollable items synchronously without `content-visibility: auto` and `useDeferredValue`.
- Do not read or mutate `ref.current` during render or use `useRef` to store state that belongs in `useState`/Zustand.
- Do not use `any`, unsafe `res.json() as T` / `JSON.parse(...) as T` boundary casts, independent `isLoading`/`error`/`data` booleans, sequential fetch waterfalls, or secrets in `VITE_*` env vars.
- Do not port, wrap, or leave behind legacy imperative OOP controller classes, use `document.getElementById` outside the entrypoint, `document.createElement`, `appendChild`, `.innerHTML`, or imperative element-level `addEventListener` wiring, let single modules exceed `400–500` LOC (hard ceiling `1,500` LOC), or skip re-running `tsc`, `build`, and `test` after the final edit.
