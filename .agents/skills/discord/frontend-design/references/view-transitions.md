# React 19.3+ View Transitions (`<ViewTransition>`)

Adapted from `vercel-labs/agent-skills` (`vercel-react-view-transitions`). Use when implementing native browser `document.startViewTransition` animations in React `>= 19.3` without third-party animation libraries.

## 1. When to Use & Priority Order

Every `<ViewTransition>` must communicate a spatial relationship or continuity:
1. **Shared Element (`name`)**: Morphing an item into its detail view (e.g., tapping a calendar event card to morph into the event detail modal).
2. **Suspense Reveal (`enter` / `exit`)**: Content arriving asynchronously.
3. **List Identity (per-item `<ViewTransition key={id}>`)**: Reordering existing items smoothly.
4. **State Change (`enter` / `exit`)**: Conditional UI appearing or disappearing inside a `startTransition`.
5. **Directional Navigation (`addTransitionType`)**: Ordered sequence transitions (`nav-forward` / `nav-back`); never use directional slides for unordered lateral tab switches.

## 2. Core Rules & Placement Invariants

- **Activation Requirement**: `<ViewTransition>` only animates updates wrapped in `startTransition`, `useDeferredValue`, or `Suspense`. Plain synchronous `setState` updates snap immediately without animating.
- **Never Call `document.startViewTransition` Manually**: React coordinates `view-transition-name` assignment and snapshot timing internally.
- **Direct DOM Wrapper Placement**: `<ViewTransition>` only activates `enter`/`exit` when placed **directly above the DOM node**—wrapping a `<div>` around `<ViewTransition>` suppresses `enter`/`exit`:
  ```tsx
  import { ViewTransition, startTransition, addTransitionType } from 'react';

  // Correct: <ViewTransition> wraps the DOM element directly
  {isOpen && (
    <ViewTransition default="none" enter="modal-in" exit="modal-out" share="morph">
      <div className="modal-card">...</div>
    </ViewTransition>
  )}
  ```
- **Explicit Trigger Opt-In**: Set `default="none"` on `<ViewTransition>` and opt into strictly the desired triggers (`enter`, `exit`, `update`, `share`) so background data refreshes never trigger unexpected full-subtree cross-fades.
- **Directional Transition Types**:
  ```tsx
  startTransition(() => {
    addTransitionType(direction === 'next' ? 'nav-forward' : 'nav-back');
    setActivePage(nextPage);
  });
  ```
- **CSS Pseudo-Elements & Reduced Motion**: Style `::view-transition-old(.class)`, `::view-transition-new(.class)`, and `::view-transition-group(.class)`, and disable or shorten movement under `@media (prefers-reduced-motion: reduce)`.
