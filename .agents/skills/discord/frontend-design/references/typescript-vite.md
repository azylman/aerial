# TypeScript & Vite Hygiene

Strict TypeScript, resilient runtime boundary validation, and Vite bundle discipline for React 19 frontends.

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

## 2. Resilient Boundary Parsing & Zero Unsafe Casts

Ban `any`, `@ts-ignore`, and blind assertions (`await res.json() as Foo`, `JSON.parse(ev.data) as Bar`, `as unknown as T`) at HTTP, SSE, WebSocket, `localStorage`, and URL boundaries. Narrow `unknown` with runtime type guards or Zod schemas so malformed frames fail gracefully **without rejecting valid server responses**:

```ts
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function readId(value: unknown): string | null {
  if (typeof value === 'string' && value.length > 0) return value;
  if (typeof value === 'number' && Number.isFinite(value)) return String(value);
  return null;
}

function readOptionalString(value: unknown): string | undefined {
  return typeof value === 'string' && value.length > 0 ? value : undefined;
}

function parseMediaItem(raw: unknown): MediaItem | null {
  if (!isRecord(raw)) return null;
  const id = readId(raw['id']);
  const url = readOptionalString(raw['url']);
  if (id === null || url === undefined) return null;

  // Tolerate null, omitted, or non-ISO optional metadata without dropping valid items
  const caption = readOptionalString(raw['caption']) ?? '';
  const rawTakenAt = readOptionalString(raw['taken_at']);
  const parsedMs = rawTakenAt !== undefined ? Date.parse(rawTakenAt) : Number.NaN;
  const takenAtLabel = Number.isFinite(parsedMs)
    ? MEDIA_DATE_FMT.format(parsedMs)
    : (rawTakenAt ?? '');

  return { id, url, caption, takenAtLabel };
}

const STATUS_TONES = { ok: 'success', warn: 'warning' } as const satisfies Record<string, string>;

function assertNever(value: never): never {
  throw new Error(`Unhandled variant: ${String(value)}`);
}
```

Use `satisfies` for token/config maps to preserve literal key types while validating shapes, and `assertNever(x)` in `switch` defaults for exhaustive union checks.

- **Postel's Law on Server Payloads**:
  - Reject invalid top-level envelopes (e.g., non-object responses or missing expected collection arrays) so broken API responses surface the error + Retry state cleanly.
  - Inside valid collections, reject an item only when its **core rendering fields** (primary identifier and required display payload such as `url` or `title`) are missing or invalid.
  - Accept both `string` and finite `number` for identifier fields (`id`) and normalize to `string`—SQL/REST backends frequently serialize IDs as integers.
  - Tolerate `null`, `undefined`, or omitted values on optional/secondary metadata (`location`, `caption`, `taken_at`, `label`, `description`), and always ignore unknown extra keys. Under `exactOptionalPropertyTypes`, omit absent optional properties rather than assigning `undefined`.
  - Drop individual malformed items rather than failing the whole snapshot; for user-configuration lists (e.g., widget layouts), apply safe per-field defaults (`label ?? id`, `order ?? index`, `visible ?? true`) instead of discarding the entire list over one optional field mismatch.
- **Pre-Compute Hot Render Fields at Ingestion**: Parse ISO timestamps once into numeric `timestampMs` (`Date.parse`), pre-format display timestamps using a module-hoisted `Intl.DateTimeFormat` (falling back to the raw string if `Date.parse` returns `NaN`), and pre-compute lowercase search haystacks inside the boundary parser so sorting, filtering, and rendering large lists never repeat ICU formatting on the main thread.

## 3. Discriminated Unions & Effect-Safe Fetching

Model async views as a tagged union instead of independent `isLoading` / `error` / `data` booleans that permit impossible states:

```ts
// Single-query views (local state or non-streaming screen):
type ViewState<T> =
  | { readonly status: 'loading' }
  | { readonly status: 'empty' }
  | { readonly status: 'error'; readonly message: string }
  | { readonly status: 'ready'; readonly data: T };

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

- **Effect-Safe `AbortController` Lifecycle**: Drive fetches from stable triggers (`requestNonce`, `enabled`, route params)—**never** include the resource's own `status` (`view.status`) in the dependency array of a `useEffect` that returns `() => controller.abort()`. Setting `status: 'loading'` inside that effect immediately triggers cleanup, aborts the in-flight request, and leaves the widget stuck in `'loading'` forever.

## 4. Async Waterfall & Bundle Hygiene

- **Parallel Initial Fetches**: Fetch independent resources for the active view concurrently with `Promise.all` or `Promise.allSettled` instead of sequential `await` chains.
- **Route-Scoped Lazy Data Loading**: Do not eagerly download heavy secondary-tab datasets (large galleries, tables, logs, full graph topologies) at root mount when landing on the initial route. Fetch each heavy dataset when its tab or pane activates (caching successful responses across switches). When persistent navigation chrome needs a badge count for an unvisited tab, issue only a lightweight metadata/count query (e.g., a summary endpoint or `?limit=0`, degrading gracefully on error) in parallel with the active view's fetch.
- **Lazy State Initializers**: Pass a function to `useState(() => readSavedFilter())` for expensive computations or `localStorage` reads so they run once on mount.
- **Direct Concrete Imports**: Import from concrete modules (`./metrics/format`) rather than wide barrel `index.ts` re-exports to keep tree-shaking and HMR fast.
- **Code Splitting & Conditional Lazy Mounting**: Lazy-load **both** heavy secondary views/panes and heavy modals/inspectors with `React.lazy` + `<Suspense>`, avoiding the four common pitfalls that silently defeat deferred chunk loading:
  1. **Unconditional mounting in offscreen slots**: Gate rendering behind `hasVisited` / `isOpen` so offscreen pager/tab slots never trigger `import()` on cold boot.
  2. **Static runtime imports from a lazy target**: Never statically import runtime values (constants, helpers, widget lists) from a `React.lazy` target in the entry bundle—use `import type` only or move shared values into a separate `.ts` module, otherwise Rollup/Vite folds the lazy target back into the main chunk.
  3. **Splitting only dialogs**: Splitting modals while keeping heavy secondary screens in the entry chunk leaves screen transitions loading zero deferred JS.
  4. **Mount-time preloading**: Never trigger `import('./SecondaryPane')` inside a cold-boot `useEffect`.
  ```tsx
  const SecondaryPane = lazy(() => import('./SecondaryPane'));
  const SettingsModal = lazy(() => import('./SettingsModal'));

  // Inside a multi-pane pager: mount SecondaryPane only once visited/activated
  <section className="pager-pane" inert={!isSecondaryActive} aria-hidden={!isSecondaryActive}>
    {hasVisitedSecondary ? (
      <Suspense fallback={<PanelSkeleton />}>
        <SecondaryPane isActive={isSecondaryActive} />
      </Suspense>
    ) : null}
  </section>
  ```
  Verify at runtime over HTTP (via `performance.getEntriesByType('resource')` or network request logging, not merely `ls dist/assets/*.js`) that cold initial-route boot loads only the entry `.js` chunk(s) and navigating to the secondary pane or opening a lazy modal fetches at least one new `.js` chunk afterward.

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

Never run a 1-second `setInterval` for minute-resolution displays. Subscribe to `document` visibility via `useSyncExternalStore` and schedule a single `setTimeout` aligned to the next minute boundary, returning the formatted string so React skips commits while the displayed value is unchanged:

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

For tables or feeds that can hold hundreds or thousands of records, **always** mount only the visible slice + overscan—never substitute `content-visibility: auto` over a full-DOM table (mounting every row still pays full React reconciliation, memory, and style costs during filtering and scrolling):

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

Track viewport height via `ResizeObserver` (non-zero fallback preserves headless/jsdom rendering), coalesce scroll reads via `requestAnimationFrame`, and reset `scrollTop = 0` on filter changes. Preserve full-table semantics and discoverability without mounting offscreen rows by setting `aria-rowcount` / `aria-rowindex`, displaying an explicit visible match/total count, and filtering against pre-computed lowercase haystacks with `useDeferredValue`.

### Interactive SVG Graphs (Compound Edges, Semantic Zoom & Connected-Edge Highlighting)

- **Single Camera Transform & Click-Safe Panning**: Transform one `<g transform={`translate(${cam.x} ${cam.y}) scale(${cam.k})`}>`, attach `{ passive: false }` `wheel` zoom in a cleanup-paired `useEffect`, defer `setPointerCapture` past a small drag threshold (`try/catch`), and skip background click-clear right after a pan drag so node clicks select reliably.
- **Compound `<path>` Background Edges (`O(1)` DOM)**: Concatenate non-highlighted edges into one compound `<path>` for shafts plus a companion compound `<path>` for clipped arrowhead triangles (`marker-end` only draws on a path's final vertex). Memoize on `[edges, selectedNodeId]` so pan/zoom never recomputes geometry, excluding incident edges from the dimmed background paths.
- **Semantic Zoom (LOD) & Modeless Inspector**: Cull offscreen elements when zoomed in (keeping selected node + neighbors). At zoomed-out overview scales, render each non-selected node as a single shape (`<circle>`/`<rect>` with `role="button"`, `tabIndex={0}`, `aria-label`) and **unmount** (never CSS-hide) edge and dense non-selected node `<text>` labels; mount labels on zoom-in or for the selected node and its incident edges. Stop click propagation on nodes, set `pointer-events: none` on edge layers/labels/markers, render incident edges as individual foreground `<path>`s (accent `stroke`, thicker `stroke-width`, full opacity, arrowhead, `data-highlighted="true"`), and keep the side inspector **modeless** (do not mark the canvas `inert`):

```tsx
function buildCompoundEdgePaths(
  edges: readonly GraphEdge[],
  nodesById: ReadonlyMap<string, GraphNode>,
  r: number,
) {
  const shafts: string[] = [];
  const heads: string[] = [];
  for (const e of edges) {
    const s = nodesById.get(e.source);
    const t = nodesById.get(e.target);
    if (!s || !t) continue;
    const dx = t.x - s.x, dy = t.y - s.y, len = Math.hypot(dx, dy);
    if (len <= r * 2) continue;
    const ux = dx / len, uy = dy / len;
    const sx = s.x + ux * r, sy = s.y + uy * r;
    const ex = t.x - ux * (r + 2), ey = t.y - uy * (r + 2);
    shafts.push(`M${sx} ${sy}L${ex} ${ey}`);
    const bx = ex - ux * 8, by = ey - uy * 8;
    heads.push(`M${ex} ${ey}L${bx - uy * 4} ${by + ux * 4}L${bx + uy * 4} ${by - ux * 4}Z`);
  }
  return { shaftD: shafts.join(''), headD: heads.join('') };
}

// Inside the single camera-transformed <g>:
<g className="edges-base" pointerEvents="none">
  <path d={bgPaths.shaftD} className={selectedNodeId ? 'edges-shaft edges-shaft--dimmed' : 'edges-shaft'} fill="none" />
  <path d={bgPaths.headD} className={selectedNodeId ? 'edges-head edges-head--dimmed' : 'edges-head'} stroke="none" />
</g>
<g className="nodes">
  {visibleNodes.map((n) => (
    <circle
      key={n.id} cx={n.x} cy={n.y} r={NODE_RADIUS}
      role="button" tabIndex={0} aria-label={`${n.label} (${n.status})`}
      className={n.id === selectedNodeId ? 'node node--selected' : `node node--${n.status}`}
      onClick={(ev) => { ev.stopPropagation(); setSelectedNodeId(n.id); }}
      onKeyDown={(ev) => { if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); setSelectedNodeId(n.id); } }}
    />
  ))}
</g>
{selectedNodeId && (
  <g className="edges-highlighted" pointerEvents="none">
    {incidentEdges.map((e) => (
      <path key={e.id} d={singleClippedEdgePath(e, nodesById, NODE_RADIUS)} data-highlighted="true" className="edge-highlighted" markerEnd="url(#arrow-highlight)" fill="none" />
    ))}
  </g>
)}
```

## 9. Multi-Pane Swipe Pagers: Zero-Reflow Drag & Input-Resilient Gestures

Keep horizontal swipe gestures smooth under CPU throttling and reliable across mouse drag, real touch, and synthetic Pointer/Touch events:

- **Attach Listeners to the Pager Viewport Only**: Keep `<header>` and screen navigation buttons outside the swipe container in normal flex flow so swipe handlers never swallow nav clicks. Use native `<button type="button" aria-current={isActive ? 'page' : undefined}>` inside `<nav>` with clear visible labels (avoid overriding button semantics with `role="tab"`).
- **Zero Per-Frame React Renders, Layout Reads, or Stuck Transforms**:
  - Cache `viewportRef.current.clientWidth` **once** on gesture start. During `pointermove`/`touchmove`, update `trackRef.current.style.transform` (`translate3d(${offsetPx}px, 0, 0)`) inside a single coalesced `requestAnimationFrame` callback—never call React `setState` or read `getBoundingClientRect()`/`offsetWidth` per move event.
  - On `pointerup`/`touchend`/`pointercancel`/`touchcancel`, **cancel any pending `rAF`** (`cancelAnimationFrame`) and immediately restore or clear `trackRef.current.style.transform` (set the resting `translate3d(-${nextIndex * 100}%, 0, 0)` or clear to `''` when CSS `[data-active-index]` owns resting transforms). This is essential when snapping back to the unchanged index, where React will not re-apply an unchanged `style` prop.
  - Commit `onActiveChange(nextIndex)` once on release and let CSS `transition: transform 240ms cubic-bezier(...)` animate the snap. Set `contain: layout style;` on each `flex: 0 0 100%` pane.
- **Active-Source Deduplication (Never Drop Touch Pointers or Synthetic Events)**:
  - Track the active input stream in a ref (`'pointer' | 'touch' | null`) claimed by whichever start event fires first and cleared on end/cancel (with a short timestamp guard after `touchend` to ignore compatibility mouse events). **Never** unconditionally return early on `e.pointerType === 'touch'` inside pointer handlers (environments dispatching `PointerEvent({ pointerType: 'touch' })` without `TouchEvent` would be ignored).
  - Track active drag state in your own ref—**never** abort `pointermove` when `e.buttons === 0` (synthetic `PointerEvent`s default `buttons` to `0`).
  - Defer `setPointerCapture(e.pointerId)` until horizontal intent exceeds ~`10–12px` so taps still reach nested buttons, and **always wrap `setPointerCapture` / `releasePointerCapture` in `try { ... } catch {}`** so synthetic `PointerEvent`s without an active hardware pointer never throw `NotFoundError`.
  - Use a moderate commit threshold (~`50–60px` or ~`15%` of viewport width) and clear drag state on `pointercancel`/`touchcancel`.
- **Offscreen Pane Isolation, Above-the-Fold Media & Modals**:
  - Clear `inert`, `aria-hidden`, and `visibility: hidden` **immediately** when a pane becomes active—never wait for `transitionend` to reveal the active pane.
  - Apply idle `visibility: hidden` only to inactive panes after transition end (paired with a cleared fallback timeout and immediate settle when `prefers-reduced-motion: reduce` disables transitions).
  - Inside a lazily mounted secondary gallery pane, render initial above-the-fold thumbnails eagerly (e.g., `loading={index < 8 ? 'eager' : 'lazy'}`) and below-the-fold items with `loading="lazy"` so visible thumbnails decode immediately on arrival without stalling inside `translate3d` transitions. Avoid `content-visibility: auto` on cards holding lazy images inside transformed panes.
  - Render modals/lightboxes outside the transformed track via native `<dialog>.showModal()` or `createPortal(..., document.body)` so CSS `transform` on the swipe track never clips `position: fixed` overlays. When using a portal with `inert` on the underlying app shell, capture the triggering control reference in the open handler (before setting `inert`, which blurs `document.activeElement`) so focus restores cleanly on close.
