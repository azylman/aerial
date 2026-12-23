---
name: frontend-design
description: >-
  TRIGGER — read FIRST when building, implementing, refactoring, migrating,
  styling, optimizing, or verifying any web frontend, React or Vite application,
  TypeScript UI, console, operations feed, management UI, real-time operations
  or live telemetry dashboard, SSE/WebSocket streaming UI, legacy imperative
  DOM/OOP JavaScript UI rewrite, media/HUD control panel, kiosk or touch
  wallboard display, analytics workbench, or interactive web UI or live
  React/SVG dashboard — load this skill before writing code even if you have
  already started exploring the workspace.
---

# React-First Frontend Design, Preview Server & Visual Verification

## 1. Non-Negotiable Defaults Checklist

Verify every item before considering any frontend build, dashboard, media panel, or refactor complete:

- **Build & React Compiler**: Configure `babel-plugin-react-compiler` in `vite.config.ts` (`plugins: [react(), babel({ presets: [reactCompilerPreset()] })]` with `@vitejs/plugin-react` v6 + `@rolldown/plugin-babel`, or `plugins: [react({ babel: { plugins: ['babel-plugin-react-compiler'] } })]`) and verify `npx tsc --noEmit && npm run build` passes cleanly.
- **TypeScript & Vite Hygiene**: Enforce strict `tsconfig.json` (`noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`), zero `any` or unsafe boundary casts (`unknown` + type guards/Zod), discriminated async view states, parallel `Promise.all` + `React.lazy` code splitting, and zero secrets in `VITE_*` — see [references/typescript-vite.md](references/typescript-vite.md).
- **Zero-Cascade Render Isolation & Precision Timers**: Store push-driven or shared state in Zustand v5 (`create<Store>()(...)`) with atomic per-key selectors (`useStore((s) => s.items[id] ?? EMPTY_ITEM)` or `useShallow` for multi-field slices). Never call bare `useStore()`, put live state in React `Context`, embed mutable streaming slices inside a top-level `view` object (reuse a frozen `READY_VIEW` singleton or select primitive `s.view.status`), or subscribe a parent layout to a mutable keyed map (`s.items`) just to iterate keys—pass primitive keys from a static tuple or `useShallow` key list. Match timer cadence to displayed precision: for minute-resolution (`HH:MM`) clocks or coarse timestamps, schedule a single-shot `setTimeout` aligned to the next boundary (`60_000 - (Date.now() % 60_000) + 50`), re-align on `visibilitychange`, and store the formatted string (never fresh `Date` objects) so idle windows run **0** `setInterval` ticks and **0** React commits. Reserve 1Hz timers strictly for displays visibly showing seconds or active playback progress, colocated in a leaf component and paused when `document.hidden` or idle, so untouched siblings commit **0 times**.
- **PWA, Head, Touch & CSS Ergonomics**:
  - Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, and a valid `<link rel="icon">` (inline SVG data URI or static `public/favicon.ico`) in `index.html` so cold boot never triggers a `/favicon.ico` 404.
  - For external/operator override stylesheets, wrap built-in defaults in `@layer app { ... }` and emit the override `<link rel="stylesheet">` after Vite's bundled CSS via `transformIndexHtml` (`order: 'post'`) in `vite.config.ts` (or statically at the end of `index.html`) — never inject `<link>` via `document.createElement`/`document.getElementById` in React.
  - Set `color-scheme` on `<html>`, `overscroll-behavior: contain` on scroll panes/modals, `touch-action: pan-y` (or `none`) on custom drag/swipe surfaces, `font-variant-numeric: tabular-nums` on clocks/metrics, and `min-width: 0` on flex/grid text children. Reserve explicit flex/grid layout space for persistent headers so they never overlap clickable content.
  - List `transition-property` explicitly (`transform`, `opacity`) — **never** `transition: all`, `transition-all`, or property-less `transition: 150ms ease`. Under `@media (prefers-reduced-motion: reduce)`, use `transition: none !important; animation: none !important;` — **never** `transition-duration: 0.01ms !important;` (non-zero duration activates default `transition-property: all`). Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` or offscreen.
- **Multi-Screen Pagers, Swipes & Modal Isolation**:
  - Size horizontal tracks at `width: 100%` with `flex: 0 0 100%; min-width: 100%` panes shifted via compositor-only `transform: translate3d(-${index * 100}%, 0, 0)` (never mix `width: 200%` with `translateX(-100%)`). Support **both** Pointer Events (mouse/touch/pen) and deduplicated Touch Events, cache container width once on drag start (zero `getBoundingClientRect()`/`offsetWidth` reads in move handlers), set `draggable={false}` on images and suppress text selection while dragging, delay `setPointerCapture` until horizontal lock (`|dx| > 10–12px` and `|dx| > |dy|`) so taps/buttons aren't stolen, and commit at `~40–60px`.
  - Drive the same `activeScreen` state from both swipe gestures and labeled `<button type="button">` nav controls (`aria-current="page"`). Mark inactive screens `aria-hidden={!isActive}` and `inert={!isActive}` (React 19 boolean `inert`, never string `"false"`), plus `visibility: hidden` when idle off-screen so off-screen headings/dates never leak into active queries while the active screen drops `inert` immediately and stays clickable.
  - Isolate modal dialogs/lightboxes with native `<dialog>` (`.showModal()`) or a portal (`role="dialog"`, `aria-modal="true"`) that marks the underlying app shell `inert` + `aria-hidden="true"` while open, closes on `Escape`, and restores focus to the opener so background buttons earlier in DOM order never collide with dialog queries or clicks.
- **Frame Budget & List Performance**: Coalesce high-frequency stream bursts per animation frame (`requestAnimationFrame` with a `16ms` hidden-tab fallback) into a single `applyBatch` store call. Pre-parse numeric timestamps, pre-compute lowercase search text, and hoist `Intl.DateTimeFormat`/`Intl.NumberFormat` instances to module scope (never construct formatters or call `.toLocaleString()` per row in render). Apply `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on scrollable feed/list rows and `contain: layout style;` on scroll containers, render SVG series as a single `<path>` (avoiding hundreds of per-point `<circle>` nodes), and derive filtered lists from `useDeferredValue` so large-list renders and filter clicks stay well under the `50ms` Long Task budget even under 4x CPU throttling.
- **Accessibility, Semantics & Contrast**:
  - Guarantee WCAG AA computed contrast: **`>= 4.5:1`** for normal text (including filter buttons, status badges, and secondary labels) and **`>= 3.0:1`** for large text and UI/chart marks.
  - Use `<button type="button">` for all interactive actions (never `<div onClick>`), associate every `<input type="checkbox">`, `<input>`, and `<select>` with a visible `<label>` (`htmlFor`/`id` or wrapping `<label>`) or explicit `aria-label`, add `aria-label` on icon-only buttons, `role="toolbar"` on HUD/control toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, a single `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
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
  - **Streaming Boot & Empty-State Lifecycle**: For multi-widget dashboards, keep the top-level boot union to `loading` | `error` | `ready` (guarding initial `fetch` with `AbortController`, rendering a `role="alert"` error view with a Retry button, and reusing a module-level `Object.freeze({ status: 'ready' } as const)` singleton). Render unmistakable, human-readable empty-state copy (e.g., `"No events scheduled"`, `"No items available"`—never a blank list, bare dash, or omitted widget) **inside** individual collection widgets whenever their arrays are empty (`items.length === 0`) instead of replacing the whole page with an empty screen. Open the live stream once initial hydration resolves (even when collections are empty), do not tear down and reopen the stream on empty-to-populated transitions, and preserve last known good data during transient reconnects while updating connection status.
  - **Selector Discipline**: Use top-level `Object.freeze(...)` fallbacks for missing keyed lookups (`useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)`), wrap multi-field selectors in `useShallow` from `'zustand/react/shallow'`, select primitive `s.view.status` in layout shells rather than mutable data maps, and read non-rendered state or store actions inside callbacks via `store.getState()`.
  - **Large-List Rendering Discipline**: Keep scrollable feed/table rows shallow and style-cheap (avoid per-row `backdrop-filter` or multi-layer shadows), set `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on list items and `contain: layout style;` on scroll containers, and keep filter buttons/search inputs urgently responsive while driving filtered list rendering with `useDeferredValue`.
  - **Verification**: Verify full-tree sibling isolation in Vitest (`@testing-library/react` + `React.Profiler`) by mounting the app shell, firing a multi-event burst on one key, and asserting that the targeted widget commits at most once while untouched sibling widgets commit **0** additional times.
- **Component & Hook Decomposition (`< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **Declarative JSX & Build-Time Head Assets**: Render all UI declaratively via React state, props, `data-*` attributes, and React event handlers—zero `document.getElementById`, `document.createElement`, `appendChild`, `.innerHTML`/`.textContent`/`.style` mutations, or manual DOM `addEventListener` wiring (configure favicons and external override `<link rel="stylesheet">` tags in `index.html` or `vite.config.ts`, never via imperative DOM calls in React).
  - **Single-Responsibility Hooks (`use*`)**: Isolate external browser/media `ref` sync (`useWebRTCStream`, `useHlsStream`), `AbortController` fetching, inactivity/HUD auto-fade timers, precision-matched boundary timers (minute-aligned `setTimeout` for `HH:MM` clocks; `useDocumentVisible()`-gated 1Hz ticks only when visibly displaying seconds or active playback progress), and dual pointer/touch gestures into focused hooks. Keep pure API, geometry, and date utilities in standalone `.ts` modules.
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
3. **Exhaustive State, Network & Interaction Verification**: Confirm cold boot emits **zero console errors** and **zero HTTP `>= 400` responses** (including `/favicon.ico`). Verify all reachable states (`loading`, `empty` with clear copy, `error` + Retry, `ready` + live updates, `overflow`) across target viewports. On multi-screen pagers, test switching via **both** nav buttons and horizontal drag/swipe (active screen drops `inert`, controls are clickable without header/backdrop obstruction, inactive text is hidden) plus modal open/cycle/close (`Escape` + focus return). Emulate `prefers-reduced-motion: reduce` (zero `transition-property: all`), verify hidden-tab pausing and idle soak hygiene (zero `<= 1500ms` `setInterval` wakes or React commits on minute-only views), and check 100+ row lists and swipes under 4x CPU throttling (`Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })`: zero `> 50ms` Long Tasks or forced reflows). Before claiming any UI is live, verify interactive flows, mobile viewport, `401`/unauthenticated state, and page reload in a live browser.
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
2. **`vite.config.ts`**: Configures `babel-plugin-react-compiler`.
3. **Type & Boundary Safety**: Zero explicit `any` (`: any`, `any[]`, `Record<string, any>`), zero unsafe `.json()`/`JSON.parse()` `as` casts or typed direct assignments (narrow `unknown` via runtime type guards or Zod, tolerant of optional/extra fields and dropping individual bad items/frames cleanly), zero `VITE_*` client secrets, and discriminated union boot/view states instead of separate `isLoading`/`error`/`data` booleans.
4. **Head, Isolation, Timers & Interaction**: Valid favicon in `index.html` (zero `/favicon.ico` 404); `@layer` + Vite `transformIndexHtml` for external override stylesheets (zero imperative `document.createElement`/`getElementById`); atomic Zustand selectors; minute-boundary `setTimeout` for `HH:MM` clocks (zero idle 1Hz `setInterval` ticks/commits); frame-coalesced `applyBatch`; hoisted `Intl` + `content-visibility: auto` + `useDeferredValue`; labeled form controls and clear empty states; dual pointer/touch swipe pagers (zero per-move layout reads, `inert` cleared on active screen, background isolated behind modals); and `transition: none !important; animation: none !important;` under reduced motion.
5. **Code Splitting**: Heavy secondary views, tabs, drawers, modals, and inspectors use `React.lazy(() => import(...))` + `<Suspense>`, producing `>= 2` JS chunks in `dist/assets/`.
6. **Checks (Run After Final Edit)**: Re-run `npx tsc --noEmit && npm run build && npm test` (including `React.Profiler` sibling-isolation tests) **after the very last code edit**, plus live HTTP browser checks (zero 404/console errors, error/retry, empty states, nav/swipe clickability, modal isolation, reduced motion, and 4x CPU throttled swipe/soak checks).

## Avoid

- Do not claim a visible UI change is complete without HTTP rendering, cropped screenshot + `read_file` vision self-read, and Discord attachment, or claim a UI is live without interactive, mobile, `401`, and reload browser checks.
- Do not use native blocking dialogs (`window.prompt`/`alert`/`confirm`), internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions), `sessionStorage`-only server state, `file://` URLs, fixed `sleep` waits, or broad `pkill`/`killall` (use `preview_server.py stop`).
- Do not omit `<link rel="icon">` / a valid favicon (causing `/favicon.ico` 404s) or inject override `<link rel="stylesheet">` tags via `document.createElement`/`document.getElementById` in React.
- Do not run 1Hz (`1000ms`) `setInterval` polling for minute-resolution (`HH:MM`) clocks, emit fresh `Date` objects on no-op ticks, trigger unrelated sibling re-renders, embed mutable streaming slices inside top-level `view`, subscribe parents to mutable keyed maps, or render blank/ambiguous empty collection states.
- Do not leave background content non-inert behind open modals, leave inactive carousel screens visible to DOM queries, overlay fixed headers over clickable controls, call `setPointerCapture` before horizontal lock, or read layout geometry (`getBoundingClientRect`/`offsetWidth`) in move handlers.
- Do not use `transition: all`/`transition-all`, property-less `transition: 150ms ease`, `transition-duration: 0.01ms !important;` reduced-motion resets, `<div onClick>`, unlabeled checkboxes/inputs, or astral emoji icons.
- Do not instantiate `Intl.*Format` or call `.toLocaleString()`/`Date.parse()` inside repeating list renders, render 100+ items synchronously without `content-visibility: auto` + `useDeferredValue`, read/mutate `ref.current` during render, or store render state in `useRef`.
- Do not use `any`, unsafe `res.json() as T` / `JSON.parse(...) as T` casts, separate `isLoading`/`error`/`data` booleans, sequential fetch waterfalls, secrets in `VITE_*`, legacy imperative DOM/OOP controller classes, or modules exceeding `400–500` LOC (hard ceiling `1,500` LOC).
