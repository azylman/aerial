# Accessibility, Verification, and Docs-as-Code

## WCAG 2.2 AA Checklist for Web Documentation

Audit every web documentation layout, component, and diagram against these WCAG 2.2 AA requirements:

### 1. Page Structure and Landmarks
- [ ] Every page defines semantic landmarks: `<header>`, `<nav aria-label="...">`, `<main id="main-content">`, and `<footer>`.
- [ ] Multiple `<nav>` regions (for example, primary navigation, sidebar, and breadcrumbs) each have a distinct `aria-label`.
- [ ] Exactly one `<h1>` appears per page, matching the page topic.
- [ ] Heading levels descend sequentially (`h1` → `h2` → `h3` → `h4`) with zero skipped levels. Never choose a heading tag solely for visual font size.

### 2. Keyboard Navigation and Focus
- [ ] A **Skip to main content** link is the first focusable element in `<header>` or `<body>`, visible on `:focus` / `:focus-visible`, targeting `#main-content`.
- [ ] Every interactive element (links, buttons, theme toggles, search inputs, copy-code buttons, disclosure toggles) is reachable by `Tab` and operable with `Enter` or `Space`.
- [ ] Every interactive element renders a high-contrast `:focus-visible` outline (at least `2px` solid with `2px` offset) that is never suppressed by `outline: none` without a visible replacement.
- [ ] Target sizes for primary interactive controls meet at least `24×24 CSS px` (WCAG 2.2 SC 2.5.8).

### 3. Color Contrast and Dual-Theme Support
- [ ] Body text and inline links meet **≥4.5:1** contrast, and large text (`≥18pt` / `24px`, or bold `≥14pt` / `18.66px`) meets **≥3:1** contrast against their background in **both** dark and light themes (SC 1.4.3).
- [ ] UI components, icons, borders, meaningful graphics, and focus indicators meet **≥3:1** contrast (SC 1.4.11).
- [ ] Color is never the sole indicator of meaning (pair status colors with text labels or icons; underline or clearly distinguish inline links from surrounding body text).

### 4. Accessible SVG Diagrams and Media
- [ ] Informative inline `<svg>` diagrams include `role="img"`, a concise `aria-label` (or `aria-labelledby`), and a direct child `<title>` element describing the diagram's purpose.
- [ ] Purely decorative icons and SVGs include `aria-hidden="true"` and `focusable="false"`.
- [ ] Raster images include concise, descriptive `alt` text (or `alt=""` if purely decorative).
- [ ] Code blocks include a clear language label and an accessible copy button (`aria-label="Copy code"` with live confirmation such as `aria-live="polite"`).

---

## Docs-as-Code Source Verification Checklist

Treat documentation with the same rigor as production code. Before finalizing any doc change:

1. **Verify every symbol and path**: Confirm every file path, directory, Go/TypeScript/Rust symbol, and script name exists in the repository at the cited location.
2. **Verify every config key and default**: Check the struct definition or schema file for exact key names, types, and default values. Never guess or rely on memory.
3. **Verify every CLI command and flag**: Inspect the CLI entry point or `--help` output to confirm every subcommand and flag is real and current.
4. **Verify every HTTP route and port**: Confirm routes, HTTP methods, and default ports against router registrations and manifests.
5. **Test code snippets and links**: Ensure example YAML/JSON/commands are syntactically valid and internal relative links resolve to existing files or anchors.
6. **Run repository verification**: Run the repository's verification script (such as `./scripts/verify.sh --staged`) and any documentation site typecheck/unit tests before submitting.

---

## Public Documentation Sanitization Rules

Public-facing documentation (`README.md`, public handbooks, web documentation sites, and reusable skills) must remain **100% generic and domain-agnostic**:

- **Zero personal data**: Never include real names, personal email addresses, home addresses, private handles, or family/household specifics.
- **Zero internal service codenames**: Describe public capabilities by their functional role (for example, "HTTP gateway", "scheduler", "memory engine", "build orchestrator", "voice pipeline") rather than internal project codenames.
- **Zero secrets or private endpoints**: Use RFC 2606 / RFC 5737 placeholder domains (`example.com`, `192.0.2.1`) and `<PLACEHOLDER>` tokens for credentials, webhooks, and API keys.

---

## Optional Automated Prose Linting with Vale

For repositories that want automated style enforcement in CI, [Vale](https://vale.sh/) lints Markdown and MDX prose against configurable style packages:

- **Recommended packages**: `Google` (Google Developer Documentation Style Guide) and `write-good` (passive voice, weasel words, wordiness).
- **Example `.vale.ini`**:

```ini
StylesPath = .vale/styles
MinAlertLevel = suggestion

Packages = Google, write-good

[*.{md,mdx}]
BasedOnStyles = Vale, Google, write-good
```

- Run `vale sync` once to download the configured style packages into `.vale/styles`, then run `vale README.md docs/` locally or in CI to catch passive voice, banned dismissive words, and inconsistent capitalization automatically.
