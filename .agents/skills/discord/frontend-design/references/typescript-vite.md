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

- `noUncheckedIndexedAccess`: Requires `undefined` checks on `arr[i]` / `record[key]` lookups.
- `exactOptionalPropertyTypes`: Distinguishes omitted `prop?: T` from explicit `prop: T | undefined`.
- `verbatimModuleSyntax`: Requires `import type` / `export type` for type-only imports so Vite elides them cleanly.
- `moduleResolution: "bundler"` + `noEmit: true`: Matches Vite resolution while leaving emit to Vite.

## 2. Resilient Boundary Parsing & Zero Unsafe Casts

Ban `any`, `@ts-ignore`, and blind casts (`await res.json() as Foo`, `JSON.parse(ev.data) as Bar`, `as unknown as T`) at HTTP, SSE, WebSocket, `localStorage`, and URL boundaries. Narrow `unknown` with type guards or Zod so drifted payloads fail gracefully without dropping valid items:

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
  const takenAtLabel = Number.isFinite(parsedMs) ? MEDIA_DATE_FMT.format(parsedMs) : (rawTakenAt ?? '');

  return { id, url, caption, takenAtLabel };
}

const STATUS_TONES = { ok: 'success', warn: 'warning' } as const satisfies Record<string, string>;

function assertNever(value: never): never {
  throw new Error(`Unhandled variant: ${String(value)}`);
}
```

- **Postel's Law on Server Payloads**: Reject broken top-level envelopes (non-object or missing collection arrays) so API errors trigger error + Retry. Inside valid arrays, drop only items missing core render fields (`id`, `url`/`title`). Normalize `string | number` IDs to `string`, ignore extra keys, tolerate `null`/omitted optional metadata (`location`, `caption`, `taken_at`, `label`, `description`), and omit absent optional properties under `exactOptionalPropertyTypes`. For user-config lists, apply per-field defaults (`label ?? id`, `order ?? index`, `visible ?? true`) rather than dropping the whole list.
- **Pre-Compute at Ingestion**: Parse ISO dates once (`Date.parse`), pre-format with module-hoisted `Intl.DateTimeFormat` (falling back to the raw string if `NaN`), and pre-compute lowercase search haystacks so rendering/filtering never repeats ICU work.

## 3. Discriminated Unions & Effect-Safe Fetching

```ts
// Single-query views:
type ViewState<T> =
  | { readonly status: 'loading' }
  | { readonly status: 'empty' }
  | { readonly status: 'error'; readonly message: string }
  | { readonly status: 'ready'; readonly data: T };

// Multi-widget streaming dashboards (Zustand store):
type BootState =
  | { readonly status: 'loading' }
  | { readonly status: 'error'; readonly message: string }
  | { readonly status: 'ready' };

const READY_VIEW: BootState = Object.freeze({ status: 'ready' } as const);
```

- **Effect-Safe `AbortController`**: Drive fetches from stable triggers (`requestNonce`, `enabled`, route params)—**never** put `view.status` in the dependency array of a `useEffect` whose cleanup calls `controller.abort()`. Setting `status: 'loading'` immediately runs cleanup, aborts its own request, and stalls in `'loading'`.

## 4. Async Hygiene & Two-Tier Code Splitting

- **Parallel Active Fetches**: Load independent active-view resources with `Promise.all` / `Promise.allSettled` (never sequential `await` chains).
- **Route-Scoped Lazy Data Loading**: Defer heavy secondary-pane datasets (large galleries, tables, logs, topologies) until activation and cache across switches; use lightweight count/summary queries (`?limit=0`) for shell badges.
- **Lazy State Initializers & Direct Imports**: Use `useState(() => readSavedFilter())` for expensive reads; import concrete modules (`./metrics/format`) over wide barrel `index.ts` files.
- **Two-Tier Splitting Pattern**:
  - **Tier 1 (Adjacent/offscreen pager panes)**: Hydrate only the active pane on cold boot. Warm adjacent panes **post-load** via `requestIdleCallback` (with a `setTimeout` fallback, cancelled on unmount), keeping inactive panes `inert`, `aria-hidden`, and `visibility: hidden` while idle and gating heavy data fetches on `isActive`. Swiping lands immediately with zero `<Suspense>` or cold-mount flash.
  - **Tier 2 (Rarely-opened modals, editors & drawers)**: Gate `React.lazy(() => import(...))` + `<Suspense>` strictly on `isOpen` so deferred `.js` chunks load only when clicked. Never statically import runtime values from a lazy target into the entry bundle (use `import type` or shared `.ts` helpers), and never preload Tier 2 chunks at mount.

```tsx
const AdjacentPane = lazy(() => import('./AdjacentPane')); // Tier 1: warmed post-load
const SettingsModal = lazy(() => import('./SettingsModal')); // Tier 2: loaded on open only

function useIdleWarm(enabled: boolean): boolean {
  const [warmed, setWarmed] = useState(false);
  useEffect(() => {
    if (!enabled || warmed) return;
    let idleId: number | undefined;
    let timerId: ReturnType<typeof setTimeout> | undefined;
    const warm = () => setWarmed(true);
    const schedule = () => {
      if ('requestIdleCallback' in window) {
        idleId = window.requestIdleCallback(warm, { timeout: 1500 });
      } else {
        timerId = setTimeout(warm, 200);
      }
    };
    if (document.readyState === 'complete') schedule();
    else window.addEventListener('load', schedule, { once: true });
    return () => {
      window.removeEventListener('load', schedule);
      if (idleId !== undefined && 'cancelIdleCallback' in window) window.cancelIdleCallback(idleId);
      if (timerId !== undefined) clearTimeout(timerId);
    };
  }, [enabled, warmed]);
  return warmed;
}

// Tier 1 pager slot: warms after initial load; heavy fetch stays gated on isActive
<section className="pager-pane" inert={!isSecondaryActive} aria-hidden={!isSecondaryActive}>
  {isSecondaryActive || idleWarmed ? (
    <Suspense fallback={<PanelSkeleton />}>
      <AdjacentPane isActive={isSecondaryActive} />
    </Suspense>
  ) : null}
</section>

// Tier 2 overlay: never mounts or fetches JS chunk until opened
{isSettingsOpen ? (
  <Suspense fallback={<PanelSkeleton />}>
    <SettingsModal onClose={() => setIsSettingsOpen(false)} />
  </Suspense>
) : null}
```

Verify over HTTP (via `performance.getEntriesByType('resource')` / network logs): zero heavy secondary-route **data** fetches on cold boot, immediate Tier 1 pane paint on swipe after idle warming, and at least one new deferred `.js` chunk fetched only when opening a Tier 2 modal/editor/drawer.

## 5. Vite Client Env & Secret Safety

Never put API keys, tokens, signing secrets, or passwords in `VITE_*` vars—Vite inlines `import.meta.env.VITE_*` into public JS. Proxy authenticated requests through same-origin `/api/...`.

## 6. External Override Stylesheets (Vite + CSS `@layer`)

Wrap bundled rules in `@layer app { ... }` so unlayered overrides win regardless of specificity, and append the `<link>` at the end of `<head>` via Vite `transformIndexHtml` (never imperative `document.createElement('link')`):

```ts
import type { Plugin } from 'vite';

function appendExternalStylesheet(href: string): Plugin {
  return {
    name: 'append-external-stylesheet',
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        return { html, tags: [{ tag: 'link', attrs: { rel: 'stylesheet', href }, injectTo: 'head' }] };
      },
    },
  };
}
```

## 7. Precision-Matched Boundary Timers & `useDocumentVisible`

Never run a 1Hz `setInterval` for minute-resolution displays. Subscribe to `document.hidden` via `useSyncExternalStore` and schedule one boundary-aligned `setTimeout`, returning the formatted string so React skips no-op commits:

```ts
import { useEffect, useState, useSyncExternalStore } from 'react';

function subscribeVisibility(onChange: () => void): () => void {
  document.addEventListener('visibilitychange', onChange);
  return () => document.removeEventListener('visibilitychange', onChange);
}

export function useDocumentVisible(): boolean {
  return useSyncExternalStore(subscribeVisibility, () => !document.hidden, () => true);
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
      const ms = 60_000 - (now.getSeconds() * 1000 + now.getMilliseconds());
      timerId = setTimeout(syncAndSchedule, Math.max(100, ms));
    };
    syncAndSchedule();
    return () => { if (timerId !== undefined) clearTimeout(timerId); };
  }, [visible, format]);

  return label;
}
```

## 8. Large-Table Windowing & Interactive SVG Scale

### Fixed-Height Row Windowing

For tables/feeds with hundreds or thousands of rows, **always** mount only the visible slice + overscan—never substitute `content-visibility: auto` over a full-DOM table, even when thinking about find-in-page or DOM row-count checks (`content-visibility: auto` still pays full DOM construction and React reconciliation cost):

```ts
export function computeRowWindow(
  total: number, scrollTop: number, viewportHeight: number, rowHeight: number, overscan = 8,
) {
  const height = viewportHeight > 0 ? viewportHeight : rowHeight * 15;
  const start = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
  const end = Math.min(total, start + Math.ceil(height / rowHeight) + overscan * 2);
  return { start, end, topSpacerPx: start * rowHeight, bottomSpacerPx: Math.max(0, total - end) * rowHeight };
}
```

Track height via `ResizeObserver` (with non-zero headless/jsdom fallback), coalesce scroll reads in `requestAnimationFrame`, reset `scrollTop = 0` on filter change, and preserve semantics with `aria-rowcount` / `aria-rowindex`, visible match/total count, and pre-indexed search + `useDeferredValue`.

### Interactive SVG Graphs (Compound `<path>`, Semantic Zoom & Direct Edge Highlighting)

- **Camera & Click-Safe Pan**: Transform one `<g transform={`translate(${cam.x} ${cam.y}) scale(${cam.k})`}>`, attach `{ passive: false }` `wheel` zoom in cleanup-paired `useEffect`, defer `try/catch` `setPointerCapture` past a small drag threshold, and suppress background click-clear right after a pan drag.
- **O(1) Compound Background `<path>`**: At Fit-All zoom, viewport culling removes zero elements—per-edge `<line>`/`<path>` elements create `O(N + E)` SVG DOM nodes. Batch all non-highlighted background edges into **one** shaft `<path>` + **one** arrowhead `<path>` (`marker-end` draws only at a path's final vertex), memoized on `[edges, selectedNodeId]`, excluding inbound and outbound edges of `selectedNodeId`.
- **Single-Shape Nodes & Unmounted Overview `<text>`**: Below `LABEL_ZOOM_THRESHOLD`, render each non-selected node as **one** shape (`<circle>`/`<rect>` with `role="button"`, `tabIndex={0}`, `aria-label`) and **unmount** (never CSS-hide) **both** edge and non-selected node `<text>` labels. Mount labels only when zoomed in (for culled in-view items) or for the selected node and incident edges (`O(N)` overview DOM: `N` node shapes + 2 edge `<path>`s).
- **Direct Per-`<path>` Highlighting & Modeless Inspector**: CSS `opacity` does not inherit from `<g>`, and SVG presentation attributes (`stroke=`, `strokeWidth=`, `opacity=`, `fill=`) lose to **every** author CSS rule—including generic `path {}` and `svg path {}` rules. Apply `fill`, `stroke`, `strokeWidth`, and `opacity` **directly on each `<path>`** via inline `style={{ ... }}` (beats author rules, including unlayered non-`!important` `svg path` rules) or same-layer higher-specificity selectors (e.g., `svg path.edge-highlighted[data-highlighted="true"]` and `svg path[data-dimmed="true"]`). Mark dimmed background `<path>`s with `data-dimmed="true"` and reduced `opacity`, and render each incident edge (`e.source === selectedNodeId || e.target === selectedNodeId`, never culled) as a foreground `<path>` with `data-highlighted="true"`, `data-source`, `data-target`, accent `stroke`, thicker `strokeWidth`, full `opacity: 1`, and matching arrowhead. Never mark the canvas `inert` behind a side inspector.

```tsx
function clipEdge(s: GraphNode, t: GraphNode, r: number) {
  const dx = t.x - s.x, dy = t.y - s.y, len = Math.hypot(dx, dy);
  if (len === 0) return null;
  const ux = dx / len, uy = dy / len, inset = len > r * 2 + 4 ? r : 0;
  const sx = s.x + ux * inset, sy = s.y + uy * inset;
  const ex = t.x - ux * (inset > 0 ? inset + 2 : 0), ey = t.y - uy * (inset > 0 ? inset + 2 : 0);
  const bx = ex - ux * 8, by = ey - uy * 8;
  return {
    shaft: `M${sx} ${sy}L${ex} ${ey}`,
    head: `M${ex} ${ey}L${bx - uy * 4} ${by + ux * 4}L${bx + uy * 4} ${by - ux * 4}Z`,
  };
}

function partitionEdges(edges: readonly GraphEdge[], selectedNodeId: string | null) {
  if (selectedNodeId === null) return { background: edges, incident: [] as GraphEdge[] };
  const background: GraphEdge[] = [], incident: GraphEdge[] = [];
  for (const e of edges) (e.source === selectedNodeId || e.target === selectedNodeId ? incident : background).push(e);
  return { background, incident };
}

function buildCompoundEdgePaths(edges: readonly GraphEdge[], nodesById: ReadonlyMap<string, GraphNode>, r: number) {
  const shafts: string[] = [], heads: string[] = [];
  for (const e of edges) {
    const s = nodesById.get(e.source), t = nodesById.get(e.target);
    const seg = s && t ? clipEdge(s, t, r) : null;
    if (!seg) continue;
    shafts.push(seg.shaft);
    heads.push(seg.head);
  }
  return { shaftD: shafts.join(''), headD: heads.join('') };
}

// Inside the single camera-transformed <g> (overview DOM = N node shapes + 2 compound edge <path>s):
const showZoomLabels = cam.k >= LABEL_ZOOM_THRESHOLD;

<g className="edges-base" pointerEvents="none">
  <path
    d={bgPaths.shaftD}
    data-dimmed={selectedNodeId ? 'true' : undefined}
    className={selectedNodeId ? 'edges-shaft edges-shaft--dimmed' : 'edges-shaft'}
    style={{ fill: 'none', stroke: 'var(--graph-edge-base)', strokeWidth: '1.25px', opacity: selectedNodeId ? 0.2 : 0.75 }}
  />
  <path
    d={bgPaths.headD}
    data-dimmed={selectedNodeId ? 'true' : undefined}
    className={selectedNodeId ? 'edges-head edges-head--dimmed' : 'edges-head'}
    style={{ fill: 'var(--graph-edge-base)', stroke: 'none', opacity: selectedNodeId ? 0.2 : 0.75 }}
  />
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
    {incidentEdges.map((e) => {
      const s = nodesById.get(e.source), t = nodesById.get(e.target);
      const seg = s && t ? clipEdge(s, t, NODE_RADIUS) : null;
      return seg ? (
        <path
          key={e.id}
          d={seg.shaft}
          data-highlighted="true"
          data-edge-id={e.id}
          data-source={e.source}
          data-target={e.target}
          className="edge-highlighted"
          markerEnd="url(#arrow-highlight)"
          style={{ fill: 'none', stroke: 'var(--graph-edge-highlight)', strokeWidth: '2.75px', opacity: 1 }}
        />
      ) : null;
    })}
  </g>
)}
{(showZoomLabels || selectedNodeId !== null) && (
  <g className="graph-labels" pointerEvents="none">
    {/* Mount node/edge <text> only for culled zoomed-in items, or selected node + incident edges */}
  </g>
)}
```

## 9. Multi-Pane Swipe Pagers: Zero-Reflow Drag & Gesture Hygiene

- **Viewport-Scoped Listeners & Native Nav**: Keep `<header>` and screen nav buttons outside the swipe container in normal flex flow. Use native `<button type="button" aria-current={isActive ? 'page' : undefined}>` inside `<nav>` (not `role="tab"`).
- **Zero-Reflow rAF Drag & Release Cleanup**: Cache `viewportRef.current.clientWidth` **once** on start. Update `trackRef.current.style.transform` (`translate3d(${offsetPx}px, 0, 0)`) in one coalesced `requestAnimationFrame` callback during moves (no per-move `setState` or layout reads). On release/cancel (`pointerup`/`touchend`/`pointercancel`/`touchcancel`), call `cancelAnimationFrame` and immediately restore/clear inline `style.transform` (essential on snap-back to unchanged index). Commit `onActiveChange(nextIndex)` once and animate snap via CSS `transition-property: transform`. Set `contain: layout style;` on each `flex: 0 0 100%` pane.
- **Active-Source Pointer/Touch Deduplication**: Track active source in a ref (`'pointer' | 'touch' | null`) claimed by whichever start fires first, cleared on end/cancel (with a short post-`touchend` guard against compatibility mouse events). Never ignore `pointerType === 'touch'`, never abort `pointermove` on `e.buttons === 0`, defer `setPointerCapture` past ~10–12px, and wrap `setPointerCapture`/`releasePointerCapture` in `try { ... } catch {}`. Commit threshold: ~50–60px or ~15% viewport width.
- **Pane Isolation, Media & Modals**: Clear `inert`, `aria-hidden`, and `visibility: hidden` immediately on activation; apply idle `visibility: hidden` only to inactive panes post-transition (cleared fallback timeout, immediate settle under reduced motion). In gallery panes, render above-the-fold thumbnails eagerly (`loading={index < 8 ? 'eager' : 'lazy'}`) and avoid `content-visibility: auto` on cards holding lazy images inside transformed panes. Render modals/lightboxes outside the track via `<dialog>.showModal()` or `createPortal(..., document.body)`, capturing the trigger before setting `inert` on the app shell.
