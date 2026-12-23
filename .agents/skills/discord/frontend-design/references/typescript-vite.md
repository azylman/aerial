# TypeScript & Vite Hygiene

Strict TypeScript, runtime boundary validation, and Vite bundle discipline for React 19 frontends.

## 1. Strict `tsconfig.json` Compiler Baseline

Place these strict flags directly in the root `tsconfig.json` `compilerOptions`:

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
- **Route-Scoped Lazy Data Loading**: Do not eagerly download heavy secondary-tab datasets (large tables, logs, full graph topologies) at root mount when landing on the initial route. Fetch each heavy dataset when its tab or route activates (caching successful responses across tab switches). When persistent navigation chrome needs a badge count for an unvisited tab, derive it from the active summary/overview response or an API-documented lightweight count endpoint — never fire heavy endpoints or invent undocumented query parameters (such as `?limit=0`) on cold boot; omit the badge until the tab loads if no lightweight source exists.
- **Lazy State Initializers**: Pass a function to `useState(() => readSavedFilter())` for expensive computations or `localStorage` reads so they run once on mount.
- **Direct Concrete Imports**: Import from concrete modules (`./metrics/format`) rather than wide barrel `index.ts` re-exports to keep tree-shaking and HMR fast.
- **Code Splitting**: Lazy-load heavy secondary views, charts, or inspectors with `React.lazy` + `<Suspense>`:
  ```tsx
  const InspectorDrawer = lazy(() => import('./InspectorDrawer'));
  // Render inside <Suspense fallback={<PanelSkeleton />}><InspectorDrawer /></Suspense>
  ```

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

For large tables/feeds, mount only the visible slice + overscan inside a **height-bounded** scroll container (`flex: 1; min-height: 0; overflow-y: auto` inside a viewport-sized shell, or explicit `height`/`max-height`):

```ts
export function computeRowWindow(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan = 6,
) {
  const height = viewportHeight > 0 ? viewportHeight : rowHeight * 15;
  const start = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
  const end = Math.min(total, Math.ceil((scrollTop + height) / rowHeight) + overscan);
  return { start, end, topSpacerPx: start * rowHeight, bottomSpacerPx: Math.max(0, total - end) * rowHeight };
}
```

Attach `ResizeObserver` via a **callback ref** (`useState<HTMLElement | null>(null)`) so it attaches even after `loading`/`error` early returns (non-zero fallback preserves headless/jsdom rendering). Coalesce scroll reads via rAF, reset `scrollEl.scrollTop = 0` and scroll state on filter/sort changes, pair search input with `useDeferredValue`, lock column widths with single-line ellipsis cells, set `aria-rowcount`/`aria-rowindex`, and mark non-zero spacer rows `aria-hidden="true"` (or use a `translateY`-positioned track).

### Interactive SVG Graphs (Callback Refs, Culling, Zoom-LOD & Highlighting)

- Size `<svg width="100%" height="100%">` without a mismatched `viewBox`, transform one `<g transform={`translate(${cam.x} ${cam.y}) scale(${cam.k})`}>`, and attach `{ passive: false }` `wheel` zoom + `ResizeObserver` via a **callback ref** (`useState<SVGSVGElement | null>(null)`). Cache SVG bounds from `ResizeObserver`, coalesce pan/zoom via rAF, and precompute layout/paths once per dataset.
- Defer pan `setPointerCapture` past a small drag threshold and suppress trailing canvas `onClick` after drags so panning never clears node selection. Stop node click propagation, keep nodes keyboard-activatable (`tabIndex={0}`, `role="button"`, `Enter`/`Space`), set `pointer-events: none` on decorative edge labels/markers, and keep side inspection drawers non-inert.
- Cull offscreen nodes/edges in world space (non-zero fallback + edge AABB intersection) and **unmount** dense edge `<text>` labels when zoomed out or offscreen (never CSS-hide with `opacity: 0`/`display: none`):

```ts
export function computeWorldViewport(
  cam: { x: number; y: number; k: number },
  size: { width: number; height: number },
  pad = 80,
) {
  const w = size.width > 0 ? size.width : 1200;
  const h = size.height > 0 ? size.height : 720;
  return {
    minX: (-cam.x - pad) / cam.k,
    maxX: (w - cam.x + pad) / cam.k,
    minY: (-cam.y - pad) / cam.k,
    maxY: (h - cam.y + pad) / cam.k,
  };
}
```

```tsx
<g className="edges-base">
  {visibleUnselectedEdges.map((e) => (
    <path key={e.id} d={e.path} className={selectedNodeId ? 'edge-dimmed' : 'edge-default'} />
  ))}
</g>
{selectedNodeId ? (
  <g className="edges-highlighted">
    {incidentEdges.map((e) => (
      <path key={e.id} d={e.path} data-highlighted="true" className="edge-highlighted" />
    ))}
  </g>
) : null}
```
