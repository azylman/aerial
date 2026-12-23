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

## 6. Document Head, Favicon & External Stylesheet Precedence

- **Zero-404 Favicon**: Always declare an inline SVG data-URI favicon in `index.html` (or place a static `favicon.ico` in `public/`) so browsers never log a `/favicon.ico` 404 on cold boot:
  ```html
  <link
    rel="icon"
    type="image/svg+xml"
    href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='6' fill='%231e293b'/%3E%3C/svg%3E"
  />
  ```
- **Declarative External Override Stylesheets**: When an application supports a deployment-provided external CSS override (such as an operator theme file), never inject `<link>` tags at runtime with `document.createElement` or `appendChild`. Instead, combine CSS cascade layers with a post-order Vite `transformIndexHtml` plugin so unlayered external overrides win deterministically in both dev and production builds:
  ```css
  /* src/styles/app.css — unlayered external rules always beat @layer app */
  @layer app {
    :root {
      --surface-bg: #111827;
      --surface-fg: #f8fafc;
    }
  }
  ```
  ```ts
  // vite.config.ts — omit the override <link> from index.html so this plugin appends it last
  import type { Plugin } from 'vite';

  function appendExternalStylesheet(href: string): Plugin {
    const tag = `<link rel="stylesheet" href="${href}" />`;
    return {
      name: 'append-external-stylesheet',
      transformIndexHtml: {
        order: 'post',
        handler(html) {
          return html.replace('</head>', `  ${tag}\n  </head>`);
        },
      },
    };
  }
  ```

## 7. Precision-Matched Boundary Timers

Never poll a minute-resolution display with a `1s` / 1Hz `setInterval`. Schedule a single `setTimeout` aligned to the next display boundary, resync immediately when the document returns to the foreground, and return the formatted string so React skips re-renders when the displayed value is unchanged:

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

    const armTimer = (now: Date) => {
      window.clearTimeout(timerId);
      if (document.hidden) return;
      const msUntilNextMinute =
        60_000 - (now.getSeconds() * 1000 + now.getMilliseconds()) + 50;
      timerId = window.setTimeout(tick, msUntilNextMinute);
    };

    const tick = () => {
      const now = new Date();
      const next = formatMinute(now);
      setLabel((prev) => (prev === next ? prev : next));
      armTimer(now);
    };

    const onVisibilityChange = () => {
      if (document.hidden) {
        window.clearTimeout(timerId);
      } else {
        tick();
      }
    };

    armTimer(new Date());
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      window.clearTimeout(timerId);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, []);

  return label;
}
```

Reserve 1Hz timers strictly for components that display seconds or live playback progress, and gate them on `document.hidden` via `visibilitychange` so background tabs incur zero timer wakes.

## 8. Multi-Pane Horizontal Pager & Modal Isolation

- **Shell & Track Geometry**: Keep persistent headers in normal flow via `display: grid; grid-template-rows: auto minmax(0, 1fr); height: 100dvh; overflow: hidden;` so headers never overlap pane controls. Give the horizontal flex track `display: flex; width: 100%; height: 100%;` and each pane `flex: 0 0 100%; width: 100%; min-width: 0; overflow-y: auto; overscroll-behavior: contain;`, translating the track with `transform: translate3d(calc(${-activeIndex * 100}% + var(--drag-x, 0px)), 0, 0)`. (Avoid sizing the track to `N * 100%`, which causes `-100%` transforms to overshoot by multiple viewports.)
- **Dual Input & Zero Layout Thrashing**: Wire both Pointer Events (`onPointerDown`/`Move`/`Up`/`Cancel`) and Touch Events (`onTouchStart`/`Move`/`End`/`Cancel`) behind a single active-source ref (`'pointer' | 'touch' | null`) so neither input modality is ignored and hybrid events never double-fire. Read container width once on gesture start (or via `ResizeObserver`), lock horizontal vs. vertical axis past a small directional dead-zone before calling `setPointerCapture` (preserving child button clicks and native vertical scroll via `touch-action: pan-y`), update `--drag-x` on the track ref inside `requestAnimationFrame` during active drags, and commit React state only on gesture end.
- **Inactive Pane & Modal Isolation**: Mark each non-active pane with React 19 boolean `inert={!isActive}` and `aria-hidden={!isActive}` (plus `visibility: hidden` when not actively dragging or transitioning) so off-screen nodes stay out of focus order and accessible queries. Render modal overlays via native `<dialog>` + `.showModal()`—or, when using a portal dialog (`role="dialog" aria-modal="true"`), set `inert` and `aria-hidden="true"` on the underlying app shell while open—and restore focus to the triggering control on close.
