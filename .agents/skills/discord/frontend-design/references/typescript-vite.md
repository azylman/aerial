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

## 6. Document Head, Favicon & External Override Stylesheets

Always declare an explicit icon in `index.html` (static file in `public/` or inline SVG data URI) so browsers do not fire a 404 request for `/favicon.ico` on cold boot:

```html
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover" />
  <meta name="theme-color" content="#0f172a" />
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='6' fill='%230f172a'/%3E%3C/svg%3E" />
</head>
```

When an app supports an optional runtime or operator override stylesheet (e.g., `/custom.css`), never inject `<link>` elements imperatively with `document.createElement` inside React components. Instead, combine CSS cascade layers with a post-order Vite HTML transform so unlayered external rules always supersede bundled styles in both dev and production:

```css
/* src/styles/app.css — unlayered rules in an external override sheet always win */
@layer app {
  :root { --surface: #0f172a; --ink: #f8fafc; }
  body { background: var(--surface); color: var(--ink); }
}
```

```ts
// vite.config.ts — ensure the external stylesheet link appears last in <head>
import type { Plugin } from 'vite';

function appendOverrideStylesheet(href: string): Plugin {
  return {
    name: 'append-override-stylesheet',
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        return html.replace('</head>', `  <link rel="stylesheet" href="${href}" />\n  </head>`);
      },
    },
  };
}
```

## 7. Precision-Matched Timers (`visibilitychange`-Synced)

Match timer cadence to the displayed unit. For minute-resolution clocks or coarse timestamps, schedule a one-shot `setTimeout` aligned to the next minute boundary and resynchronize on `visibilitychange` (a global browser lifecycle subscription, paired with cleanup) instead of polling with a 1Hz `setInterval`:

```ts
import { useEffect, useState } from 'react';

const MINUTE_FORMAT = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
});

function formatMinute(now: Date): string {
  return MINUTE_FORMAT.format(now);
}

export function useMinuteClock(): string {
  const [label, setLabel] = useState<string>(() => formatMinute(new Date()));

  useEffect(() => {
    let timerId: number | undefined;

    const armNextTick = () => {
      window.clearTimeout(timerId);
      if (document.hidden) return;
      const msUntilNextMinute = 60_000 - (Date.now() % 60_000) + 50;
      timerId = window.setTimeout(() => {
        setLabel(formatMinute(new Date()));
        armNextTick();
      }, msUntilNextMinute);
    };

    const handleVisibility = () => {
      if (document.hidden) {
        window.clearTimeout(timerId);
      } else {
        setLabel(formatMinute(new Date()));
        armNextTick();
      }
    };

    armNextTick();
    document.addEventListener('visibilitychange', handleVisibility);
    return () => {
      window.clearTimeout(timerId);
      document.removeEventListener('visibilitychange', handleVisibility);
    };
  }, []);

  return label;
}
```

Returning the formatted string ensures React bails out if a resync produces identical text.

## 8. Multi-Pane Pager Geometry & Modal Isolation

For horizontal multi-pane views, keep the track width at `100%` and size each pane to `flex: 0 0 100%` so `translate3d(${-activeIndex * 100}%, 0, 0)` translates by exactly one viewport width for any pane count. Hide idle off-screen panes with boolean `inert`, `aria-hidden`, and `visibility: hidden` (restoring `visibility: visible` while dragging or transitioning) so off-screen content never leaks into accessibility queries while preserving scroll state:

```css
.app-shell {
  display: grid;
  grid-template-rows: auto 1fr; /* header stays in flow, never overlays pane targets */
  height: 100dvh;
  overflow: hidden;
}
.pager-viewport { overflow: hidden; min-height: 0; touch-action: pan-y; }
.pager-track {
  display: flex;
  width: 100%;
  height: 100%;
  transition-property: transform;
  transition-duration: 240ms;
  transition-timing-function: ease-out;
}
.pager-pane { flex: 0 0 100%; min-width: 100%; height: 100%; overflow-y: auto; overscroll-behavior: contain; }
.pager-pane[data-idle-hidden="true"] { visibility: hidden; }
```

```tsx
// Pass a real boolean to React 19 `inert` (never string "false")
<section
  className="pager-pane"
  inert={isInactive}
  aria-hidden={isInactive}
  data-idle-hidden={isInactive && !isTransitioning}
>
  {children}
</section>
```

For modal overlays, prefer native `<dialog>` opened with `showModal()` (which renders in the browser top layer and automatically marks background content inert) or wrap the main shell with `inert={isModalOpen}` and `aria-hidden={isModalOpen}` alongside a portal modal, restoring focus to the triggering control on close.
