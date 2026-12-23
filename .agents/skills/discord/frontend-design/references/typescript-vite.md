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

- **Parallel Initial Fetches**: Fetch independent resources concurrently with `Promise.all` or `Promise.allSettled` instead of sequential `await` chains.
- **Lazy State Initializers**: Pass a function to `useState(() => readSavedFilter())` for expensive computations or `localStorage` reads so they run once on mount.
- **Direct Concrete Imports**: Import from concrete modules (`./metrics/format`) rather than wide barrel `index.ts` re-exports to keep tree-shaking and HMR fast.
- **Code Splitting**: Lazy-load heavy secondary views, charts, or inspectors with `React.lazy` + `<Suspense>`:
  ```tsx
  const InspectorDrawer = lazy(() => import('./InspectorDrawer'));
  // Render inside <Suspense fallback={<PanelSkeleton />}><InspectorDrawer /></Suspense>
  ```

## 5. Vite Client Env & Secret Safety

Never place API keys, bearer tokens, signing secrets, or passwords in `VITE_*` environment variables—Vite statically inlines every `import.meta.env.VITE_*` reference into the public client JS bundle. Reserve `VITE_*` strictly for non-secret public configuration and route authenticated requests through a same-origin backend proxy (`/api/...`).

## 6. HTML Head Hygiene & External Override Stylesheets

- **Zero Cold-Boot `/favicon.ico` 404**: Always include a valid `<link rel="icon">` in `index.html` (or place a static icon in `public/`). An inline SVG data URI requires zero extra network requests:
  ```html
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%231e293b'/%3E%3C/svg%3E" />
  ```
- **Declarative External Override Stylesheets (Zero Imperative DOM Injection)**: When an application supports a runtime theme or operator override stylesheet, never inject `<link>` tags at runtime with `document.createElement` or `document.getElementById`. Instead, pair CSS cascade layers with Vite's post-order HTML transform so external overrides win in both dev and production builds:
  ```css
  /* src/styles/app.css — wrap all built-in rules in a named layer */
  @layer app {
    :root {
      --color-bg: #0f172a;
      --color-text: #f8fafc;
    }
    body {
      background: var(--color-bg);
      color: var(--color-text);
    }
  }
  ```
  ```ts
  // vite.config.ts — append the external override <link> after Vite's bundled CSS
  import type { Plugin } from 'vite';

  function appendOverrideStylesheet(href: string): Plugin {
    return {
      name: 'append-override-stylesheet',
      transformIndexHtml: {
        order: 'post',
        handler() {
          return [{ tag: 'link', attrs: { rel: 'stylesheet', href }, injectTo: 'head' }];
        },
      },
    };
  }
  ```

## 7. Precision-Matched Clocks & Visibility-Gated Timers

Match timer cadence to the finest visible unit. For minute-resolution wall clocks or date readouts, schedule a single boundary-aligned `setTimeout` targeting the next minute rollover and re-sync on `visibilitychange` (global browser listeners inside `useSyncExternalStore` or `useEffect` with paired cleanup are the intended pattern). Subscribing to the formatted string ensures zero React commits while the displayed text is unchanged:

```ts
import { useSyncExternalStore } from 'react';

const MINUTE_FORMATTER = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
});

function formatCurrentMinute(): string {
  return MINUTE_FORMATTER.format(Date.now());
}

let currentMinuteText = formatCurrentMinute();
const listeners = new Set<() => void>();
let timerId: ReturnType<typeof setTimeout> | null = null;

function syncMinute(): void {
  const next = formatCurrentMinute();
  if (next !== currentMinuteText) {
    currentMinuteText = next;
    for (const listener of listeners) listener();
  }
}

function scheduleNextMinute(): void {
  if (timerId !== null) clearTimeout(timerId);
  if (listeners.size === 0 || document.hidden) {
    timerId = null;
    return;
  }
  const msUntilNextMinute = 60_000 - (Date.now() % 60_000) + 50; // small rollover buffer
  timerId = setTimeout(() => {
    syncMinute();
    scheduleNextMinute();
  }, msUntilNextMinute);
}

function onVisibilityChange(): void {
  if (document.hidden) {
    if (timerId !== null) {
      clearTimeout(timerId);
      timerId = null;
    }
  } else {
    syncMinute();
    scheduleNextMinute();
  }
}

function subscribeMinuteClock(listener: () => void): () => void {
  if (listeners.size === 0) {
    currentMinuteText = formatCurrentMinute();
    document.addEventListener('visibilitychange', onVisibilityChange);
  }
  listeners.add(listener);
  scheduleNextMinute();
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      if (timerId !== null) {
        clearTimeout(timerId);
        timerId = null;
      }
      document.removeEventListener('visibilitychange', onVisibilityChange);
    }
  };
}

export function useMinuteClock(): string {
  return useSyncExternalStore(subscribeMinuteClock, () => currentMinuteText);
}
```

## 8. Multi-Panel Horizontal Pagers & Modal Background Isolation

- **Pager Geometry (Any Panel Count `N`)**: Stack the top navigation header and the pager viewport as flex-column siblings (`height: 100dvh; display: flex; flex-direction: column; overflow: hidden;`) so the header never overlaps panel content. Size the flex track to `width: 100%` (never `calc(N * 100%)`, where `translateX(-100%)` overshoots by the entire track width) with each panel set to `flex: 0 0 100%; min-width: 100%; height: 100%; overflow-y: auto; overscroll-behavior: contain;`. Translate the track strictly via compositor-only `transform: translate3d(calc(${-activeIndex * 100}% + ${dragOffsetPx}px), 0, 0)`.
- **Dual Pointer + Touch Swipe Ergonomics**: Listen to both Pointer Events and Touch Events with active-input-source deduplication so touch devices and synthetic pointer/touch gestures both work without double-firing. On drag start, cache the viewport `clientWidth` once (never read layout geometry during move events). Apply `touch-action: pan-y` on the pager surface, lock gesture direction after a small initial displacement so vertical panel scrolling remains native, defer `setPointerCapture` until horizontal lock is confirmed (preventing swallowed clicks on interactive children), read `changedTouches` on `touchend`, and commit a slide change once horizontal displacement exceeds a reasonable drag threshold (e.g., a fraction of the cached container width).
- **Inactive Panel Isolation**: Pass React 19 boolean `inert={isInactive}` and `aria-hidden={isInactive}` on every inactive panel, and apply `visibility: hidden` when settled off-screen (keeping `visibility: visible` while dragging or transitioning) so off-screen controls and text cannot receive focus, match accessible queries, or incur background paint cost.
- **Modal Dialog Isolation**: Prefer native `<dialog>` opened with `.showModal()`, which promotes the modal to the browser top layer and renders the rest of the document inert automatically. When rendering a custom portaled modal (`role="dialog" aria-modal="true"`), apply boolean `inert={isModalOpen}` and `aria-hidden={isModalOpen}` to the main application shell container so controls behind the backdrop are excluded from keyboard focus and accessibility queries, and restore focus to the triggering element upon close.
