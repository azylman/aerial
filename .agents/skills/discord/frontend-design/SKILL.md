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
- **Zero-Cascade Render Isolation & Timer Cadence**: Store push-driven or shared state in Zustand v5 (`create<Store>()(...)`) and subscribe with atomic per-key selectors (`useStore((s) => s.items[id] ?? EMPTY_ITEM)` or `useShallow` for multi-field slices). Never call bare `useStore()`, never put live-updating state in React `Context`, never embed mutable streaming slices inside a top-level `view` object (reuse a frozen `READY_VIEW` singleton or select primitive `s.view.status`), and never subscribe a parent grid/layout component to a mutable keyed map (`s.items`) just to iterate keys—pass primitive keys from a static tuple or `useShallow` key list. Colocate ticking hooks (playback progress, live timers, drag/hover state) in leaf components so untouched siblings commit **0 times** during bursts or ticks. Match timer cadence strictly to displayed precision: **never** run a 1Hz (`1000ms`) `setInterval` for minute-precision (`HH:MM`) clocks or date displays—schedule a single `setTimeout` aligned to the next minute boundary (`60_000 - (Date.now() % 60_000)`) and update state only when the formatted value changes so idle screens incur **0 timer wakeups and 0 React commits** (see [references/typescript-vite.md](references/typescript-vite.md)). Reserve 1Hz intervals strictly for controls actively displaying seconds, paused whenever `document.hidden` is `true`.
- **PWA, Touch, Swipe & CSS Ergonomics**:
  - Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, and an explicit `<link rel="icon" ...>` (e.g., an inline SVG data URI or bundled `public/favicon.ico`) in `index.html` so cold boot triggers zero `/favicon.ico` 404 requests.
  - Set `color-scheme` (e.g., `color-scheme: dark` or `light dark`) on `<html>`, and wrap built-in styles in CSS `@layer` (e.g., `@layer base, components;`) with a post-order Vite `transformIndexHtml` plugin (`order: 'post'`) whenever an external/operator override stylesheet must load strictly after Vite's bundled CSS—never inject `<link>`/`<style>` tags via `document.createElement` in React.
  - Set `overscroll-behavior: contain` on scrollable panes, lists, and modals.
  - For horizontal swipe/pager surfaces: set `touch-action: pan-y` on the swipe track and inner vertical scroll containers, prevent native selection/drag hijacking (`user-select: none` while dragging, `draggable={false}` on media), support **both** Pointer Events (mouse primary button, pen, and touch—never touch-only) **and** a deduplicated Touch Events fallback, guard `setPointerCapture`/`releasePointerCapture` in `try/catch` (synthetic events throw `NotFoundError`), capture only after horizontal axis lock (`8–12px`, `|dx| > |dy|`) so taps still reach child buttons/cards, commit past a responsive `40–60px` threshold, read container width once on drag start (never inside `pointermove`), and animate via compositor-only `transform: translate3d(...)` without per-move React re-renders.
  - Apply `font-variant-numeric: tabular-nums` to live clocks, timers, progress readouts, and KPI metrics, and `min-width: 0` on flex/grid text children so ellipsis truncation never overflows.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`) — **never** use `transition: all`, Tailwind `transition-all`, or property-less shorthand (`transition: 150ms ease`). Inside `@media (prefers-reduced-motion: reduce)`, disable motion with `transition: none !important; animation: none !important;` — **never** `*, *::before, *::after { transition-duration: 0.01ms !important; }`, because any non-zero duration activates the browser default `transition-property: all` on every DOM node.
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in offscreen panes.
- **Frame Budget & List Performance**: Coalesce high-frequency stream bursts per animation frame (`requestAnimationFrame` with a `16ms` hidden-tab fallback) into a single `applyBatch` store call. Pre-parse numeric timestamps, pre-compute lowercase search text, and hoist `Intl.DateTimeFormat`/`Intl.NumberFormat` instances to module scope (never construct formatters or call `.toLocaleString()` per row in render). Apply `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on scrollable feed/list rows and `contain: layout style;` on scroll containers, render SVG series as a single `<path>` (avoiding hundreds of per-point `<circle>` nodes), and derive filtered lists from `useDeferredValue` so large-list renders and filter clicks stay well under the `50ms` Long Task budget even under 4x CPU throttling.
- **Accessibility, Semantics & Contrast**:
  - Guarantee WCAG AA computed contrast: **`>= 4.5:1`** for normal text (including filter buttons, status badges, and secondary labels) and **`>= 3.0:1`** for large text and UI/chart marks.
  - Use `<button type="button">` for all interactive actions (never `<div onClick>`), `aria-label` on icon-only buttons, `role="toolbar"` on HUD/control toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, a single `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - Isolate inactive off-screen pager panels (`inert` + `aria-hidden="true"`, plus `visibility: hidden` once settled off-screen) so off-screen headings and dates never leak into active screen queries or focus while preserving scroll and component state; clear `inert`, `aria-hidden`, and `visibility: hidden` on the destination panel immediately when the active screen changes or a drag starts (never gate destination interactivity on `transitionend`). When a modal (`role="dialog" aria-modal="true"`) is open, mark the background shell `inert` **and** `aria-hidden="true"` so focus and role queries (e.g., Prev/Next/Close buttons) resolve strictly to controls inside the dialog, and restore focus to the opener on close.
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
  - **Streaming Boot & Empty-State Lifecycle**: For multi-widget dashboards, keep the top-level boot union to `loading` | `error` | `ready` (guarding initial `fetch` with `AbortController`, rendering a `role="alert"` error view with a Retry button, and reusing a module-level `Object.freeze({ status: 'ready' } as const)` singleton). Render explicit, readable empty-state placeholders (e.g., `"No events scheduled"`, `"No items available"`—never blank whitespace, a lone dash, or a collapsed container) **inside** individual collection widgets when their arrays are empty instead of replacing the whole page with an empty screen. Open the live stream once initial hydration resolves (even when collections are empty), do not tear down and reopen the stream on empty-to-populated transitions, and preserve last known good data during transient reconnects while updating connection status.
  - **Selector Discipline**: Use top-level `Object.freeze(...)` fallbacks for missing keyed lookups (`useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)`), wrap multi-field selectors in `useShallow` from `'zustand/react/shallow'`, select primitive `s.view.status` in layout shells rather than mutable data maps, and read non-rendered state or store actions inside callbacks via `store.getState()`.
  - **Large-List Rendering Discipline**: Keep scrollable feed/table rows shallow and style-cheap (avoid per-row `backdrop-filter` or multi-layer shadows), set `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on list items and `contain: layout style;` on scroll containers, and keep filter buttons/search inputs urgently responsive while driving filtered list rendering with `useDeferredValue`.
  - **Verification**: Verify full-tree sibling isolation in Vitest (`@testing-library/react` + `React.Profiler`) by mounting the app shell, firing a multi-event burst on one key, and asserting that the targeted widget commits at most once while untouched sibling widgets commit **0** additional times.
- **Component & Hook Decomposition (`< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **Declarative JSX**: Render all UI declaratively via React state, props, `data-*` attributes, and React event handlers—zero `document.getElementById`, `document.createElement`, `appendChild`, `.innerHTML`/`.textContent`/`.style` mutations, or manual DOM `addEventListener` wiring inside components (use `index.html` and Vite `transformIndexHtml` for `<head>` tags and override stylesheets).
  - **Single-Responsibility Hooks (`use*`)**: Isolate external browser/media `ref` sync (`useWebRTCStream`, `useHlsStream`), `AbortController` fetching, inactivity/HUD auto-fade timers, `useDocumentVisible()`-gated precision-matched timers (minute-boundary timeouts for `HH:MM` clocks; 1Hz only for second-resolution progress), and pointer/touch swipe gestures into focused hooks. Keep pure API, geometry, and date utilities in standalone `.ts` modules.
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
3. **Exhaustive State, Network, Soak & Interaction Verification**: Verify all reachable component states (`loading`, `empty` with explicit placeholder copy, `error` + Retry recovery, `ready` + live updates, and `overflow` / long-text bounds) across target viewports. Check cold-boot network hygiene (zero unexpected `404`/`5xx` responses including `/favicon.ico`, zero console errors), run a 5-second idle soak confirming minute-precision clocks fire **0** sub-minute intervals and **0** idle React commits, emulate `prefers-reduced-motion: reduce` (confirming zero active elements with `transition-property: all` and disabled animations), verify hidden-tab timer/animation pausing, exercise secondary screens via **both** navigation buttons and mouse/touch horizontal swipes (confirming destination screens activate cleanly, cards/buttons click without timing out, modals isolate background controls and close/restore focus, and forms persist changes), and capture `before`, `mid`, and `after` frames plus frame timing with realistic list sizes (100+ rows) under 4x CPU throttling (CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })`: zero `> 50ms` Long Tasks or forced reflows). Before claiming any UI is live, run interactive, mobile viewport, `401`/unauthenticated, and page-reload verification in a live browser.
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

Before finishing any Vite + React + TypeScript build, verify all five invariants:

1. **`tsconfig.json` & `vite.config.ts`**: Enable `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`, `moduleResolution: "bundler"`, and `babel-plugin-react-compiler`.
2. **Type & Boundary Safety**: Zero `any`, zero unsafe `.json()`/`JSON.parse()` `as` casts (narrow `unknown` via guards/Zod, tolerant of optional/extra fields and dropping bad items cleanly), zero `VITE_*` secrets, and discriminated union boot/view states.
3. **Render, Timer & Motion Hygiene**: Atomic per-key Zustand selectors, frame-coalesced `applyBatch`, minute-boundary timeouts for `HH:MM` displays (zero 1Hz idle polling), hoisted `Intl` formatters + `content-visibility: auto` + `useDeferredValue`, pointer+touch swipe handling with compositor-only `translate3d`, `inert` + `aria-hidden="true"` isolation on inactive screens/modal backgrounds, and `transition: none !important; animation: none !important;` under reduced motion.
4. **Code Splitting & Declarative Head**: Lazy-load heavy secondary views/modals via `React.lazy` + `<Suspense>` (`>= 2` JS chunks in `dist/assets/`), declare `<link rel="icon">` in `index.html` (zero `/favicon.ico` 404s), and order external override stylesheets via `@layer` + Vite `transformIndexHtml` (`order: 'post'`) with zero `document.createElement`/`document.getElementById` calls in React components.
5. **Final Post-Edit Checks**: Re-run `npx tsc --noEmit && npm run build && npm test` **after the final edit** (including `React.Profiler` sibling-isolation tests), and pass live HTTP browser verification (cold-boot zero 404s, empty/error/retry states, secondary-screen swipe + click + modal flows, 5s idle clock soak, reduced-motion, and 4x CPU throttled Long Task checks).

## Avoid

- Do not claim a visible UI change is complete without rendering over HTTP, inspecting a cropped screenshot via `read_file` / `view_file`, and attaching it in Discord, or claim a UI is live without interactive, mobile, `401`, and reload verification.
- Do not use native blocking dialogs (`prompt`/`alert`/`confirm`), internal SRE jargon (`First-Boot`, `Day-2`), or `sessionStorage`-only persistence for server-recoverable state.
- Do not point headless browsers at `file://` URLs, use fixed `sleep` waits, or run broad `pkill`/`killall` instead of `preview_server.py stop`.
- Do not omit `<link rel="icon">` in `index.html`, inject `<link>`/`<style>` tags via `document.createElement`/`document.getElementById` in React, or leave files modified after your last green `npm test` run.
- Do not poll at 1Hz (`setInterval(..., 1000)`) for `HH:MM` clocks/dates, trigger sibling re-renders on single-widget updates, embed mutable streaming slices in `view`, subscribe parents to mutable maps, or omit readable empty-state copy / skip live streams when collections are empty.
- Do not build touch-only swipe handlers, call `setPointerCapture` without `try/catch`, let text/image dragging cancel horizontal swipes, or leave background controls exposed (missing `inert` + `aria-hidden="true"`) behind open modals or settled off-screen panels.
- Do not use `transition: all`, property-less `transition: 150ms ease`, `transition-duration: 0.01ms !important` reduced-motion resets, `<div onClick>`, or astral emoji icons.
- Do not construct `Intl.*Format` or call `.toLocaleString()`/`Date.parse()` inside list renders, or render 100+ items synchronously without `content-visibility: auto` and `useDeferredValue`.
- Do not mutate `ref.current` during render, use `any` or unsafe boundary casts, use `isLoading`/`error`/`data` booleans, create fetch waterfalls, expose secrets in `VITE_*`, leave legacy OOP DOM controllers behind, or exceed `400–500` LOC per module (`<= 1,500` hard ceiling).
