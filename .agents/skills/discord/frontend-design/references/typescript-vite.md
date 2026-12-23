# TypeScript & Vite Hygiene

Strict TypeScript, runtime boundary validation, and Vite bundle discipline for React 19 frontends.

## 1. Strict `tsconfig.json` Compiler Baseline

```json
{
  "compilerOptions": {
    "strict": true,
    "noUncheckedIndexedAccess": true,
    "exactOptionalPropertyTypes": true,
    "verbatimModuleSyntax": true,
    "moduleResolution": "bundler",
    "noEmit": true
  }
}
```

- `noUncheckedIndexedAccess`: Forces `undefined` checks on `arr[i]` and `record[key]` lookups, preventing runtime crashes on sparse or empty payloads.
- `exactOptionalPropertyTypes`: Separates omitted optional props (`prop?: T`) from explicit `prop: T | undefined`, catching accidental `undefined` prop leaks.
- `verbatimModuleSyntax`: Requires `import type` / `export type` for type-only symbols so Vite/esbuild elides them cleanly without circular runtime imports.
- `moduleResolution: "bundler"` + `noEmit: true`: Aligns `tsc --noEmit` resolution with Vite's bundler pipeline while leaving emission to Vite.

## 2. Boundary Parsing & Zero Unsafe Casts

Ban `any`, `@ts-ignore`, and blind assertions (`await res.json() as Foo`, `JSON.parse(ev.data) as Bar`, `as unknown as T`) at HTTP, SSE, WebSocket, `localStorage`, and URL boundaries. Narrow `unknown` with runtime type guards or Zod schemas so malformed or drifted frames fail gracefully without crashing the UI:

```ts
function parseEventFrame(raw: string): MetricFrame | null {
  const parsed: unknown = JSON.parse(raw);
  if (typeof parsed !== 'object' || parsed === null || !('id' in parsed) || typeof parsed.id !== 'string') {
    return null;
  }
  return { id: parsed.id };
}

const STATUS_TONES = { ok: 'success', warn: 'warning' } as const satisfies Record<string, string>;

function assertNever(value: never): never {
  throw new Error(`Unhandled variant: ${String(value)}`);
}
```

Use `satisfies` for token/config maps to preserve literal key types while validating shapes, and `assertNever(x)` in `switch` defaults for exhaustive union checks.

- **Strict on Required, Tolerant on Optional/Extra**: Reject missing or wrong-typed required fields, but tolerate omitted optional metadata and unknown extra keys so minor backend additions never break hydration. When validating arrays or stream events, drop individual malformed items/frames rather than failing the whole snapshot or closing the stream.
- **Pre-Compute Hot Render Fields at Ingestion**: Parse ISO timestamps once into numeric `timestampMs` (`Date.parse`), pre-format display timestamps using a module-hoisted `Intl.DateTimeFormat`, and pre-compute lowercase search haystacks inside the boundary parser so sorting, filtering, and rendering 100+ items never repeat ICU formatting or date parsing on the main thread.

## 3. Discriminated Unions for Async & Stream View States

Model async views as a tagged union instead of independent `isLoading` / `error` / `data` booleans that permit impossible states:

```ts
// Single-query views (local state or non-streaming screen):
type ViewState<T> =
  | { status: 'loading' }
  | { status: 'empty' }
  | { status: 'error'; message: string }
  | { status: 'ready'; data: T };

// Multi-widget streaming dashboards (Zustand store):
// Keep boot lifecycle separate from normalized live slices so live updates never
// allocate a new view object or re-render the shell, and render per-widget empty
// placeholders inside collection panels while keeping the live stream connected.
type BootState =
  | { readonly status: 'loading' }
  | { readonly status: 'error'; readonly message: string }
  | { readonly status: 'ready' };

const READY_VIEW: BootState = Object.freeze({ status: 'ready' } as const);
```

## 4. Async Waterfall & Bundle Hygiene

- **Parallel Initial Fetches**: Fetch independent resources for the active view concurrently with `Promise.all` or `Promise.allSettled` instead of sequential `await` chains.
- **Route-Scoped Lazy Data Loading**: Do not eagerly download heavy secondary-tab datasets (large tables, logs, full graph topologies) at root mount when landing on the initial route. Fetch each heavy dataset when its tab or route activates (caching successful responses across tab switches). When persistent navigation chrome needs a badge count for an unvisited tab, issue only a lightweight metadata/count query (e.g., a summary endpoint or zero-item limit query such as `?limit=0`, degrading gracefully on error) in parallel with the active view's fetch.
- **Lazy State Initializers**: Pass a function to `useState(() => readSavedFilter())` for expensive computations or `localStorage` reads so they run once on mount.
- **Direct Concrete Imports**: Import from concrete modules (`./metrics/format`) rather than wide barrel `index.ts` re-exports to keep tree-shaking and HMR fast.
- **Code Splitting & Conditional Lazy Mounting**: Lazy-load **both** heavy secondary views/panes and heavy modals/inspectors with `React.lazy` + `<Suspense>`, and **gate mounting** behind an explicit visited/open flag so offscreen pager/carousel/tab slots do not trigger dynamic `import()` during cold boot. Never statically import runtime values (helpers, constants) from a `React.lazy` target in the entry bundle (use `import type` only or move shared helpers to a separate `.ts` module), or Rollup/Vite will fold the lazy target back into the main chunk:
  ```tsx
  const SecondaryPane = lazy(() => import('./SecondaryPane'));
  const SettingsModal = lazy(() => import('./SettingsModal'));

  // Inside a multi-pane pager: only mount SecondaryPane once visited/activated
  <section className="pager-pane" inert={!isSecondaryActive} aria-hidden={!isSecondaryActive}>
    {hasVisitedSecondary ? (
      <Suspense fallback={<PanelSkeleton />}>
        <SecondaryPane isActive={isSecondaryActive} />
      </Suspense>
    ) : null}
  </section>
  ```
  Verify at runtime (not just by counting `dist/assets/*.js`) that cold initial-route boot loads only the entry JS chunk(s) and navigating to the secondary pane or opening a lazy modal fetches at least one new `.js` chunk afterward.

## 5. Vite Client Env & Secret Safety

Never place API keys, bearer tokens, signing secrets, or passwords in `VITE_*` environment variables—Vite statically inlines every `import.meta.env.VITE_*` reference into the public client JS bundle. Reserve `VITE_*` strictly for non-secret public configuration and route authenticated requests through a same-origin backend proxy (`/api/...`).

## 6. External Override Stylesheets (Vite + CSS `@layer`)

When an app allows an external runtime stylesheet to override bundled styles, avoid imperative `document.createElement('link')` calls in React. Wrap bundled rules in `@layer app { ... }` so unlayered external overrides win regardless of specificity, and append the `<link>` at the end of `<head>` after Vite injects bundled CSS:

```ts
// vite.config.ts
import type { Plugin } from 'vite';

function appendExternalStylesheet(href: string): Plugin {
  return {
    name: 'append-external-stylesheet',
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        return {
          html,
          tags: [{ tag: 'link', attrs: { rel: 'stylesheet', href }, injectTo: 'head' }],
        };
      },
    },
  };
}
```

## 7. Precision-Matched Boundary Timers & `useDocumentVisible`

Never run a 1-second `setInterval` for minute-resolution displays. Subscribe to `document` visibility via `useSyncExternalStore` and schedule a single `setTimeout` aligned to the next minute boundary, passing a module-hoisted `format` function and returning the formatted string so React skips commits while the displayed value is unchanged:

```ts
import { useEffect, useState, useSyncExternalStore } from 'react';

function subscribeVisibility(onChange: () => void): () => void {
  document.addEventListener('visibilitychange', onChange);
  return () => document.removeEventListener('visibilitychange', onChange);
}

export function useDocumentVisible(): boolean {
  return useSyncExternalStore(
    subscribeVisibility,
    () => !document.hidden,
    () => true,
  );
}

export function useMinuteClock(format: (now: Date) => string): string {
  const visible = useDocumentVisible();
  const [label, setLabel] = useState(() => format(new Date()));

  useEffect(() => {
    if (!visible) return;
    let timerId: ReturnType<typeof setTimeout> | undefined;
    const syncAndSchedule = () => {
      const now = new Date();
      setLabel(format(now));
      const msUntilNextMinute = 60_000 - (now.getSeconds() * 1000 + now.getMilliseconds());
      timerId = setTimeout(syncAndSchedule, Math.max(100, msUntilNextMinute));
    };
    syncAndSchedule();
    return () => {
      if (timerId !== undefined) clearTimeout(timerId);
    };
  }, [visible, format]);

  return label;
}
```

## 8. Large-Table Windowing & Interactive SVG Scale

### Fixed-Height Row Windowing

Whenever a table or feed can exceed ~150 records, **always window/virtualize** so only the visible viewport slice + small overscan mounts (keeping mounted DOM rows bounded at `<= ~60–100` regardless of total dataset size). Never substitute `content-visibility: auto` alone or skip windowing out of concern for "full-table row completeness"—windowing preserves full dataset semantics via `aria-rowcount`, per-row `aria-rowindex`, and visible match counts, while scrolling reveals any offset and search/filtering narrows the dataset so matching records mount immediately in the visible window:

```ts
export function computeRowWindow(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan = 8,
) {
  const height = viewportHeight > 0 ? viewportHeight : rowHeight * 15;
  const start = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
  const end = Math.min(total, start + Math.ceil(height / rowHeight) + overscan * 2);
  return { start, end, topSpacerPx: start * rowHeight, bottomSpacerPx: Math.max(0, total - end) * rowHeight };
}
```

Track viewport height via `ResizeObserver` (non-zero fallback preserves headless/jsdom rendering), coalesce scroll reads via `requestAnimationFrame`, reset `scrollTop = 0` on filter changes, apply `contain: layout style;` on the scroll container, and set `aria-rowcount` / `aria-rowindex`.

### Interactive SVG Graphs (DOM Budget, Zoom-LOD & Connected-Edge Highlighting)

- **Pan/Zoom & Click Reliability**: Transform one `<g transform={`translate(${cam.x} ${cam.y}) scale(${cam.k})`}>`, attach `{ passive: false }` `wheel` zoom in a cleanup-paired `useEffect`, and defer pan pointer capture past a small drag threshold (~4–6px) so node clicks select reliably. Stop click propagation on nodes and set `pointer-events: none` on decorative edges, arrowheads, and labels.
- **Zoomed-Out SVG DOM Budget (`<= ~800–1,000` Total SVG Elements)**: For large topologies (hundreds of nodes and edges), viewport culling alone does **not** reduce DOM count when zoomed out to fit the whole graph. Keep mounted SVG shapes + `<text>` well under 1,000 at every zoom level:
  - **Batch unselected background edges into compound `<path>` chunks** (e.g., 25–40 edges per `<path d="M...L... M...L...">`, with matching chunked triangle-arrowhead `<path>`s or arrowheads omitted at tiny zoom scales) so 700+ background edges cost ~20–30 `<path>` elements instead of 700.
  - **Minimal zoomed-out node shapes & unmounted `<text>` labels**: Render 1 shape per node when zoomed out (no extra status-dot/ring shapes per node), and **unmount** both edge `<text>` labels and dense non-selected node `<text>` labels from JSX when zoomed out or offscreen (never CSS-hide with `opacity: 0`/`display: none`, and never keep hundreds of overlapping zoomed-out edge labels mounted for "completeness"). Keep `aria-label={node.label}` on every interactive node and mount `<text>` labels when zoomed in with few visible items or for the selected node, its direct neighbors, and its incident edges.
- **Direct-Element Connected-Edge Highlighting & Modeless Inspector**:
  - Apply dimming `opacity` (e.g., `0.2`), `className="edge-dimmed"`, and `data-dimmed="true"` **directly on each unselected edge `<path>`**—never only on an ancestor `<g>`, because CSS `opacity` is not inherited by child `<path>` computed styles.
  - Render all inbound and outbound incident edges (`e.source === selectedNodeId || e.target === selectedNodeId`) as individual `<path>` elements in a foreground `<g className="edges-highlighted">` layer with distinct accent `stroke`, thicker `strokeWidth` (e.g., `2.5` vs `1.2`), `opacity: 1`, `className="edge-highlighted"`, and `data-highlighted="true"` directly on each `<path>`.
  - Keep side inspector drawers **modeless** (do **not** mark the graph canvas `inert` while an inspector drawer is open) so clicking another node switches selection directly while `Escape` or the close button dismisses and restores focus.

```tsx
// Batch unselected visible edges into ~25–40 edge compound <path> chunks to stay well under 1,000 SVG elements at fit-all zoom.
const baseEdgeChunks = useMemo(() => chunkEdgePaths(visibleUnselectedEdges, 30), [visibleUnselectedEdges]);

<g className="edges-base" pointerEvents="none">
  {baseEdgeChunks.map((d, idx) => (
    <path
      key={idx}
      d={d}
      fill="none"
      data-dimmed={selectedNodeId ? 'true' : undefined}
      className={selectedNodeId ? 'edge-base edge-dimmed' : 'edge-base'}
      opacity={selectedNodeId ? 0.2 : 0.75}
    />
  ))}
</g>
{selectedNodeId && (
  <g className="edges-highlighted" pointerEvents="none">
    {incidentEdges.map((e) => (
      <path
        key={e.id}
        d={edgePath(e)}
        fill="none"
        data-highlighted="true"
        className="edge-highlighted"
        stroke="var(--accent-edge)"
        strokeWidth={2.5}
        opacity={1}
      />
    ))}
  </g>
)}
```

## 9. Multi-Pane Swipe Pagers: Zero-Reflow Drag & Input-Resilient Gestures

Keep horizontal swipe gestures smooth under CPU throttling and reliable across mouse drag, real touch, and synthetic Pointer/Touch events:

- **Attach Listeners to the Pager Viewport Only**: Keep `<header>` and screen navigation buttons outside the swipe container in normal flex flow so swipe handlers never swallow nav clicks.
- **Zero Per-Frame React Renders or Layout Reads**: Cache `viewportRef.current.clientWidth` **once** on gesture start. During `pointermove`/`touchmove`, update `trackRef.current.style.transform` (`translate3d(${offsetPx}px, 0, 0)`) inside a single coalesced `requestAnimationFrame` callback—never call React `setState` or read `getBoundingClientRect()`/`offsetWidth` per move event. On release/cancel, **cancel any pending `rAF`** first (so a queued frame never overwrites the snap position), restore `trackRef.current.style.transition = ''`, set the snapped `translate3d(-${nextIndex * 100}%, 0, 0)` (even when snapping back to the same pane), and commit `onActiveChange(nextIndex)` once so CSS `transition: transform 240ms cubic-bezier(...)` animates the snap. Set `contain: layout style;` on each `flex: 0 0 100%` pane.
- **Active-Source Deduplication (Never Drop Touch Pointers or Synthetic Events)**:
  - Track the active input stream in a ref (`'pointer' | 'touch' | null`) claimed by whichever start event fires first and cleared on end/cancel (with a short timestamp guard after `touchend` to ignore compatibility mouse events). **Never** unconditionally return early on `e.pointerType === 'touch'` inside pointer handlers (environments dispatching `PointerEvent({ pointerType: 'touch' })` without `TouchEvent` would be ignored).
  - Track active drag state in your own ref—**never** abort `pointermove` when `e.buttons === 0` (synthetic `PointerEvent`s default `buttons` to `0`).
  - Defer `setPointerCapture(e.pointerId)` until horizontal intent exceeds ~`10–12px` so taps still reach nested buttons, and **always wrap `setPointerCapture` / `releasePointerCapture` in `try { ... } catch {}`** so synthetic `PointerEvent`s without an active hardware pointer never throw `NotFoundError`.
  - Use a moderate commit threshold (~`50–60px` or ~`15%` of viewport width) and clear drag state on `pointercancel`/`touchcancel`.
- **Offscreen Pane Isolation & Above-the-Fold Media**:
  - Clear `inert`, `aria-hidden`, and `visibility: hidden` **immediately** when a pane becomes active—never wait for `transitionend` to reveal the active pane.
  - Apply idle `visibility: hidden` only to inactive panes after transition end (paired with a cleared fallback timeout and immediate settle when `prefers-reduced-motion: reduce` disables transitions).
  - Inside a lazily mounted secondary gallery pane, render initial above-the-fold thumbnails eagerly (`loading={index < 6 ? 'eager' : 'lazy'}`) and below-the-fold items with `loading="lazy"` so visible thumbnails decode immediately on arrival without stalling inside `translate3d` transitions.
  - Render modals/lightboxes outside the transformed track via native `<dialog>.showModal()` or `createPortal(..., document.body)` so CSS `transform` on the swipe track never clips `position: fixed` overlays.
