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
- **Zero-Cascade Render Isolation**: Store push-driven or shared state in Zustand v5 (`create<Store>()(...)`) and subscribe with atomic per-key selectors (`useStore((s) => s.items[id] ?? EMPTY_ITEM)` or `useShallow` for multi-field slices). Never call bare `useStore()`, never put live-updating state in React `Context`, never embed mutable streaming slices inside a top-level `view` object (reuse a frozen `READY_VIEW` singleton or select primitive `s.view.status`), and never subscribe a parent grid/layout component to a mutable keyed map (`s.items`) just to iterate keys—pass primitive keys from a static tuple or `useShallow` key list. Colocate local timers and interaction hooks (clocks, playback progress, drag/hover state) in leaf components so untouched siblings commit **0 times** during bursts or ticks. Match timer cadence to display precision: never run a sub-minute polling interval (such as a 1-second `setInterval`) for minute-resolution displays; schedule a single boundary-aligned `setTimeout` to the next unit boundary and resync on `visibilitychange`, reserving 1Hz intervals strictly for displays that render seconds or live playback timecodes.
- **PWA, Head, Touch & CSS Ergonomics**:
  - Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `<meta name="theme-color" content="...">`, and an explicit `<link rel="icon" href="data:image/svg+xml,..." />` (or static `public/favicon.ico`) in `index.html` so cold page loads never trigger a `/favicon.ico` 404.
  - Set `color-scheme` (e.g., `color-scheme: dark` or `light dark`) on `<html>`.
  - When supporting an external runtime override stylesheet, wrap built-in application rules in a CSS cascade layer (`@layer app { ... }`) so unlayered external overrides win regardless of specificity, and append the external `<link rel="stylesheet">` tag at the end of `<head>` via a Vite post-order `transformIndexHtml` plugin (`order: 'post'`) rather than injecting `<link>` elements imperatively in React.
  - Set `overscroll-behavior: contain` on scrollable panes, lists, and modals.
  - Set explicit `touch-action: none` (or `pan-y` for horizontal swipe surfaces with vertical inner scroll) on custom drag/swipe surfaces. For multi-pane horizontal swipe pagers, reserve header space in normal flex flow (never let a fixed header overlap interactive pane controls), size the flex track to `100%` of its `overflow: hidden` viewport with `flex: 0 0 100%` panes translated via compositor-only `translate3d`, cache container width once at gesture start (zero layout reads during move events), support both Pointer and Touch events with single-source deduplication, defer pointer capture until horizontal drag intent is confirmed so taps still reach nested buttons, and apply React 19 boolean `inert` + `aria-hidden` (plus `visibility: hidden` when idle after transitions) to offscreen panes.
  - Apply `font-variant-numeric: tabular-nums` to live clocks, timers, progress readouts, and KPI metrics, and `min-width: 0` on flex/grid text children so ellipsis truncation never overflows.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`) — **never** use `transition: all`, Tailwind `transition-all`, or property-less shorthand (`transition: 150ms ease`). Inside `@media (prefers-reduced-motion: reduce)`, disable motion with `transition: none !important; animation: none !important;` — **never** `*, *::before, *::after { transition-duration: 0.01ms !important; }`, because any non-zero duration activates the browser default `transition-property: all` on every DOM node.
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in offscreen panes.
- **Frame Budget & List Performance**: Coalesce high-frequency stream bursts per animation frame (`requestAnimationFrame` with a `16ms` hidden-tab fallback) into a single `applyBatch` store call. Pre-parse numeric timestamps, pre-compute lowercase search text, and hoist `Intl.DateTimeFormat`/`Intl.NumberFormat` instances to module scope (never construct formatters or call `.toLocaleString()` per row in render). Apply `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on scrollable feed/list rows and `contain: layout style;` on scroll containers, render SVG series as a single `<path>` (avoiding hundreds of per-point `<circle>` nodes), and derive filtered lists from `useDeferredValue` so large-list renders and filter clicks stay well under the `50ms` Long Task budget even under 4x CPU throttling.
- **Accessibility, Semantics & Contrast**:
  - Guarantee WCAG AA computed contrast: **`>= 4.5:1`** for normal text (including filter buttons, status badges, and secondary labels) and **`>= 3.0:1`** for large text and UI/chart marks.
  - Use `<button type="button">` for all interactive actions (never `<div onClick>`), `aria-label` on icon-only buttons, explicit `<label>` (via wrapping or matching `htmlFor`/`id`) or `aria-label` on every checkbox, toggle, and form input, `role="toolbar"` on HUD/control toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, a single `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - **Modal & Overlay Isolation**: Render modals with native `<dialog>` via `showModal()` or set React 19 boolean `inert` on the underlying app shell while an overlay is open so background controls cannot intercept focus, clicks, or accessible role queries. Support `Escape` dismissal and restore focus to the triggering control on close.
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
  - **Streaming Boot & Empty-State Lifecycle**: For multi-widget dashboards, keep the top-level boot union to `loading` | `error` | `ready` (guarding initial `fetch` with `AbortController`, rendering a `role="alert"` error view with a Retry button, and reusing a module-level `Object.freeze({ status: 'ready' } as const)` singleton). Render explicit, unmistakable empty-state messages (clearly stating that no items are present) **inside** individual collection widgets when their arrays are empty instead of leaving blank containers or replacing the whole page with an empty screen. Open the live stream once initial hydration resolves (even when collections are empty), do not tear down and reopen the stream on empty-to-populated transitions, and preserve last known good data during transient reconnects while updating connection status.
  - **Selector Discipline**: Use top-level `Object.freeze(...)` fallbacks for missing keyed lookups (`useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)`), wrap multi-field selectors in `useShallow` from `'zustand/react/shallow'`, select primitive `s.view.status` in layout shells rather than mutable data maps, and read non-rendered state or store actions inside callbacks via `store.getState()`.
  - **Large-List Rendering Discipline**: Keep scrollable feed/table rows shallow and style-cheap (avoid per-row `backdrop-filter` or multi-layer shadows), set `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` on list items and `contain: layout style;` on scroll containers, and keep filter buttons/search inputs urgently responsive while driving filtered list rendering with `useDeferredValue`.
  - **Verification**: Verify full-tree sibling isolation in Vitest (`@testing-library/react` + `React.Profiler`) by mounting the app shell, firing a multi-event burst on one key, and asserting that the targeted widget commits at most once while untouched sibling widgets commit **0** additional times.
- **Component & Hook Decomposition (`< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **Declarative JSX**: Render all UI declaratively via React state, props, `data-*` attributes, and React event handlers—zero `document.getElementById`, `document.createElement`, `appendChild`, `.innerHTML`/`.textContent`/`.style` mutations, or imperative element `addEventListener` wiring. Reserve global `window`/`document` subscriptions (`visibilitychange`, `keydown`, `matchMedia`, `online`/`offline`) strictly for `useSyncExternalStore` or cleanup-paired `useEffect` hooks.
  - **Single-Responsibility Hooks (`use*`)**: Isolate external browser/media `ref` sync (`useWebRTCStream`, `useHlsStream`), `AbortController` fetching, inactivity/HUD auto-fade timers, `useDocumentVisible()`-gated precision-matched timers (boundary-aligned `setTimeout` for minute-resolution displays; 1Hz only when rendering seconds), and dual Pointer/Touch gestures into focused hooks. Keep pure API, geometry, and date utilities in standalone `.ts` modules.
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
3. **Exhaustive State & Animation Verification**: Verify cold boot produces zero console errors and zero HTTP 404s (including `/favicon.ico`), verify all reachable component states (`loading`, `empty`, `error` + Retry recovery, `ready` + live updates, and `overflow` / long-text bounds) across target viewports, test interactive transitions (pane switches, modals, keyboard navigation, and form controls), emulate `prefers-reduced-motion: reduce` (confirming zero active elements with `transition-property: all` and disabled animations), verify hidden-tab timer/animation pausing, and capture `before`, `mid`, and `after` frames plus frame timing with realistic list sizes (100+ rows) under 4x CPU throttling (CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })`: zero `> 50ms` Long Tasks or forced reflows). Before claiming any UI is live, run interactive, mobile viewport, `401`/unauthenticated, and page-reload verification in a live browser.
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
4. **Render Isolation, Motion & Frame Budget**: Atomic per-key Zustand selectors (zero bare `useStore()` or parent-map subscriptions), frame-coalesced `applyBatch` preserving referential identity of untouched slices and `view`, precision-matched boundary timers (zero sub-minute polling intervals or idle React commits on minute-resolution views), hoisted `Intl` formatters + `content-visibility: auto` + `useDeferredValue` for large feeds, compositor-only transforms without move-handler layout reads, and `transition: none !important; animation: none !important;` under `prefers-reduced-motion: reduce` (zero `transition-property: all`).
5. **Code Splitting, Head & Accessibility Hygiene**: Heavy secondary views, tabs, drawers, modals, and inspectors use `React.lazy(() => import(...))` + `<Suspense>`, producing `>= 2` JS chunks in `dist/assets/`; `index.html` includes an explicit `<link rel="icon">` (or `dist/favicon.ico`) for zero cold-boot 404s; offscreen panes and backgrounds behind open modals are `inert`; and every form control has an explicit accessible label.
6. **Checks**: Re-run `npx tsc --noEmit`, `npm run build`, `npm test` (including full-tree `React.Profiler` sibling-isolation verification), and live HTTP browser checks (including cold-boot network hygiene, error/retry, empty->live stream, reduced-motion, and 4x CPU throttled Long Task checks) after the final code edit so all checks pass cleanly.

## Avoid

- Do not claim a visible UI change is complete without rendering over HTTP, capturing a cropped screenshot, inspecting it via `read_file` / `view_file`, and attaching it directly in the Discord reply, or claim a UI is live without interactive, mobile, `401`, and reload live browser verification.
- Do not use native blocking dialogs (`window.prompt()`, `window.alert()`, `window.confirm()`), internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions) in user-facing chrome, or `sessionStorage`-only persistence for server-recoverable state.
- Do not point headless browsers at `file://` URLs or use fixed `sleep` commands waiting for dev servers to boot.
- Do not run broad `pkill` or `killall` to stop local preview servers; always use `preview_server.py stop`.
- Do not allow unrelated components to re-render when a single widget's SSE data or local timer updates, run a 1-second `setInterval` for minute-resolution displays, embed mutable streaming slices inside a top-level `view` object, subscribe parent layout components to mutable keyed maps, or hide the whole dashboard / skip opening live streams when collections are empty.
- Do not use `transition: all` / `transition-all`, property-less `transition: 150ms ease`, `*, *::before, *::after { transition-duration: 0.01ms !important; }` in reduced-motion resets, `<div onClick>`, unlabeled checkboxes/inputs, or astral emoji icons in UI chrome.
- Do not leave offscreen panes or background shells interactive behind open modals (missing `inert`), omit `<link rel="icon">` / `favicon.ico`, or inject override `<link>` stylesheets imperatively with `document.createElement` / `document.getElementById`.
- Do not instantiate `Intl.*Format` or call `.toLocaleString()` / `Date.parse()` sort comparators inside repeating list renders, read layout geometry (`offsetWidth`/`getBoundingClientRect`) inside drag/move handlers, or render 100+ scrollable items synchronously without `content-visibility: auto` and `useDeferredValue`.
- Do not read or mutate `ref.current` during render or use `useRef` to store state that belongs in `useState`/Zustand.
- Do not use `any`, unsafe `res.json() as T` / `JSON.parse(...) as T` boundary casts, independent `isLoading`/`error`/`data` booleans, sequential fetch waterfalls, or secrets in `VITE_*` env vars.
- Do not port, wrap, or leave behind legacy imperative OOP controller classes (`document.getElementById`, `document.createElement`, `.innerHTML`, imperative element `addEventListener`), or let single modules exceed `400–500` LOC (hard ceiling `1,500` LOC).
