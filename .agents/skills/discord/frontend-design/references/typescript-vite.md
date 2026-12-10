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
- **Pre-Compute Hot Render Fields Without ICU Cold-Starts**: Parse ISO timestamps once into numeric `timestampMs` (`Date.parse`), pre-format display timestamps using lightweight `Date` getters + zero-padding (`padStart(2, '0')` — avoiding synchronous `Intl.DateTimeFormat` / `Intl.NumberFormat` ICU cold-start overhead on hot dashboard or lazy modal paths), and pre-compute lowercase search haystacks inside the boundary parser so hydrating, sorting, and filtering 100+ items stays well under the `50ms` Long Task budget under 4x CPU throttling.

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
- **Single `vite.config.ts` with React Compiler + Vitest**: Install `babel-plugin-react-compiler` in `devDependencies` and keep the plugin wired in the single `vite.config.ts`:
  ```ts
  import { defineConfig } from 'vitest/config';
  import react from '@vitejs/plugin-react';

  export default defineConfig({
    plugins: [react({ babel: { plugins: ['babel-plugin-react-compiler'] } })],
    test: { environment: 'jsdom' },
  });
  ```
- **Fixed-Height List Windowing (Zero-Dependency, JSDOM-Safe)**: Cap mounted DOM rows to `WINDOW_ROWS + OVERSCAN * 2` inside a bounded scroll container (`max-height: 480px; overflow-y: auto; overscroll-behavior: contain; contain: layout style;`), with fixed-height rows (`box-sizing: border-box`, no `gap` on `<ul>`, `min-width: 0` text ellipsis) and zero mount-time `clientHeight` layout reads:
  ```tsx
  const ROW_HEIGHT = 72;
  const WINDOW_ROWS = 8; // covers a <= 480px viewport without reading clientHeight on mount
  const OVERSCAN = 4;

  const scrollRef = useRef<HTMLDivElement>(null);
  const [startRow, setStartRow] = useState(0);
  const maxStart = Math.max(0, filtered.length - WINDOW_ROWS);
  const clampedStart = Math.min(startRow, maxStart);
  const startIndex = Math.max(0, clampedStart - OVERSCAN);
  const endIndex = Math.min(filtered.length, clampedStart + WINDOW_ROWS + OVERSCAN);
  const visibleItems = filtered.slice(startIndex, endIndex);

  // In filter/search event handlers: setStartRow(0); if (scrollRef.current) scrollRef.current.scrollTop = 0;
  // In onScroll: const next = Math.floor(e.currentTarget.scrollTop / ROW_HEIGHT);
  //              setStartRow((prev) => (prev === next ? prev : next));
  // On <ul>: style={{ paddingTop: startIndex * ROW_HEIGHT, paddingBottom: (filtered.length - endIndex) * ROW_HEIGHT }}
  // On each <li>: style={{ height: ROW_HEIGHT }} aria-setsize={filtered.length} aria-posinset={startIndex + i + 1}
  ```

## 5. Vite Client Env & Secret Safety

Never place API keys, bearer tokens, signing secrets, or passwords in `VITE_*` environment variables—Vite statically inlines every `import.meta.env.VITE_*` reference into the public client JS bundle. Reserve `VITE_*` strictly for non-secret public configuration and route authenticated requests through a same-origin backend proxy (`/api/...`).
