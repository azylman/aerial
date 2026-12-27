# Shared Component Library & Tailwind CSS v4 Migration Design

## Objective

Build a shared React 19 component library (`@aerial/ui` at `web/ui`) using Tailwind CSS v4, Base UI (`@base-ui/react`), and Storybook 11 grounded in `web/theme/aerial-tokens.css`, and migrate all four first-party React applications (Desktop, Setup Wizard, Console, Site) to zero legacy stylesheets with deterministic CI enforcement.

## Architecture & Contracts

### 1. Root pnpm Workspace & Single Lockfile

- Root `pnpm-workspace.yaml` covers `web/ui`, `services/console/ui`, `services/setup-wizard/ui`, `web/site`, and `apps/desktop/frontend`.
- A single root `pnpm-lock.yaml` replaces all per-app lockfiles and workspace files, ensuring consistent React 19 deduplication and avoiding lockfile collisions across parallel migration PRs.
- `MODULE.bazel` translates the root `pnpm-lock.yaml` once through `aspect_rules_js` (`npm.npm_translate_lock(name = "npm", ...)`), replacing the previous per-app npm repositories (`console_ui_npm`, `setup_wizard_ui_npm`, `site_npm`).
- `.bazelignore` continues excluding `apps/desktop`; Bazel targets cover `//web/ui`, `//services/console/ui`, `//services/setup-wizard/ui`, and `//web/site`. Desktop builds and CI install from the repo root with `pnpm install --frozen-lockfile --filter aerial-desktop-ui...`.

### 2. Package Contract (`@aerial/ui` at `web/ui`)

- Package exports `"." -> "./src/index.ts"` and `"./styles/theme.css" -> "./src/styles/theme.css"` so Vite and TypeScript compile TypeScript source directly with HMR and single React 19 resolution.
- Runtime dependencies: `@base-ui/react` (`>= 1.10.0`, not legacy `@base-ui-components/react`), `clsx`, and `tailwind-merge`.
- Peer dependencies: `react` (`^19.0.0`) and `react-dom` (`^19.0.0`).
- Tooling dependencies: `tailwindcss` (`>= 4.3.5`), `@tailwindcss/vite` (`>= 4.3.5` for native Vite 8 support), `storybook` (`11.x`), `@storybook/react-vite` (`11.x`), `vitest`, and `typescript` (`7.x`).
- Strict `tsconfig.json` matches all four consuming apps: `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`, `noFallthroughCasesInSwitch`, `noImplicitOverride`, `noUnusedLocals`, and `noUnusedParameters`.
- Bazel targets in `web/ui/BUILD.bazel`: `ui_js`, `typecheck_test`, `ui_test`, and `storybook_dist`.

### 3. Single Source of Truth Tokens (`web/ui/src/styles/theme.css`)

- `web/ui/src/styles/theme.css` imports `@aerial-theme/aerial-tokens.css` and maps `--ae-*` semantic variables into Tailwind v4 `@theme inline`:
  - `--color-canvas`, `--color-surface`, `--color-surface-elevated`, `--color-border`
  - `--color-ink`, `--color-ink-muted`
  - `--color-accent`, `--color-ok`, `--color-info`, `--color-warn`, `--color-danger`
- Hex colors are never duplicated inside `web/ui`; any missing semantic token is added to `web/theme/aerial-tokens.css`.
- Storybook 11 (`.storybook/preview.ts`) provides a toolbar toggle switching `data-theme` between `dark` (Catppuccin Mocha) and `light` (Polar Slate & Cobalt).

### 4. Component API Contract

- **Pure primitives** (`Button`, `IconButton`, `Badge`, `Banner`, `Card`, `CopyButton`, `Switch`): flat components supporting `size="sm" | "md"` density scales and `className` pass-through merged via `cn`.
- **Interactive Base UI primitives** (`Dialog`, `Drawer`, `Tabs`, `Select`, `Tooltip`, `Field`): composable compound sub-parts (for example, `Tabs.Root`, `Tabs.List`, `Tabs.Tab`, `Tabs.Panel`; `Drawer.Root`, `Drawer.Portal`, `Drawer.Backdrop`, `Drawer.Popup`, `Drawer.Header`, `Drawer.Title`, `Drawer.Body`, `Drawer.Close`) with `className` pass-through on every slot and `keepMounted` support where required (Console TabBar and Drawer).

### 5. Incremental CSS Migration Pattern

- While an app still contains legacy `.css` files, its `src/index.css` imports Tailwind without Preflight:
  ```css
  @import "tailwindcss/theme.css" layer(theme);
  @import "tailwindcss/utilities.css" layer(utilities);
  @import "@aerial/ui/styles/theme.css";
  @source "<relative-path-to>/web/ui/src";

  #root {
    isolation: isolate;
  }
  ```
- In the app's final migration chunk (when all legacy `.css` files are deleted), `src/index.css` switches to full `@import "tailwindcss";` (enabling Preflight), retaining only non-utility rules (`@keyframes`, Console's `html.motion-ready` gate, and `#root { isolation: isolate; }`).

### 6. Guardrails & Verification

- Respect `prefers-reduced-motion`; never run infinite CSS animations on initial mount (preserving Console's `html.motion-ready` first-paint budget).
- Never lower existing Vitest coverage thresholds (Console, Setup Wizard, Site, and `@aerial/ui` maintain >= 95%).
- CI guardrail (final chunk) blocks re-introduction of legacy stylesheets outside `web/theme/aerial-tokens.css`, `web/ui/src/styles/theme.css`, and each app's `src/index.css`.

## Rollout Plan (12 Chunks)

1. Scaffold root pnpm workspace, `@aerial/ui`, Storybook 11, and CI/Bazel wiring.
2. Build pure UI primitives and stories in `web/ui`.
3. Build Base UI interactive compound primitives and stories in `web/ui`.
4. Migrate Desktop frontend off legacy CSS.
5. Migrate Setup Wizard shell and core steps.
6. Finish Setup Wizard migration and delete legacy CSS.
7. Migrate Console shell and shared chrome.
8. Migrate Console builds, schedules, and tasks views.
9. Finish Console telemetry/memory views and enable Tailwind Preflight.
10. Migrate Site landing views to Tailwind.
11. Finish Site handbook migration and delete legacy CSS.
12. Add deterministic CI guardrail blocking legacy CSS regressions.
