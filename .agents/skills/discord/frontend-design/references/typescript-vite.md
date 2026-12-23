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

## 5. Head Hygiene, Override Stylesheets & Precision Timers

- **Zero-404 Favicon (`index.html`)**: Always include a valid `<link rel="icon">` (either an inline SVG data URI or a real static file in `public/`) so browsers never issue a failing `GET /favicon.ico` 404 request on cold boot:
  ```html
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23111827'/%3E%3C/svg%3E" />
  ```
- **Declarative Override Stylesheets (Zero Imperative DOM Injection)**: Never append `<link rel="stylesheet">` via `document.createElement` / `document.getElementById` inside React components. Wrap built-in app CSS in `@layer app { ... }` so unlayered operator overrides automatically win at any specificity, and append the override `<link>` after Vite's bundled CSS at build/serve time using a post-order `transformIndexHtml` plugin in `vite.config.ts`:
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
- **Minute-Boundary Wall Clock (Zero Idle 1Hz Polling)**: When displaying minute-precision time (`HH:MM`) or dates, align a single-shot `setTimeout` to the next minute boundary and store the formatted string (never a `1000ms` `setInterval` or raw `Date` state):
  ```ts
  const TIME_FMT = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });

  export function useMinuteClock(): string {
    const [label, setLabel] = useState(() => TIME_FMT.format(Date.now()));
    useEffect(() => {
      let timer: ReturnType<typeof setTimeout> | undefined;
      const scheduleNext = () => {
        if (!document.hidden) {
          timer = setTimeout(sync, 60_000 - (Date.now() % 60_000) + 50);
        }
      };
      const sync = () => {
        setLabel(TIME_FMT.format(Date.now()));
        scheduleNext();
      };
      const onVisibility = () => {
        if (timer !== undefined) clearTimeout(timer);
        if (!document.hidden) sync();
      };
      scheduleNext();
      document.addEventListener('visibilitychange', onVisibility);
      return () => {
        if (timer !== undefined) clearTimeout(timer);
        document.removeEventListener('visibilitychange', onVisibility);
      };
    }, []);
    return label;
  }
  ```

## 6. Vite Client Env & Secret Safety

Never place API keys, bearer tokens, signing secrets, or passwords in `VITE_*` environment variables—Vite statically inlines every `import.meta.env.VITE_*` reference into the public client JS bundle. Reserve `VITE_*` strictly for non-secret public configuration and route authenticated requests through a same-origin backend proxy (`/api/...`).
