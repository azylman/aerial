---
name: frontend-design
description: Use when building, modifying, styling, or verifying frontend UI components, React applications, Vite projects, kiosk displays, web dashboards, or data visualization charts.
---

# React-First Frontend Design, Preview Server & Visual Verification

## 1. React-First Architecture, Zustand State Management & Render Discipline

- **Default Stack**: Build all new UI, widgets, and dashboards in **Vite + React 19 + TypeScript (strict) + Zustand v5 + Vitest** with `babel-plugin-react-compiler` (`reactCompilerPreset()` + `@rolldown/plugin-babel` in `@vitejs/plugin-react` v6) (`npm run dev`, `npm run build`, `npm test`). Never introduce legacy imperative DOM templates for new features.
- **When to Use Zustand v5 (`zustand`)**:
  - **Use Zustand** when state is **push-driven from outside React** (Server-Sent Events / `EventSource`, WebSockets, media/hardware callbacks, or background timers) that must read and update state directly via `store.getState()`, or when **multiple independent components/widgets share client state** and updates must re-render strictly the affected subscriber without cascading across the tree.
  - **Use `useState` / `useReducer` instead** when state is strictly local to a single component or immediate child.
  - **Never use React `Context` for live or multi-slice state**: mutating any field in a `Context` value re-renders every consumer under the provider, breaking 60fps frame budgets.
- **How to Use Zustand v5 Without Cascade Re-Renders**:
  - **Typed Store & External Ingestion**: Create the store with curried `create<Store>()((set, get) => ({ ... }))`. Ingest external stream batches via `store.getState().applyEvents(batch)`, computing a minimal diff patch and omitting unchanged slices/keys so existing object references stay intact.
  - **Narrow Selector Hooks & `useShallow`**: Export dedicated hooks that select the smallest possible slice:
    - Keyed entity lookup: `useStore((s) => s.widgets[id] ?? EMPTY_WIDGET)` using a top-level `Object.freeze(...)` fallback so missing entries never allocate a fresh object reference per render.
    - Multi-field slice lookup: wrap object/array selectors in `useShallow` from `'zustand/react/shallow'` (e.g., `useStore(useShallow((s) => s.header))`).
    - Never call bare `useStore()` without a selector, which subscribes the component to the entire store.
  - **Render-Isolation Verification**: Verify in Vitest (`@testing-library/react`) that dispatching a store update for one widget/slice re-renders only that subscriber and leaves sibling components at zero additional renders.
- **Idiomatic Component & Hook Decomposition (Target `< 400–500` LOC per file, hard ceiling `<= 1,500` LOC)**:
  - **No Imperative OOP Controller Classes**: Never author or port vanilla-JS OOP controller classes (e.g., `class VideoPlayerManager`, `class VideoHUDController`) into React, and never mechanically slice imperative classes into smaller files.
  - **Declarative JSX & Presentational Sub-Components**: Render DOM elements (`<video>`, `<img>`, inline `<svg>` icons, buttons, progress bars, sliders, modals) declaratively via React state, props, `data-*` attributes (e.g., `data-swapped={isSwapped}` for zero-reparenting PiP swapping), and React event handlers (`onClick`, `onPointerDown` / `onPointerMove` / `onPointerUp`, `onChange`) subscribed to narrow Zustand selectors—zero `document.getElementById`, `document.createElement`, `container.appendChild`, `.innerHTML` / `.textContent` / `.style` mutations, or manual `addEventListener` wiring.
  - **Single-Responsibility Custom Hooks (`use*`)**:
    - **External System Hooks (`useEffect` + `ref`)**: Use `useEffect` strictly to synchronize a React `ref` (`videoRef.current`) with external browser/media APIs (e.g., `RTCPeerConnection` WHEP negotiation/ICE backoff in `useWebRTCStream`, `Hls.js` in `useHlsStream`) and report connection or declarative protocol fallback state (`webrtc` -> `hls` -> `mjpeg`) back to React.
    - **Focused Lifecycle, Timer & Data Hooks**: Isolate each concern into a single-responsibility hook—such as `AbortController` fetching + LRU range caching (`useCalendarRangeData`), inactivity auto-reset timers (`useInactivityReset`), HUD auto-fade timers (`useHudAutoFade`), 1Hz progress interpolation gated by visibility + `useDocumentVisible()` (`useStreamProgress`), throttled slider cooldowns (`useVolumeSlider`), and pointer gesture forwarding (`useTouchForwarding`).
  - **Stateless API, Math & Feature-Colocated Modules**: Keep pure async HTTP functions (`api.ts`), coordinate/geometry math (`coordinates.ts` / `getNormalizedVideoCoordinates`), and pure types/date utilities (`types.ts`, `dateUtils.ts`) in standalone `.ts` modules with zero DOM coupling, colocated inside the feature directory (`video/`, `widgets/<feature>/`).
- **React 19 & Render-Performance Discipline**:
  - **React Compiler Auto-Memoization & Leaf-Component Hook Colocation**: Require `babel-plugin-react-compiler` (`plugins: [react(), babel({ presets: [reactCompilerPreset()] })]`) in `vite.config.ts` so components, derived `.filter()`/`.map()` arrays, and event callbacks are auto-memoized at build time without manual `React.memo`/`useMemo`/`useCallback` boilerplate; colocate fast-ticking hooks (`useStreamProgress`, live clocks, active drag/hover state) and narrow Zustand selectors inside the smallest leaf component that renders the changing DOM node so parent containers and heavy sibling grids never wake up on child ticks; and obey strict Rules of React purity (never mutate props, state, or hook arguments during render, and always use stable `key={item.id}` instead of array index on dynamic lists) so the compiler never bails out.
  - **No Derived State or Interaction Logic in `useEffect`**: Compute derived values directly during render instead of `useEffect(() => setX(...), [y])`, and run user-triggered side effects inside event handlers (`onClick`, `onPointerUp`) rather than effects watching state flags.
  - **Transient Refs, Callback Reads & Zero Render-Time Ref Mutations**: Never read or mutate `ref.current` during render (violating the Rules of React and causing the React Compiler to bail out); store high-frequency transient values (pointer drag deltas, frame timestamps, slider cooldowns) in `useRef` strictly for imperative callback handling outside render, and keep visual UI state strictly in `useState` or Zustand selectors. Read store state inside callbacks via `store.getState()` rather than subscribing the component when that slice is not rendered in JSX.
  - **No Inline Component Definitions, Static JSX Hoisting & Primitive Effect Deps**: Never declare components inside another component's body (which remounts the DOM subtree every render), hoist static JSX/SVG constants to module scope, and depend on primitive values (`id`, `status`, `count`) in hook dependency arrays rather than unstable object references.
  - **React 19 Idioms, Explicit Variants & Safe Conditionals**: Pass `ref` as a standard prop (never `forwardRef`), prefer explicit variant components or compound children over boolean mode-flag proliferation, and use ternaries (`count > 0 ? <Badge /> : null`) instead of `count && <Badge />` so `0` never renders as a text node.
- **Offscreen, Touch, CSS & Kiosk Ergonomics**:
  - **Offscreen & Hidden-Tab Hygiene**: Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is true or inside offscreen carousel neighbour panes.
  - **Explicit `touch-action` & Inline `<svg>` Icons**: Set explicit `touch-action: none` (or `pan-y`) on custom `onPointerDown` / `onPointerMove` drag/swipe surfaces so Chromium never hijacks gestures with `pointercancel`, and use inline `<svg>` icons instead of `U+1Fxxx` astral emoji for UI chrome so minimal kiosk hosts without color-emoji fonts never render `▯` tofu boxes.
  - **Tabular Numbers & Flex Truncation (`web-design-guidelines`)**: Apply `font-variant-numeric: tabular-nums` to live clocks, timers, progress bars, and metric cards so ticking digits never cause horizontal layout jitter, and set `min-width: 0` on flex/grid children containing text so `text-overflow: ellipsis` or `line-clamp` truncates cleanly instead of blowing out card/column bounds.
  - **Compositor-Only Transitions, Scroll Containment & Dark Root**: Animate strictly `transform` and `opacity` (never `transition: all`—list properties explicitly and honor `prefers-reduced-motion`), set `overscroll-behavior: contain` on modals and scrollable inner panes so momentum never chains to the parent viewport, and set `color-scheme: dark` on `<html>`.
  - **Semantic Interactive Controls**: Use `<button type="button">` for actions (never `<div onClick>`) and require `aria-label` on icon-only HUD/toolbar buttons so Playwright and accessibility trees target them deterministically.
  - **React 19.3+ View Transitions (`<ViewTransition>`)**: When using React `>= 19.3` for shared-element morphs (`name`), directional navigation (`addTransitionType`), or Suspense/state enter-exit animations, read [references/view-transitions.md](references/view-transitions.md).
  - **PWA Ergonomics**: Design mobile-first and touch-optimized (finger-tracking swipe, pinch/pan, `viewport-fit=cover`, and theme-color metadata).

## 2. One-Command Process-Group Preview Server

Invoke the bundled preview server via `python3` (run relative to the `frontend-design` skill directory):

```bash
URL=$(python3 scripts/preview_server.py serve ./web/ui)
python3 scripts/preview_server.py list
python3 scripts/preview_server.py stop --all
python3 scripts/preview_server.py selftest
```

Runs each server in an isolated `os.setsid` process group, polls HTTP readiness instead of sleeping, prints strictly the URL to `stdout` (diagnostics on `stderr`), and tears down the exact `pgid`.

## 3. Mandatory Cropped Screenshot & Vision Self-Read Gate

**Rule**: No visible UI change is complete until screenshotted over live HTTP, inspected via vision, and posted in the PR body or Discord channel.

1. **Serve Over HTTP**: Point Playwright, raw CDP, or browser tools at the URL from `preview_server.py serve` — never `file://`. Use an isolated browser context.
2. **Target Viewport & Crop**: Shoot at target device resolution/DPR (e.g., `1920x1080` kiosk or mobile viewport) and crop to the modified element (`locator.screenshot()` or CDP `clip`). Save under `/tmp/` or `scratch/` for Discord multipart attachments.
3. **Exhaustive State & Animation Verification**: Verify all reachable component states (`loading`, `empty`, `error`, and `overflow` / long-text bounds) across target viewports, and capture `before`, `mid`, and `after` frames plus frame timing (`long_task_during_swipes`, zero >50ms long tasks or forced reflows mid-gesture) for animations.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file` before posting. Clipping, overflow, wrapping, or broken states are blocking defects.

## 4. Chart & Dashboard Design Method

- **Question-First Form**: Pick form from the question first — *change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), or *headline metric* (stat card).
- **Warm Stone & Ink Palette & Contrast**: Use `#f6f5f1` / `#ffffff` backgrounds, `#141413` / `#575652` text, and `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents. Verify WCAG contrast (`>=4.5` text, `>=3.0` marks, run relative to the `frontend-design` skill directory):
  ```bash
  python3 scripts/preview_server.py contrast "#141413" "#f6f5f1" --min 4.5
  python3 scripts/preview_server.py contrast "#c2410c" "#f6f5f1" --min 3.0
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and hover/focus/tooltip rules once across all panels.

## Avoid

- Do not claim a visible UI change is complete without rendering over HTTP, capturing a cropped screenshot, inspecting it via `read_file` / `view_file`, and attaching it.
- Do not point headless browsers at `file://` URLs or use fixed `sleep` commands waiting for dev servers to boot.
- Do not run broad `pkill` or `killall` to stop local preview servers; always use `preview_server.py stop`.
- Do not allow unrelated components to re-render when a single widget's SSE data updates.
- Do not read or mutate `ref.current` during render or use `useRef` to store state that belongs in `useState`/Zustand.
- Do not port or wrap imperative OOP controller classes (`document.getElementById`, `document.createElement`, `.innerHTML`, manual `addEventListener`) inside React `.tsx` files, or let single modules exceed `400–500` LOC (hard ceiling `1,500` LOC).
