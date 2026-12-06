---
name: technical-writing
description: TRIGGER — read FIRST when authoring, refactoring, splitting, formatting, or auditing READMEs, multi-page docs/, static HTML/CSS documentation portals or sites (index.html, docs/*.html, styles.css, WCAG 2.2 AA), tutorials, how-to guides, API/CLI/config references, architecture explanations, or inline SVG diagrams — load this skill before writing or editing any Markdown, HTML, or CSS doc file even if you have already started exploring the workspace.
---

# Technical writing

## Non-Negotiable Checklist

- **Sentence-case headings everywhere**: Exactly one `<h1>`/`#` per page, sequential levels (no skips), and strict sentence case (`Quick start`, `Configuration reference`, `Architecture overview` — never Title Case; capitalize only the first word, proper nouns, acronyms, and first word after a colon/number).
- **Clean 4-quadrant split (Diátaxis)**: Never dump all doc types into one `README.md`. Keep `README.md` as a concise landing page with working relative links to dedicated pages:
  - **Tutorial**: Numbered steps, expected output/checkpoints, and cleanup.
  - **How-to guide**: Dedicated **Prerequisites** (or **Before you begin**) heading/section, pre-action warning/caution *immediately before* every destructive command, a verification step, and an explicit rollback/recovery section.
  - **Reference**: Dense Markdown specification tables, exact types/defaults/constraints, minimal config example (e.g. YAML), and **100% of real CLI flags, config keys, defaults, env vars, and HTTP routes** verified directly against source code (purge all stale values).
  - **Explanation / Architecture**: Design rationale, trade-offs, and accessible inline `<svg>` (`role="img"`, `aria-label`, child `<title>`) — zero procedural command walkthroughs or config dumps.
- **Prose & links**: Concise sentences (procedural ≤20 words, prose ≤25 words), zero dismissive/filler words (`simply`, `just`, `easily`, `obviously`, `clearly`, `merely`, `straightforward`, `basically`, `trivial`), `<UPPER_SNAKE_CASE>` placeholders, descriptive link text (never `click here` / `read more` / raw URLs).
- **Web docs (WCAG 2.2 AA) & public sanitization**: Semantic landmarks (`<header>`, `<nav aria-label>`, `<main>`, `<footer>`), skip-to-main link, `:focus-visible` outline (never bare `outline: none`), `>= 4.5:1` contrast in both light and dark themes, decorative `<svg aria-hidden="true">`, and zero leaked PII, personal emails/addresses, secrets, or internal codenames.

## Core workflow

Follow these five steps in order whenever you create, edit, or audit technical documentation.

### 1. Classify the Document (Diátaxis)

Assign every page to **one** primary Diátaxis quadrant before writing or editing. Do not mix quadrants on the same page; link across quadrants instead.

- **Tutorial** (learning-oriented): Guide a newcomer through a safe, repeatable end-to-end journey. Use step cards, explicit checkpoints, and expected output after every step.
- **How-to Guide** (task-oriented): Solve a concrete operational goal for a practitioner. Use numbered steppers, prerequisites at the top, and pre-action warnings before destructive steps.
- **Reference** (information-oriented): Describe the machinery accurately and tersely. Use dense specification tables, exact types, defaults, constraints, and minimal examples.
- **Explanation** (understanding-oriented): Clarify architecture, trade-offs, and mental models. Use accessible SVG diagrams, narrative prose, and design rationale without step-by-step commands.

See [references/diataxis-and-templates.md](references/diataxis-and-templates.md) for the full 4-quadrant matrix and page templates.

### 2. Structure with Templates and Inverted Pyramid

- **Lead with the outcome**: State what the page covers or what the reader will accomplish in sentence 1 (Inverted Pyramid).
- **Front-load safety and setup**: Place prerequisites, required permissions, and destructive-action warnings *before* the step that triggers them—never after.
- **Follow The Good Docs Project templates**: Use consistent section skeletons for Tutorials, How-to Guides, References, Explanations, and Troubleshooting pages.
- **Apply progressive disclosure**: Put the common path first; move edge cases, advanced flags, and deep internals into dedicated subsections or linked reference pages.

See [references/diataxis-and-templates.md](references/diataxis-and-templates.md) for complete section templates.

### 3. Enforce Clarity and Style (ASD-STE100 + Google Style)

Apply Simplified Technical English (**ASD-STE100**) and the **Google Developer Documentation Style Guide** to every sentence:

- **One instruction per sentence** in procedures; keep procedural sentences ≤20 words and descriptive sentences ≤25 words.
- **Active voice, present tense, second person ("you")**: Write "Run `make test`" instead of "The tests can be run by the user."
- **Consistent terminology**: Pick one canonical term per concept and use it everywhere.
- **Strict semantic formatting**:
  - `` `code` `` for identifiers, file paths, commands, CLI flags, config keys, environment variables, HTTP routes, and literal values.
  - **Bold** for UI labels, buttons, tabs, and menu items.
  - `<PLACEHOLDER>` (uppercase inside angle brackets, in inline code when inside commands) for user-supplied values.
- **Descriptive link text**: Name the destination ("Read the [Configuration Reference](...)"), never "click here" or "read more."
- **Zero dismissive words**: Remove "simply", "just", "easily", "obviously", "clearly", "merely", and "straightforward".

See [references/style-and-clarity.md](references/style-and-clarity.md) for full rules and before/after examples.

### 4. Verify Web Documentation Accessibility (WCAG 2.2 AA)

When authoring or auditing web documentation sites, components, or diagrams:

- **Landmarks and navigation**: Provide `<header>`, `<nav>`, `<main>`, and `<footer>` landmarks plus a keyboard-accessible "Skip to main content" link.
- **Heading hierarchy**: Exactly one `<h1>` per page; descend sequentially (`h1` → `h2` → `h3`) without skipping levels.
- **Contrast**: Meet at least `4.5:1` contrast for normal text and `3:1` for large text and UI components in both dark and light themes.
- **Keyboard focus**: Ensure every interactive control has a visible `:focus-visible` ring and full keyboard operability.
- **Accessible SVG diagrams**: Add `role="img"`, a concise `aria-label`, and a child `<title>` element to every informative SVG; mark purely decorative SVGs with `aria-hidden="true"`.

See [references/accessibility-and-verification.md](references/accessibility-and-verification.md) for the complete WCAG 2.2 AA checklist.

### 5. Ground Everything in Source (Docs-as-Code)

- **Verify against live source**: Confirm every config key, CLI flag, environment variable, HTTP route, schema field, and symbol against the actual codebase before writing or updating docs. Remove or correct stale references immediately.
- **Sanitize public documentation**: Keep public-facing docs (`README.md`, handbooks, web sites) 100% generic and domain-agnostic—zero personal names, addresses, handles, secrets, or internal service codenames.
- **Automated prose linting (optional)**: Pair manual review with **Vale** (`vale`) configured with `Google` and `write-good` style packages to catch passive voice, wordiness, and banned terms in CI.

See [references/accessibility-and-verification.md](references/accessibility-and-verification.md) for the Docs-as-Code verification checklist, sanitization rules, and Vale overview.

## Reference Guides

- [references/diataxis-and-templates.md](references/diataxis-and-templates.md) — Diátaxis 4-quadrant matrix, visual forms, anti-patterns, and The Good Docs Project page templates.
- [references/style-and-clarity.md](references/style-and-clarity.md) — ASD-STE100 sentence rules, Google Developer Style semantic formatting, banned words, link text, and Inverted Pyramid / Progressive Disclosure examples.
- [references/accessibility-and-verification.md](references/accessibility-and-verification.md) — WCAG 2.2 AA web docs checklist, Docs-as-Code source verification, public-doc sanitization, and Vale integration.
