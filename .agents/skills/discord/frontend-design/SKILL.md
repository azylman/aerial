---
name: frontend-design
description: >-
  TRIGGER — read FIRST when building, implementing, refactoring, migrating,
  styling, optimizing, or verifying any web frontend, React or Vite application,
  TypeScript UI, console, operations feed, management UI, real-time operations
  or live telemetry dashboard, SSE/WebSocket streaming UI, legacy imperative
  DOM/OOP JavaScript UI rewrite, media/HUD control panel, kiosk display,
  analytics workbench, interactive web UI or live React/SVG dashboard, or
  when pitching visual mockups, UI/layout/palette/theme proposals, redesigns,
  or interactive preview comparisons — load this skill before writing code even
  if you have already started exploring the workspace.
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

### 1.2 Two-Tier Hydration, Code Splitting & Async States
- **Two-Tier Hydration Strategy** (fast cold boot, instant swipe landing, deferred modal chunks):
  - **Tier 1 — Adjacent/offscreen pager panes**: Hydrate only the active initial pane upfront with zero heavy secondary-route data fetches at boot. Warm adjacent panes in the background **post-load** via `requestIdleCallback` (with a `setTimeout` fallback, cancelled on unmount), keeping inactive panes `inert`, `aria-hidden="true"`, and `visibility: hidden` while idle so horizontal swipes land with immediate paint and zero `<Suspense>`/loading flash. Gate heavy secondary-pane data fetches on `isActive` so cold-boot network hygiene stays clean.
  - **Tier 2 — Rarely-opened modals, layout editors & drawers**: Wrap in `React.lazy(() => import(...))` + `<Suspense>` gated strictly on `isOpen` so deferred `.js` chunks (`>= 2` in `dist/assets/`) load only when opened. Never statically import runtime values from lazy targets into the entry bundle (use `import type` or a shared `.ts` module), and never preload Tier 2 chunks on mount.
- **Route-Scoped Lazy Data Loading**: Fetch independent active-view resources concurrently with `Promise.all` / `Promise.allSettled`. Defer heavy secondary-tab datasets (galleries, tables, logs, topologies) until route/pane activation, caching across switches; use lightweight summary/count queries (`?limit=0`) for shell chrome badges.
- **Discriminated Async States & Effect-Safe Cancellation**: Model async views as tagged unions (`loading` | `error` | `ready`, plus `empty` for single-query views) with `AbortController` and a `role="alert"` error view + Retry. **Never** list a fetch's own `status` inside the dependency array of a `useEffect` that aborts its `AbortController` on cleanup (`idle -> loading` self-aborts the request).
- **Domain Empty States & Live Streams**: When a collection has `length === 0`, render clear domain wording (e.g., `"No events scheduled today"`, `"No photos available"`) **inside** the widget—never a blank box, dash, or whole-page replacement. For streaming dashboards, keep the top-level boot union to `loading` | `error` | `ready` (`Object.freeze({ status: 'ready' } as const)`), open the stream once hydration resolves (even when empty), never reopen on empty-to-populated transitions, and preserve last known good data during reconnects.

### 1.3 State Architecture, Render Isolation & Timers
- **Zustand v5 vs. Local State**: Use Zustand v5 (`create<Store>()(...)`) for push-driven state (SSE, WebSockets, media callbacks, timers) updated via `store.getState()`, or state shared across independent widgets. Use `useState` / `useReducer` for component-local state.
- **Minimal Diff Ingestion**: Coalesce stream bursts per frame (`requestAnimationFrame` + `16ms` hidden fallback) into one `store.getState().applyBatch(events)` call; replace only changed keys/slices and return `state` unchanged on no-ops so untouched entries and `view` stay referentially identical (`===`).
- **Atomic Selectors & Zero-Cascade Isolation**: Subscribe per-key with module-level `Object.freeze(...)` fallbacks (`useStore((s) => s.items[id] ?? EMPTY_ITEM)`) or `useShallow` (`'zustand/react/shallow'`). Never call bare `useStore()`, put live state in React `Context`, embed mutable streaming slices inside `view`, or subscribe a parent layout/grid to a mutable keyed map just to iterate keys. Colocate local timers and interaction hooks in leaf components so untouched siblings commit **0** times (verify with `React.Profiler`).
- **Precision-Matched Boundary Timers**: Never run a 1Hz `setInterval` for minute-resolution displays. Use `useSyncExternalStore` on `document.hidden` (`useDocumentVisible`) with a single boundary-aligned `setTimeout`, pausing when hidden and resyncing on `visibilitychange`. Reserve 1Hz intervals strictly for seconds or live playback timecodes.

### 1.4 Head, Override CSS, Motion & Accessibility
- **PWA & Head**: Include `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`, `color-scheme` on `<html>`, and an explicit `<link rel="icon" href="data:image/svg+xml,..." />` (or `public/favicon.ico`) to prevent `/favicon.ico` 404s. Hardcoded `<meta name="theme-color">` tags and inline `<style>` blocks are forbidden in HTML entrypoints (the theme runtime creates and updates `theme-color` dynamically).
- **External Override CSS**: Wrap bundled CSS in `@layer app { ... }` so unlayered overrides win regardless of specificity, and append the override `<link rel="stylesheet">` via Vite `transformIndexHtml` (`order: 'post'`)—never inject `<link>` tags imperatively in React.
- **CSS Ergonomics & Reduced Motion**:
  - Set `overscroll-behavior: contain` on scrollable panes/lists/modals, `font-variant-numeric: tabular-nums` on clocks/timers/KPIs, and `min-width: 0` on flex/grid text children for ellipsis truncation.
  - List `transition-property` explicitly (compositor-only `transform`, `opacity`)—never `transition: all`, `transition-all`, or property-less `transition: 150ms ease`.
  - Under `@media (prefers-reduced-motion: reduce)`, use `transition: none !important; animation: none !important;`—never `transition-duration: 0.01ms !important` (activates `transition-property: all`).
  - Pause infinite CSS animations (`animation-play-state: paused`) and recurring timers when `document.hidden` is `true` or in offscreen panes.
- **Semantics, Contrast & Overlay Isolation**:
  - Meet WCAG AA against each element's **composited background** (incl. translucent `rgba` tints): **`>= 4.5:1`** normal text/badges/pills, **`>= 3.0:1`** large text and UI/chart marks.
  - Use `<button type="button">` (never `<div onClick>`), native `<button type="button" aria-current={isActive ? 'page' : undefined}>` inside `<nav>` (not `role="tab"`), `aria-label` on icon-only buttons, explicit `<label>`/`aria-label` on every input/toggle/checkbox, `role="toolbar"` on toolbars, `role="img"` + `<title>`/`aria-label` on informative `<svg>` charts, one `<h1>` per page, and inline `<svg>` icons (zero `U+1Fxxx` astral emoji).
  - **Blocking vs. Modeless Overlays**: Render blocking modals/lightboxes outside transformed ancestors via `<dialog>.showModal()` or `createPortal(..., document.body)`, setting `inert` on the app shell (capture trigger before `inert` for focus restore) with `Escape` dismissal. Keep non-modal side drawers/inspectors strictly **modeless**—never set `inert` on the canvas, table, or app shell when an inspector drawer is open, so users can select another item directly—with `Escape` + close button and focus restore.

### 1.5 Swipe Pagers, Large Tables & Interactive SVG
- **Horizontal Swipe Pagers**:
  - Keep `<header>` and `<nav>` outside the swipe container in normal flex flow; attach swipe handlers to the pager viewport below `<header>` with `touch-action: pan-y` (`none` for 2D drags). Size the track to `width: 100%` inside `overflow: hidden` with `flex: 0 0 100%; contain: layout style;` panes translated via `translate3d`.
  - Cache `viewportRef.current.clientWidth` **once** at gesture start (zero move-handler layout reads). Update `trackRef.current.style.transform` inside one coalesced `requestAnimationFrame` callback (zero per-move `setState`). On release/cancel, `cancelAnimationFrame` and restore/clear inline `style.transform` (essential for snap-back to unchanged index), committing active index once on release.
  - Deduplicate Pointer/Touch via an active-source ref (`'pointer' | 'touch' | null`, plus post-`touchend` mouse guard): never ignore `pointerType === 'touch'`, never abort on `e.buttons === 0`, defer `setPointerCapture` past ~10–12px, and wrap `setPointerCapture`/`releasePointerCapture` in `try/catch`.
  - Clear `inert`, `aria-hidden`, and `visibility: hidden` immediately on activation; apply idle `visibility: hidden` to inactive panes post-transition (with cleared fallback timer and immediate settle under reduced motion).
  - Render above-the-fold gallery thumbnails eagerly (`loading={index < 8 ? 'eager' : 'lazy'}`) and off-fold items lazily; never put `content-visibility: auto` on cards with lazy images inside transformed panes.
- **Large-Table Windowing**:
  - Always **window/virtualize** large tables/feeds (visible slice + overscan, fixed row heights + spacers/`translateY`, `contain: layout style;`, `ResizeObserver` + non-zero headless fallback, rAF scroll updates, reset scroll on filter change, pre-indexed search + `useDeferredValue`) to stay `< 50ms` Long Tasks under 4x CPU throttle.
  - **Never mount all rows with `content-visibility: auto`** (even for find-in-page or DOM row-count checks—it still pays full DOM and React reconciliation cost); expose cardinality via `aria-rowcount`/`aria-rowindex`, match/total count, and client-side search.
- **Interactive SVG Charts & Topologies**:
  - **Camera Pan/Zoom**: Single `<path>` per chart series. For dense graphs, pan/zoom one `<g transform>` (`touch-action: none`, cleanup-paired `{ passive: false }` `wheel` zoom toward cursor, drag threshold before `try/catch` capture, suppress background click-clear after a pan drag).
  - **O(1) Compound Background Edges**: Viewport culling removes zero elements at Fit-All zoom, so per-edge `<line>`/`<path>` elements create `O(N + E)` SVG DOM bloat. Batch all non-highlighted background edges into **two** compound `<path>` elements total—one for clipped shafts and one for arrowheads (memoized on `[edges, selectedNodeId]`; `marker-end` draws only at a path's final vertex)—excluding incident edges of `selectedNodeId`.
  - **Single-Shape Nodes & Unmounted Overview Labels**: Below the readable zoom threshold, render each non-selected node as **one** single shape (`<circle>`/`<rect>` with `role="button"`, `tabIndex={0}`, `aria-label`—never multi-shape wrappers) and **unmount** (never CSS-hide) **both** edge and non-selected node `<text>` labels. Never keep all labels mounted when zoomed out (they overlap illegibly and bloat SVG layout); mount `<text>` labels only when zoomed in (for culled in-view items) or for the selected node and incident edges, keeping overview SVG DOM strictly `O(N)` (`N` node shapes + 2 compound edge paths).
  - **Direct Per-`<path>` Edge Highlighting & Modeless Inspector**: Stop click propagation on nodes and set `pointer-events: none` on edge layers/labels/markers. Match **both** inbound (`e.target === selectedNodeId`) and outbound (`e.source === selectedNodeId`) edges with normalized string IDs (immune from culling), exclude them from background compound paths, and render each incident edge as a foreground `<path>` with `data-highlighted="true"`, `data-source`, `data-target`, and matching arrowhead. SVG presentation attributes (`stroke=`, `strokeWidth=`, `opacity=`, `fill=`) lose to **every** author CSS rule (including `path {}` and `svg path {}`), and CSS `opacity` does not inherit from `<g>`—apply `stroke`, `strokeWidth`, `opacity`, and `fill` directly on each `<path>` via inline `style={{ ... }}` (beats author rules, including unlayered non-`!important` `svg path` rules) or same-layer higher-specificity CSS selectors (e.g., `svg path.edge-highlighted[data-highlighted="true"]` and `svg path[data-dimmed="true"]`). Dim background compound `<path>` elements directly with `data-dimmed="true"` and reduced `opacity`. Keep the inspector drawer **modeless** (never set `inert` on the canvas).

### 1.6 React 19 Purity, Decomposition & User Chrome
- **Module Size & Declarative JSX**: Target `< 400–500` LOC (hard ceiling `<= 1,500` LOC) with single-responsibility `use*` hooks and pure `.ts` utilities. Render declaratively—zero `document.getElementById`/`createElement`/`appendChild`/`.innerHTML`/`.textContent` mutations or imperative listeners outside `useSyncExternalStore` / cleanup-paired `useEffect`. Reserve `.style.transform` ref writes strictly for rAF-coalesced continuous gestures.
- **React 19 Purity**: No prop/state/`ref.current` mutation during render; stable `key={item.id}`; derived values in render (not `useEffect(() => setX(...))`); no nested component declarations; hoist static JSX/SVG; `ref` as a normal prop (no `forwardRef`); ternaries over `count && <Badge />`. For React `>= 19.3` `<ViewTransition>`, read [references/view-transitions.md](references/view-transitions.md).
- **Zero-Reparenting & Legacy Cleanup**: Keep persistent `<video>`, `<canvas>`, `<iframe>` mounted in stable DOM slots (swap layout via `data-*` + CSS). Delete legacy imperative JS/DOM/OOP controller classes and files completely when migrating.
- **User Chrome & Wizards**: No `window.prompt()`/`alert()`/`confirm()`; no internal SRE jargon (`First-Boot`, `Day-2`, unlabeled readiness fractions); hydrate server-recoverable state from the API (never `sessionStorage`-only). Multi-step wizards: green checkmarks on completed/locked steps, auto-advance, explicit submit loading states.

## 2. Preview Service & Visual/Runtime Verification

**Gate**: No visible UI change is complete until screenshotted over live HTTP, inspected via vision (`read_file` / `view_file`), and attached in Discord (and PR body when applicable). When proposing UI, layout, palette, or theme options, visual redesigns, or interactive mockups for user review, also build and publish a live interactive preview from the real components (Section 2.1) and share its verified HTTP 200 OK `https://<public-host>/preview/<slug>/` link alongside the Discord screenshots by default—not only when asked.

1. **Serve Over HTTP**: Publish the built `dist/` bundle to `http://preview.aerial/api/v1/previews/<slug>` and point Playwright (`PLAYWRIGHT_CHROME_PATH=/usr/bin/google-chrome`), raw CDP, or browser tools at `http://preview.aerial/preview/<slug>/app/`—never `file://`. Clean up scratch verification slugs afterward via `DELETE http://preview.aerial/api/v1/previews/<slug>`. When a local mock HTTP/SSE fixture server is needed because the backend is absent, use Vite or Playwright's built-in `webServer`.
2. **Crop to Target**: Shoot at target viewport/DPR and crop (`locator.screenshot()` or CDP `clip`); save under `/tmp/` or `scratch/`.
3. **Runtime Audit**: Confirm zero console errors/404s (incl. `/favicon.ico`), zero eager secondary-route data fetches on cold boot, instant adjacent-pane paint with zero `<Suspense>`/loading flash after idle warming, and Tier 2 deferred `.js` chunk(s) fetched only when opened. Exercise `loading`, domain `empty`, `error` + Retry, `ready`/live updates, `overflow`, button + Pointer/Touch swipe, modals, keyboard nav, `prefers-reduced-motion: reduce`, hidden-tab pause, and `before`/`mid`/`after` frames under CDP `Emulation.setCPUThrottlingRate({ rate: 4 })` + `PerformanceObserver({ type: 'longtask' })` (`< 50ms` Long Tasks, no forced reflows). Assert large-table DOM rows stay bounded to the visible window + overscan; on fitted dense SVG graphs, assert compound background `<path>` batching (`O(N)` shapes) with zero zoomed-out `<text>` labels, and on node click assert the modeless inspector opens (canvas non-`inert`) with distinct computed `stroke`, `stroke-width`, and `opacity` on `path[data-highlighted="true"]` vs. dimmed background `path[data-dimmed="true"]` elements—even when a generic `svg path` rule is present. Before claiming a UI is live, verify interactive flows, mobile viewport, `401`, and reload.
4. **Vision Self-Read**: Inspect every screenshot via `read_file` / `view_file`; clipping, overflow, wrapping, or broken states block completion.

### 2.1 Publish Clickable Mockups

When proposing UI, layout, palette, or theme options, visual redesigns, or interactive mockups for user review, **build and publish a single-file interactive preview from the real production/Storybook components** (never hand-built standalone HTML from grepped content) and include its live link alongside Discord screenshots by default—not only when asked.

Mockups render in an opaque-origin sandboxed iframe, so subresource requests carry no cookies and fail behind Cloudflare Access. `services/preview` automatically inlines local JS, CSS, and font assets from the uploaded `dist/` tarball into `index.html` server-side—no `vite-plugin-singlefile` or manual Python inliner is needed (set Rollup `inlineDynamicImports: true` only when dynamic imports must collapse into the entry bundle). Publish with `base: './'` (idempotent: republishing the same slug atomically swaps the version and live-reloads open viewers):

```bash
npm run build && tar -czf - -C dist . | curl -fsS -X PUT --data-binary @- "http://preview.aerial/api/v1/previews/<slug>?title=<url-encoded-title>"
```

Verify HTTP 200 OK on `http://preview.aerial/api/v1/previews/<slug>` / `https://<public-host>/preview/<slug>/` after publishing. Published previews persist across pod rollouts on the `preview-data` PVC. Share the deployment's own live `https://<public-host>/preview/<slug>/` link (host supplied by the deployment config) alongside the Discord screenshots. The iframe has no `allow-same-origin`, so mockups cannot reach cookies or `/console/` APIs.

## 3. Chart & Dashboard Design Method

- **Question-First Form**: *change over time* (line/area), *category comparison* (bar), *part of a whole* (stacked bar), *headline metric* (stat card).
- **Palette & Contrast**: Light mode (`#f6f5f1`/`#ffffff` surfaces, `#141413`/`#575652` text, `#15803d`, `#c2410c`, `#b45309`, `#b91c1c` accents); dark mode (`#0f172a`/`#1e293b` surfaces, `#f8fafc`/`#cbd5e1` text, `#fca5a5` on `#3b1d24`, `#fde68a` on `#362b14`, `#86efac` on `#132f23`). Avoid dim grays or mid-tone reds on translucent dark pills. Verify every composited pair against WCAG 2.1 luminance ratios:
  ```bash
  node -e 'const lum=(h)=>[1,3,5].map(i=>parseInt(h.slice(i,i+2),16)/255).map(c=>c<=0.03928?c/12.92:((c+0.055)/1.055)**2.4).reduce((a,c,i)=>a+c*[0.2126,0.7152,0.0722][i],0); const [a,b,min=4.5]=process.argv.slice(1); const [l1,l2]=[lum(a),lum(b)].sort((x,y)=>y-x); const r=(l1+0.05)/(l2+0.05); console.log(`${r.toFixed(2)}:1 (min ${min})`); if(r<Number(min)) process.exit(1);' "#141413" "#f6f5f1" 4.5
  ```
- **Shared Tokens**: Lock stroke widths, label sizes, gridlines, legends, and tooltip/focus rules once across panels.

### Aesthetic Direction, Surface Modes & Microcopy

- **Surface Modes**: Match visual posture to the surface's job:
  - **Operate** (dashboards, consoles, tools): Prioritize restraint, familiar interaction patterns, crisp scan hierarchy, and state-rich semantics (loading, empty, error, stale, active).
  - **Read** (docs, guides, long-form views): Favor calm density, predictable navigation, and uninterrupted reading rhythm over chrome.
  - **Persuade** (landing, marketing, showcase pages): Commit to a clear visual point of view, intentional hierarchy, and purposeful focal contrast.
- **Anti-Slop Craft Floor**:
  - **Ban**: tracked ALL-CAPS eyebrows above headings, nested cards inside cards, double elevation (border + wide soft shadow on the same surface), decorative `01`/`02`/`03` markers on non-sequential content, and scattered section fade-up entrances.
  - **Require**: `65ch`–`75ch` prose measure on reading copy, `text-wrap: balance` on headings, trigger-anchored `transform-origin` on popovers/menus, and themed `::selection` / `caret-color` tokens.
- **Active-Voice UX Microcopy**:
  - Use plain user-facing terminology over internal jargon.
  - Write specific action CTAs (`"Save changes"`, `"Create schedule"` over `"Submit"`), and match action verbs to confirmation toasts (`"Save changes"` -> `"Changes saved"`).
  - Use the typographic ellipsis (`…`) on loading/pending states (`"Saving…"`, `"Loading…"`).
  - Make error and empty states actionable with a clear next step or recovery control (`Retry`, primary create action).

## 4. Completion Gate

Re-verify after the final edit:
1. `npx tsc --noEmit && npm run build` passes with strict `tsconfig.json` and `babel-plugin-react-compiler` (`1.1`).
2. `npm test` passes, incl. `React.Profiler` tests asserting **0** commits on untouched siblings (`1.3`).
3. Live HTTP cold boot: zero errors/404s, zero eager secondary-route data fetches, Tier 1 adjacent panes paint immediately after idle warming, Tier 2 modals/editors load deferred `.js` chunks only on open (`1.2`, `1.4`).
4. Resilience & scale: Postel's Law parsers, domain empty copy, boundary timers, strictly windowed large tables (never full-DOM `content-visibility: auto`), and dense SVG topologies verified in live DOM for compound-`<path>` background edges (`O(N)` overview shapes), unmounted zoomed-out node/edge `<text>` labels, per-`<path>` foreground highlight + dimmed background computed styles, and modeless inspectors (`1.1`–`1.5`, `2`).
5. Interaction & a11y: rAF swipe drags with release cleanup & Pointer/Touch dedup, `<dialog>`/portal modals, `prefers-reduced-motion: reduce`, labeled controls, composited WCAG AA (`1.4`, `1.5`).
6. Vision self-read of cropped HTTP screenshots (incl. 4x throttled transitions) inspected and attached (`2`). For UI, layout, palette, or theme proposals, redesigns, and mockups, also verify the published `/preview/<slug>/` link returns HTTP 200 OK and include it alongside the screenshots (`2.1`).

## 5. High-Risk Traps to Avoid

- `file://` URLs, fixed `sleep` waits, or broad `pkill`/`killall`.
- Over-strict boundary guards rejecting numeric IDs, `null`/omitted metadata, or non-ISO display timestamps.
- Strictly gating Tier 1 adjacent panes on `hasVisited` (causes swipe `<Suspense>` flash), eagerly fetching heavy secondary-route data at boot, preloading/statically importing runtime values from Tier 2 lazy modules, or listing fetch `status` inside an `AbortController` `useEffect` dependency array.
- 1Hz polling for minute-resolution views, parent subscriptions to mutable maps, `transition: all` / `0.01ms` reduced-motion hacks, `<div onClick>`, `role="tab"` on screen nav buttons, astral emoji, or `window.alert`/`confirm`/`prompt`.
- Per-move `setState`/layout reads, stale inline `style.transform` on swipe cancel/snap-back, ignoring `pointerType === 'touch'`, aborting on `e.buttons === 0`, unwrapped `setPointerCapture`, or `content-visibility: auto` on large tables or lazy-image gallery cards inside transformed panes.
- Full-DOM large tables rationalized with `content-visibility: auto`, per-edge background `<line>`/`<path>` elements (bypassed by Fit-All zoom), multi-shape zoomed-out nodes, mounted zoomed-out node or edge `<text>` labels, highlighting/dimming only on `<g>` wrappers or with SVG presentation attributes (which lose to any author CSS rule like `svg path {}`) instead of inline `style` or higher-specificity selectors directly on edge `<path>` elements, `inert` canvas behind non-modal inspectors, reparented media elements, render-time `ref.current` mutation, or retained legacy OOP DOM controllers.
- Tracked ALL-CAPS eyebrows above headings, nested cards, double elevation (border + wide soft shadow), non-sequence `01`/`02`/`03` markers, scattered fade-up entrances, generic `"Submit"` CTAs, mismatched action-to-toast verbs, or ASCII `...` instead of `…` in loading copy.
