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
- **Explicit Domain Empty Copy**: When a fetched collection resolves with `length === 0`, render visible negative domain wording inside the widget (e.g., `"No events scheduled today"`, `"No photos available"`, `"No matching records"`)—never a blank box, `"0"`, `"—"`, or vague labels like `"All clear"`.

## 4. Async Hygiene & Interaction-Gated Code Splitting

- **Parallel Active Fetches**: Load independent active-view resources with `Promise.all` / `Promise.allSettled` (never sequential `await` chains).
- **Route-Scoped Lazy Data Loading**: Defer heavy secondary-pane datasets (large galleries, tables, logs, topologies) until activation and cache across switches; use lightweight count/summary queries (`?limit=0`) for shell badges.
- **Lazy State Initializers & Direct Imports**: Use `useState(() => readSavedFilter())` for expensive reads; import concrete modules (`./metrics/format`) over wide barrel `index.ts` files.
- **Interaction-Gated Splitting Pattern**:
  - Wrap **both** secondary routes/pager panes **and** modals/editors/drawers in `React.lazy(() => import(...))` + `<Suspense>` gated strictly on user activation (`isSecondaryActive || hasVisited` for panes; `isOpen` for overlays).
  - **Never** mount a `React.lazy` component unconditionally inside an offscreen pane, and **never** preload or idle-warm lazy chunks on mount or via `requestIdleCallback` / `setTimeout` after `load`—cold boot must fetch only the entry JS bundle (`1` JS chunk) and zero secondary-route data.
  - Never statically import runtime values from a lazy target into the entry bundle (use `import type` or shared `.ts` helpers).

```tsx
const SecondaryPane = lazy(() => import('./SecondaryPane')); // Deferred until first visit
const SettingsModal = lazy(() => import('./SettingsModal')); // Deferred until opened

// Secondary pager slot: mounts & fetches its JS chunk only after activation
<section
  className="pager-pane"
  inert={!isSecondaryActive}
  aria-hidden={!isSecondaryActive}
  data-offscreen-idle={!isSecondaryActive && settledIndex === activeIndex ? 'true' : undefined}
>
  {isSecondaryActive || hasVisitedSecondary ? (
    <Suspense fallback={null}>
      <SecondaryPane isActive={isSecondaryActive} />
    </Suspense>
  ) : null}
</section>

// Overlay/editor: never mounts or fetches JS chunk until opened
{isSettingsOpen ? (
  <Suspense fallback={null}>
    <SettingsModal onClose={() => setIsSettingsOpen(false)} />
  </Suspense>
) : null}
```

Verify over HTTP (via `performance.getEntriesByType('resource')` / network logs): cold boot loads **only** the entry `.js` chunk with zero heavy secondary-route data fetches, and navigating to the secondary pane and opening a modal/editor each fetch new deferred `.js` chunk(s).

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

For tables/feeds with hundreds or thousands of rows, **always** mount only the visible slice + overscan—never substitute `content-visibility: auto` over a full-DOM table:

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

### Interactive SVG Graphs (Compound `<path>`, Semantic Zoom & Modeless Inspector)

- **Camera & Click-Safe Pan**: Transform one `<g transform={`translate(${cam.x} ${cam.y}) scale(${cam.k})`}>`, attach `{ passive: false }` `wheel` zoom in cleanup-paired `useEffect`, defer `try/catch` `setPointerCapture` past a small drag threshold, and suppress background click-clear immediately after a pan drag.
- **O(1) Compound Background `<path>`**: Concatenate non-highlighted edges into one shaft `<path>` plus a companion arrowhead `<path>` (`marker-end` draws only at a path's final vertex). Memoize on `[edges, selectedNodeId]` and exclude incident edges.
- **Semantic Zoom (LOD) & Highlighting**: Cull offscreen elements when zoomed in (keep selected + neighbors). When zoomed out, render each non-selected node as one shape (`role="button"`, `tabIndex={0}`, `aria-label`) and **unmount** (never CSS-hide) edge/node `<text>` labels; mount labels on zoom-in or for selected node + incident edges. Render incident edges individually in a foreground `<g>` (`data-highlighted="true"`, accent stroke, thicker width, full opacity, arrowhead). Keep side inspectors **modeless** (never mark canvas `inert`).

```tsx
function clipEdge(s: GraphNode, t: GraphNode, r: number) {
  const dx = t.x - s.x, dy = t.y - s.y, len = Math.hypot(dx, dy);
  if (len <= r * 2) return null;
  const ux = dx / len, uy = dy / len;
  const sx = s.x + ux * r, sy = s.y + uy * r;
  const ex = t.x - ux * (r + 2), ey = t.y - uy * (r + 2);
  const bx = ex - ux * 8, by = ey - uy * 8;
  return {
    shaft: `M${sx} ${sy}L${ex} ${ey}`,
    head: `M${ex} ${ey}L${bx - uy * 4} ${by + ux * 4}L${bx + uy * 4} ${by - ux * 4}Z`,
  };
}

function buildCompoundEdgePaths(edges: readonly GraphEdge[], nodesById: ReadonlyMap<string, GraphNode>, r: number) {
  const shafts: string[] = [];
  const heads: string[] = [];
  for (const e of edges) {
    const s = nodesById.get(e.source), t = nodesById.get(e.target);
    const seg = s && t ? clipEdge(s, t, r) : null;
    if (!seg) continue;
    shafts.push(seg.shaft);
    heads.push(seg.head);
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
    {incidentEdges.map((e) => {
      const s = nodesById.get(e.source), t = nodesById.get(e.target);
      const seg = s && t ? clipEdge(s, t, NODE_RADIUS) : null;
      return seg ? (
        <path key={e.id} d={seg.shaft} data-highlighted="true" className="edge-highlighted" markerEnd="url(#arrow-highlight)" fill="none" />
      ) : null;
    })}
  </g>
)}
```

## 9. Multi-Pane Swipe Pagers: Zero-Reflow Drag & Gesture Hygiene

- **Layout & CSS**: `<header>` + `<nav>` (`<button type="button" aria-current={isActive ? 'page' : undefined}>`, not `role="tab"`) sit outside `<main className="pager-viewport">` (`touch-action: pan-y`). Track: `width: 100%; display: flex; transition-property: transform;` (`.pager-track[data-dragging="true"] { transition: none; }` and `.pager-track[data-dragging="true"] .pager-pane { visibility: visible; }`). Panes: `flex: 0 0 100%; width: 100%; height: 100%; contain: layout style;`.
- **Zero-Reflow rAF Drag & Synthetic-Event Safety**: Cache `clientWidth` once on start; update `trackRef.current.style.transform` in one coalesced `requestAnimationFrame` (**0** per-move `setState`/layout reads). Active-source dedup (`'pointer' | 'touch' | null` + ~400ms post-`touchend` mouse guard): **never** gate on `e.isPrimary`, ignore `pointerType === 'touch'`, abort on `e.buttons === 0`, `preventDefault()` on `pointerdown`, or read `e.touches[0]` on `touchend`. Attach cleanup-paired `window` move/up/cancel fallback listeners for pointer drags alongside `try/catch` `setPointerCapture` past ~12px:

```tsx
interface DragState {
  source: 'pointer' | 'touch'; pointerId: number | null;
  startX: number; startY: number; lastX: number; width: number;
  axis: 'pending' | 'x' | 'y'; captured: boolean;
}
// Start (onPointerDown / onTouchStart on <main className="pager-viewport">):
// Reject only if dragRef.current !== null, mouse within 400ms of touchend, or (mouse && button !== 0).
// Never check !e.isPrimary, ignore pointerType === 'touch', or call e.preventDefault().
// Read clientWidth once; for pointer drags attach window pointermove/pointerup/pointercancel.
function handleMove(x: number, y: number, el: HTMLElement | null) {
  const drag = dragRef.current;
  if (!drag) return;
  const dx = x - drag.startX, dy = y - drag.startY;
  drag.lastX = x;
  if (drag.axis === 'pending') {
    if (Math.hypot(dx, dy) < 10) return;
    drag.axis = Math.abs(dx) >= Math.abs(dy) ? 'x' : 'y';
    if (drag.axis === 'y') { finishDrag(false); return; }
    if (trackRef.current) trackRef.current.dataset.dragging = 'true';
    if (drag.source === 'pointer' && drag.pointerId !== null && !drag.captured && el) {
      drag.captured = true;
      try { el.setPointerCapture(drag.pointerId); } catch {}
    }
  }
  if (drag.axis !== 'x' || rafRef.current !== null) return;
  rafRef.current = requestAnimationFrame(() => {
    rafRef.current = null;
    const d = dragRef.current, track = trackRef.current;
    if (!d || !track) return;
    track.style.transform = `translate3d(${-activeIndexRef.current * d.width + (d.lastX - d.startX)}px, 0, 0)`;
  });
}
// Release/cancel (touchend passes e.changedTouches[0]?.clientX ?? drag.lastX):
function finishDrag(commit: boolean, endX?: number) {
  const drag = dragRef.current;
  dragRef.current = null;
  if (rafRef.current !== null) { cancelAnimationFrame(rafRef.current); rafRef.current = null; }
  detachWindowPointerListeners();
  let nextIndex = activeIndexRef.current;
  if (drag && commit && drag.axis === 'x') {
    const dx = (endX ?? drag.lastX) - drag.startX;
    const threshold = Math.min(60, Math.round(drag.width * 0.15));
    if (dx < -threshold && nextIndex < pageCount - 1) nextIndex += 1;
    else if (dx > threshold && nextIndex > 0) nextIndex -= 1;
  }
  if (trackRef.current) {
    delete trackRef.current.dataset.dragging;
    trackRef.current.style.transform = `translate3d(${-nextIndex * 100}%, 0, 0)`;
  }
  if (nextIndex !== activeIndexRef.current) onActiveChange(nextIndex);
}
```

- **Pane Isolation, Media Framing & Modals**: Keep active pane synchronously free of `inert`/`aria-hidden`/`visibility: hidden`; apply idle `visibility: hidden` only to inactive panes post-transition (`e.target === e.currentTarget && e.propertyName === 'transform'`; cancel settle timer on change; immediate settle under reduced motion). Size gallery cards with fixed `aspect-ratio` + `width: 100%; height: 100%; object-fit: cover; contain: layout style;` (**0** decode reflows), set `loading={index < 8 ? 'eager' : 'lazy'}` + `decoding="async"`, and avoid `content-visibility: auto` on lazy-image cards in transformed panes. Render modals/lightboxes outside the track via `<dialog>.showModal()` or `createPortal(..., document.body)`, capturing the trigger before setting `inert` on the app shell.
