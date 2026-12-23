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

## 6. Boundary-Aligned Wall-Clock & Visibility Hooks

Match timer cadence to the precision rendered on screen. For minute-resolution or coarser displays, avoid sub-minute `setInterval` loops; schedule a single-shot `setTimeout` aligned to the next display boundary, pause while `document.hidden` is `true`, and resync on `visibilitychange` (encapsulating the global `document` listener inside a hook with cleanup):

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

// Pass a module-scope formatter (using a hoisted Intl.DateTimeFormat) so React
// skips commits whenever the formatted display string is unchanged.
export function useMinuteClock(format: (now: Date) => string): string {
  const visible = useDocumentVisible();
  const [label, setLabel] = useState(() => format(new Date()));

  useEffect(() => {
    if (!visible) return;
    let timerId: ReturnType<typeof setTimeout> | undefined;

    const schedule = (): void => {
      const now = new Date();
      setLabel(format(now));
      const elapsedMs = now.getSeconds() * 1000 + now.getMilliseconds();
      const delayMs = 60_000 - elapsedMs + 50;
      timerId = setTimeout(schedule, delayMs);
    };

    schedule();
    return () => {
      if (timerId !== undefined) clearTimeout(timerId);
    };
  }, [visible, format]);

  return label;
}
```

## 7. Favicon Head Hygiene & Declarative Override Stylesheets

- **Zero Cold-Boot Favicon 404s**: Include an explicit `<link rel="icon">` in `index.html` (or place a static favicon under `public/`) so browsers never issue a failing `/favicon.ico` request on load:
  ```html
  <link rel="icon" href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'><rect width='16' height='16' rx='4' fill='%231e293b'/></svg>" />
  ```
- **Declarative Override Stylesheet Precedence**: Wrap built-in application styles inside `@layer app { ... }` so unlayered external/operator stylesheet rules always take precedence without specificity escalation. When source-order placement strictly after Vite's emitted CSS bundle is also required, inject the `<link rel="stylesheet">` via a post-order `transformIndexHtml` Vite plugin instead of imperatively mutating `document.head` at runtime:
  ```ts
  import type { Plugin } from 'vite';

  function appendOverrideStylesheet(href: string): Plugin {
    return {
      name: 'append-override-stylesheet',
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

## 8. Multi-Pane Pager Geometry & Modal Isolation

- **Non-Overlapping Shell & Track Geometry**: Reserve a dedicated grid row for persistent chrome (`display: grid; grid-template-rows: auto minmax(0, 1fr); height: 100dvh; overflow: hidden;`) so headers never overlap scrollable panes. Size the horizontal track to `display: flex; width: 100%; height: 100%;` with each pane at `flex: 0 0 100%; min-width: 100%;`, and translate strictly with compositor-only `transform: translate3d(${-activeIndex * 100}%, 0, 0)`. Cache container width at gesture start instead of reading layout inside move handlers.
- **Off-Screen Pane Isolation**: Keep mounted off-screen panes out of focus order, pointer hit-testing, and accessibility queries by passing React 19 boolean `inert={!isActive}` and `aria-hidden={!isActive}`, and applying `visibility: hidden` once transitions settle (restoring `visibility: visible` while dragging or transitioning).
- **Modal Background Isolation**: Prefer native `<dialog>` opened with `.showModal()`, or pair a portal `role="dialog" aria-modal="true"` with `inert={isModalOpen}` and `aria-hidden={isModalOpen}` on the main app shell while open so background controls cannot intercept clicks, focus, or role queries. Restore focus to the trigger element on close.
