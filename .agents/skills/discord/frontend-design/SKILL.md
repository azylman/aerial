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
- **TypeScript & Vite Hygiene**: Enforce strict `tsconfig.json` (`noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`), zero `any` or unsafe boundary casts (`unknown` + type guards/Zod), discriminated async view states, parallel `Promise.all` + `React.lazy` code splitting, route-scoped lazy data loading (defer heavy secondary-tab payloads until their route opens; use lightweight metadata/count queries for persistent shell badges), and zero secrets in `VITE_*` — see [references/typescript-vite.md](references/typescript-vite.md).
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
- **Frame Budget, Virtualization & SVG Scale**: Coalesce stream bursts per frame (`requestAnimationFrame` + `16ms` hidden fallback) into one `applyBatch` call. Pre-parse timestamps, pre-compute lowercase search text, and module-hoist `Intl.*Format` instances. **Window/virtualize** large tables/feeds (hundreds to thousands of rows) rather than relying on `content-visibility: auto` alone, pairing `contain: layout style;` with `useDeferredValue` to stay under `50ms` Long Tasks under 4x CPU throttling. Render SVG chart series as a single `<path>`; for dense interactive SVG graphs, cull offscreen elements, **unmount** (never CSS-hide) zoomed-out edge `<text>` labels, and visibly highlight incident edges in a foreground layer (Section 2 & [references/typescript-vite.md](references/typescript-vite.md)).
- **Accessibility, Semantics & Contrast**:
  - Guarantee WCAG AA computed contrast: **`>= 4.5:1`** for normal text (including filter buttons, status badges/pills, and muted labels checked against their **actual composited background**, accounting for translucent `rgba` tints) and **`>= 3.0:1`** for large text and UI/chart marks.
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
  - **Minimal Diff Ingestion & Frame Coalescing**: Buffer SSE/WebSocket events and flush at most once per frame (`requestAnimationFrame`, `16ms` hidden fallback) via `store.getState().applyBatch(events)`, replacing only changed keys/slices so untouched entries and `view` stay referentially identical (`===`) and returning `state` unchanged on no-ops. Pre-parse timestamps and hoist `Intl` formatters so sorting/rendering stays under `50ms` Long Tasks.
  - **Streaming Boot & Empty-State Lifecycle**: For multi-widget dashboards, keep the top-level boot union to `loading` | `error` | `ready` (`AbortController` fetch, `role="alert"` error view with Retry, module-level `Object.freeze({ status: 'ready' } as const)` singleton). Render explicit, unmistakable empty-state messages **inside** empty collection widgets instead of blank containers or whole-page empty screens. Open the live stream once initial hydration resolves (even when empty), never tear down/reopen on empty-to-populated transitions, and preserve last known good data during reconnects while updating connection status.
  - **Selector Discipline**: Use top-level `Object.freeze(...)` fallbacks for missing keyed lookups (`useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)`), wrap multi-field selectors in `useShallow` from `'zustand/react/shallow'`, select primitive `s.view.status` in layout shells rather than mutable data maps, and read non-rendered state/actions inside callbacks via `store.getState()`.
  - **Large-List & Table Windowing**: Keep rows shallow/style-cheap (`contain: layout style;` on scroll containers). Use `content-visibility: auto; contain-intrinsic-size: auto <row-height>px;` for moderate lists, but **window/virtualize** large tables/feeds (hundreds to thousands of rows) so only the visible slice + overscan mounts (fixed row heights with spacers or `translateY`, `ResizeObserver` + non-zero headless fallback, rAF scroll updates, `aria-rowcount`/`aria-rowindex`, scroll-to-top on filter change, and `useDeferredValue`).
  - **Interactive SVG Graphs & Topologies**: Pan/zoom one `<g transform>` with `touch-action: none`, a cleanup-paired `{ passive: false }` `wheel` zoom listener on the SVG ref, and a small drag threshold before pointer capture so clicks select nodes reliably. Cull offscreen elements (preserving selected node + neighbors) and **unmount** dense edge `<text>` labels from JSX when zoomed out or offscreen (never CSS-hide with `opacity: 0`/`display: none`), showing labels only at legible zoom within the viewport or on incident edges. Stop click propagation on nodes, set `pointer-events: none` on decorative edge labels/markers, visibly **highlight** incident edges in a foreground `<g>` layer (distinct accent `stroke`, thicker `stroke-width`, full opacity, `data-highlighted="true"`) alongside dimming unrelated edges, and open a dismissible inspection drawer (`Escape` + close button) with metadata and navigable neighbor links.
  - **Verification**: Verify full-tree sibling isolation in Vitest (`@testing-library/react` + `React.Profiler`) by mounting the app shell, firing a multi-event burst on one key, and asserting that the targeted widget commits at most once while untouched sibling widgets commit **0** additional times.
- **Component & Hook Decomposition (`< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **Declarative JSX**: Render all UI declaratively via React state, props, `data-*` attributes, and React event handlers—zero `document.getElementById`, `document.createElement`, `appendChild`, `.innerHTML`/`.textContent`/`.style` mutations, or imperative element `addEventListener` wiring. Reserve global `window`/`document` subscriptions (`visibilitychange`, `keydown`, `matchMedia`, `online`/`offline`) and non-passive container listeners that React synthetic events cannot cancel (such as `{ passive: false }` `wheel` zoom on an interactive canvas ref) strictly for `useSyncExternalStore` or cleanup-paired `useEffect` hooks.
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
3. **Exhaustive State & Animation Verification**: Verify cold boot produces zero console errors, zero HTTP 404s (including `/favicon.ico`), and no eager downloads of unvisited secondary-tab datasets; verify all reachable states (`loading`, `empty`, `error` + Retry, `ready` + live updates, `overflow`) across target viewports; test interactions (pane switches, modals, keyboard nav, form controls, windowed row counts on large tables, graph pan/zoom/selection with foreground connected-edge highlights and unmounted zoomed-out labels); emulate `prefers-reduced-motion: reduce` (zero `transition-property: all`, disabled animations); verify hidden-tab pausing; and capture `before`/`mid`/`after` frames under 4x CPU throttling (CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })`: zero `> 50ms` Long Tasks or forced reflows). Before claiming any UI is live, run interactive, mobile viewport, `401`/unauthenticated, and page-reload verification in a live browser.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file` before posting. Clipping, overflow, wrapping, or broken states are blocking defects.

## 5. Chart & Dashboard Design Method

- **Question-First Form**: Pick form from the question first — *change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), or *headline metric* (stat card).
- **Palette & Contrast Verification**: Use high-contrast palettes in light mode (`#f6f5f1`/`#ffffff` surfaces, `#141413`/`#575652` text, `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents) and dark mode (`#0f172a`/`#1e293b` surfaces, `#f8fafc`/`#cbd5e1` text, high-luminance badge foregrounds like `#fca5a5` on `#3b1d24`, `#fde68a` on `#362b14`, `#86efac` on `#132f23`). Avoid mid-tone reds (`#ef4444`/`#f87171`) or dim grays over translucent dark pills (often `< 4.5:1`), and verify WCAG contrast (`>= 4.5` text, `>= 3.0` marks) against every element's **actual composited background**:
  ```bash
  python3 scripts/preview_server.py contrast "#141413" "#f6f5f1" --min 4.5
  python3 scripts/preview_server.py contrast "#fca5a5" "#3b1d24" --min 4.5
  python3 scripts/preview_server.py contrast "#c2410c" "#f6f5f1" --min 3.0
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and hover/focus/tooltip rules once across all panels.

## 6. Completion Gate (Verify Before Finishing)

Before finishing any Vite + React + TypeScript build, verify all six invariants:

1. **`tsconfig.json`**: Enables `strict: true`, `noUncheckedIndexedAccess: true`, `exactOptionalPropertyTypes: true`, `verbatimModuleSyntax: true`, and `moduleResolution: "bundler"`.
2. **`vite.config.ts`**: Configures `babel-plugin-react-compiler`.
3. **Type & Boundary Safety**: Zero explicit `any`, zero unsafe `.json()`/`JSON.parse()` `as` casts (narrow `unknown` via type guards/Zod, tolerant of optional/extra fields and dropping bad items cleanly), zero `VITE_*` secrets, and discriminated union async states instead of separate `isLoading`/`error`/`data` booleans.
4. **Render Isolation, Motion, Virtualization & SVG Scale**: Atomic per-key Zustand selectors, frame-coalesced `applyBatch` preserving referential identity of untouched slices and `view`, precision-matched boundary timers (zero sub-minute polling on minute-resolution views), hoisted `Intl` formatters + windowed/virtualized large tables + `useDeferredValue`, viewport-culled SVG graphs with unmounted zoomed-out edge `<text>` labels and foreground connected-edge highlighting, compositor-only transforms without move-handler layout reads, and `transition: none !important; animation: none !important;` under `prefers-reduced-motion: reduce`.
5. **Code Splitting, Lazy Data, Head & Accessibility Hygiene**: Heavy secondary views/tabs/drawers/modals use `React.lazy(() => import(...))` + `<Suspense>` (`>= 2` JS chunks in `dist/assets/`) and load heavy datasets lazily on route open (lightweight count/metadata queries for chrome badges); `index.html` includes `<link rel="icon">` (or `dist/favicon.ico`); offscreen panes and modal backgrounds are `inert`; every form control has an explicit accessible label; and every text/badge clears WCAG AA `>= 4.5:1` against its composited background.
6. **Checks**: Re-run `npx tsc --noEmit`, `npm run build`, `npm test` (including `React.Profiler` sibling-isolation tests), and live HTTP browser checks (cold-boot hygiene, error/retry, empty->live stream, reduced-motion, 4x CPU throttled Long Tasks) after the final code edit.

## Avoid

- Do not claim a UI change is complete without HTTP screenshots inspected via `read_file`/`view_file` and attached in Discord, or claim a UI is live without interactive, mobile, `401`, and reload live browser checks.
- Do not use native blocking dialogs (`window.prompt()`/`alert()`/`confirm()`), internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions) in user chrome, or `sessionStorage`-only persistence for server-recoverable state.
- Do not use `file://` URLs, fixed `sleep` waits for servers, or broad `pkill`/`killall` (always use `preview_server.py stop`).
- Do not allow unrelated components to re-render on single-widget updates/timers, run 1Hz `setInterval` for minute-resolution displays, embed mutable streaming slices in `view`, subscribe layout shells to mutable keyed maps, or hide the whole dashboard / skip opening live streams on empty collections.
- Do not use `transition: all`/`transition-all`, property-less `transition: 150ms ease`, `transition-duration: 0.01ms !important` in reduced-motion resets, `<div onClick>`, unlabeled inputs/checkboxes, or astral emoji icons.
- Do not leave offscreen panes or modal backgrounds interactive (missing `inert`), omit `<link rel="icon">`/`favicon.ico`, or inject override `<link>` stylesheets imperatively with `document.createElement`/`getElementById`.
- Do not call `Intl.*Format`/`.toLocaleString()`/`Date.parse()` in repeating row renders, read layout geometry in drag/move handlers, mount hundreds/thousands of table rows relying on `content-visibility: auto` alone without windowing, or eagerly fetch heavy secondary-tab payloads at root mount solely for a badge count.
- Do not mount dense SVG edge `<text>` labels unconditionally when zoomed out (or CSS-hide them), let pan capture or edge labels block node clicks, signal node selection solely by dimming unrelated edges without foreground connected-edge highlighting, or ship dark-mode status badges without verifying composited WCAG AA contrast.
- Do not read/mutate `ref.current` during render, use `useRef` for render state, use `any`/unsafe boundary casts, independent `isLoading`/`error`/`data` booleans, sequential fetch waterfalls, or `VITE_*` secrets.
- Do not keep legacy imperative OOP controller classes (`document.getElementById`, `document.createElement`, `.innerHTML`, imperative DOM `addEventListener` outside cleanup-paired `useEffect`/`useSyncExternalStore`), or let single modules exceed `400–500` LOC (hard ceiling `1,500` LOC).
