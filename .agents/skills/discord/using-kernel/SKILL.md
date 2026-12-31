---
name: using-kernel
description: >-
  Use whenever browsing or automating websites with kernel / kernel-mcp browser
  tools (including Amazon shopping, form fills, 1Password logins, CDP session
  hygiene, and human verification handoff), and whenever asked to read,
  summarize, discuss, or resolve bot-protected URLs such as Reddit (/s/ share
  links, comments, or subreddit posts) instead of curl or search_web.
---

# Using Kernel

Guidelines and procedures for driving containerized Chromium via Playwright/Patchright MCP (`kernel-mcp`) connected over CDP to `kernel-browser` (`onkernel/chromium-headful`) on web properties with active anti-bot fingerprinting and human verification systems.

## Core Principles

- **Native Browser Signals**: Rely on native Chromium feature toggles rather than runtime prototype patching whenever possible. `kernel-browser` (`onkernel/chromium-headful`) owns browser identity, User-Agent, client hints, and runtime stealth flags natively without CDP overrides or runtime prototype patching.
- **Trusted Event Dispatch**: Drive UI actions through Patchright/Playwright MCP interaction tools (`browser_click`, `browser_type`, `browser_press_key`) rather than synthetic DOM scripts so events stay trusted (`event.isTrusted === true`).
- **Shared Browser Context & Tab Hygiene**: `kernel-mcp` runs with `--shared-browser-context` against the persistent `kernel-browser` profile, so all connected clients share one positional tab list without an automatic idle reaper or 8-tab cap. Serialize browser actions across concurrent sessions, always call `browser_tabs` (`action: "list"`) immediately before any `select` or `close` (closing another tab shifts positional indices), and close temporary tabs (`browser_tabs` with `action: "close"`) promptly when finished so stale checkout or session tabs do not pile up.
- **Autonomous-First Execution**: Complete logins, form fills, and multi-step flows autonomously using the 1Password CLI (`op`) without enforced human-in-the-loop (HITL) gates; reserve live user handoff strictly for when automation is genuinely stuck (e.g., CAPTCHAs, interactive 2FA challenges, or unrecoverable UI blockers).
- **Fail-Closed Page Reads**: A failed fetch, timeout, bot block, or partial DOM/snapshot render never proves an item is out-of-stock, closed, deleted, or unchanged—surface the read failure explicitly instead of inferring negative state.
- **Cheap HTTP/API Preflight & Remote Image Checks**: Before spinning up a browser tab, prefer cheap public HTTP/API endpoints or `search_web` when the target is not bot-protected or JS-rendered. When fetching or inspecting remote images, send an appropriate `Referer` header when hotlink-protected and verify file-magic bytes (e.g., PNG/JPEG/WebP signatures) so HTML error pages or login walls are never treated as valid images.

## Automation Procedure

### 1. Browser Connection & Session Hygiene
1. `kernel-mcp` connects remotely via `--cdp-endpoint` to `kernel-browser` (`browser.aerial:9222`), which launches Chromium natively without `--enable-automation` and persists profile state across restarts.
2. Do not inject User-Agent overrides or JavaScript prototype-patching init scripts.
3. Inspect open tabs with `browser_tabs` (`action: "list"`) before opening duplicate tabs to the same site.

### 2. Navigation, Tabs & Page Readiness
1. **Tab Lifecycle**: Always call `browser_tabs` (`action: "list"`) immediately before `action: "select"` or `action: "close"` because concurrent tab closures shift positional indices in the shared browser context. Use `action: "new"` to open a tab for a new task, `action: "select"` (with `index`) to switch active tabs, and `action: "close"` (with `index`) promptly when finished (there is no idle reaper or 8-tab cap).
2. **Serialized Actions per Active Tab**: Serialize navigation and interaction tool calls on the active tab to avoid race conditions, aborted loads, and stale snapshot `target` values (snapshot output labels each element `[ref=eN]`; pass that identifier as `target`).
3. **Top-Level & History Navigation**: Use `browser_navigate` for top-level URL loads and `browser_navigate_back` for history navigation (or in-page `browser_click` links) instead of repeated cold `browser_navigate` calls.
4. **Homepage vs. Explicit / Search-Discovered Links**: For general browsing, shopping, or account/order tasks on bot-protected sites (e.g. Amazon), start from the main landing page (e.g. `https://www.amazon.com`) and navigate via on-page search and clicks rather than guessing or constructing deep-links. When following an explicit user-provided link or a URL discovered via `search_web` (including grounding redirect URLs and Reddit `/s/` shortlinks) on other sites, call `browser_navigate` directly with that URL, let redirects resolve, read page structure and text via `browser_snapshot`, and confirm the resolved URL and title match the target before replying. Amazon product (`/dp/`, `/gp/product/`), search (`/s`), cart, and order-history (`/your-orders`, `/gp/your-account/order-history`, `/gp/css/order-history`) deep-links are denied by the PreToolUse guard even when user-provided or search-discovered: stay on Amazon if already there (or load `https://www.amazon.com`), click Returns & Orders or search the ASIN or product via the on-page search box, and use `browser_click`. Direct navigation is only allowed for the Amazon homepage and sign-in (`/ap/signin`).
5. **Confirm Readiness & Completeness**: After navigating or interacting, inspect the returned `browser_snapshot` (or call `browser_snapshot` directly) to confirm the target page loaded and interactive element targets are present before continuing. If a page appears truncated, lazy-loaded, or blocked by a challenge, report the limitation explicitly rather than inferring missing content.

### 3. Interaction, Snapshots & Visual Checks
1. **Snapshot-First Interaction (`target` Parameter)**: Call `browser_snapshot` to inspect the page's accessibility tree (elements are printed with `[ref=eN]`). Pass that identifier as `target` (with optional `element` description) into `browser_click` and `browser_type` (and re-snapshot after navigation or DOM changes, because old `target` values become stale).
2. **Keyboard Actions & Forms**: Use `browser_type` to enter text into input fields (passing `submit: true` only when you intentionally want to submit the form; `kernel-mcp` defaults `slowly: true` for per-character typing on all sites, clearing the field first so it ends up containing exactly `text`; multi-line text or text over 500 characters defaults to `slowly: false` (fill) to avoid stray Enter presses and timeouts; pass `slowly: false` to force fill, or explicit `slowly: true` to append keystrokes to existing text), and `browser_press_key` for navigation/submission keys (e.g., `Enter`, `Escape`, `PageDown`, `Tab`).
3. **Overlays & Side-Sheets**: Inspect intermediate UI overlays (e.g., warranty add-ons, cookie banners, or side-sheets) via `browser_snapshot` and dismiss them explicitly with `browser_click` before continuing.
4. **Visual Screenshots (Opt-In)**: Keep `browser_snapshot` as the fast default. Call `browser_take_screenshot` only when visual layout, `<canvas>`, WebGL, custom SVG maps, charts, or ambiguous verification gates cannot be resolved from the accessibility snapshot alone.
5. **Subagent Offloading for Long Visual Flows**: Offload long (15+ step) visual browsing flows to a short-lived subagent so accumulated screenshots do not bloat the main Discord thread context window. Return only the structured outcome or final URL/confirmation to the parent thread.
6. **File Uploads (`browser_file_upload`)**: When a page opens a file chooser modal, call `browser_file_upload` with `paths` containing absolute local file path(s) in the agent pod under `/data/brain`, `/data/runtimes/<runtime>/.gemini/{antigravity-cli,antigravity}/brain/<conversation>`, `/tmp`, or `/dev/shm` (copy files from other paths such as `/data/scratch` into `/tmp` or a conversation brain directory first; credential, `.config`, `.claude`, `.codex`, `.gemini`, `.local`, `.muse`, `.system_generated`, `turn_env`, and `.env` paths are rejected). `eri`'s MCP proxy rewrites `paths` into in-band `files` payloads over CDP (up to 2.5 MiB total per call; omit `paths` or pass `[]` to cancel). Raw `paths` sent directly to `kernel-mcp` are rejected.

### 4. Autonomous Credential Fill via 1Password CLI (`op`)
1. When a site requires authentication, handle login autonomously via `/usr/local/bin/op` rather than prompting the user for credentials or handoff.
2. Resolve the Infisical project slug first via `infisical-mcp` (`list-projects`), then fetch `1PASSWORD_SERVICE_ACCOUNT_TOKEN` via `get-secret` (`projectSlug: "<resolved-slug>"`, `environmentSlug: "default"`, `secretPath: "/"`, `secretName: "1PASSWORD_SERVICE_ACCOUNT_TOKEN"`) and export it as `OP_SERVICE_ACCOUNT_TOKEN` when invoking `op` (do not read `/secrets/1PASSWORD_SERVICE_ACCOUNT_TOKEN` directly, as `/secrets` is `0440` root-only, and never invoke `op` without `OP_SERVICE_ACCOUNT_TOKEN` or it will block on an interactive `[Y/n]` prompt).
3. Discover and retrieve credentials from the `Aerial` vault into a `0600` temp file so plaintext passwords never print to stdout or transcripts:
   ```bash
   umask 077
   OP_SERVICE_ACCOUNT_TOKEN="<token>" op item list --vault Aerial --format json
   OP_SERVICE_ACCOUNT_TOKEN="<token>" op item get "<item>" --vault Aerial --fields label=username,label=password --reveal --format json > /tmp/op-cred.json
   ```
4. Snapshot the login form via `browser_snapshot`, inject credentials into the field `target` identifiers via `browser_type` (never calling `browser_take_screenshot` with sensitive fields visible), then immediately remove `/tmp/op-cred.json` (`rm -f /tmp/op-cred.json`).

### 5. Last-Resort Live Browser Handoff
1. Require human intervention as little as possible—never pause for routine logins, navigation, or enforced HITL confirmation steps that can be completed autonomously.
2. Escalate to live handoff **only when genuinely stuck**:
   - Interactive CAPTCHA, Cloudflare Turnstile, or anti-bot human verification screen.
   - Out-of-band MFA/2FA challenge that cannot be satisfied automatically.
   - Unrecoverable UI state after exhausting snapshot inspection and Patchright MCP interaction.
3. When stuck, immediately pause automated actions and select the blocked tab via `browser_tabs` (`action: "select"`, `index`) so it is active in Neko. Check if a public browser stream URL is configured in the cluster (such as an external `HTTPRoute` / `Ingress` hostname for `kernel-browser` in Kubernetes or the browser service entry in `/share/aerial-config/homepage/services.yaml`). Notify the user with that public URL if configured alongside the LAN fallback `http://browser.aerial/`, and wait for confirmation before resuming.

### 6. Checkout & 2FA Hygiene
1. **Close Checkout Tabs Before Manual Handoff**: When handing a manual purchase or checkout link to the user to complete on their own device, close the active automated checkout tab (`browser_tabs` with `action: "close"`, `index`) first so stale cart locks or competing sessions do not interfere.
2. **Control Return Is Not Purchase Approval**: When the user finishes a CAPTCHA, login, or MFA handoff and returns browser control, treat that strictly as unblocking navigation—never as implicit approval to submit a payment, place an order, or commit a financial transaction.
3. **Scoped 2FA & Zero-OTP Retention**: During scoped 2FA code lookups (e.g., reading a verification email or SMS), request at most **1** resend if no code arrives. Never echo raw OTP codes in chat replies, and never store them in memory, scratch files, or logs.

## Avoid / Friction Rules

- **Never use CDP `Emulation.setUserAgentOverride` or JavaScript prototype-patching init scripts**, because they desynchronize main-thread and WebWorker fingerprints and introduce detectable prototype leaks.
- **Never use synthetic `element.click()` or programmatic value assignment**, because anti-bot event handlers inspect `event.isTrusted` and reject synthetic DOM events.
- **Never stamp temporary `data-*` attributes or mutate third-party DOM nodes to tag click targets**, because DOM mutations can be detected by anti-bot `MutationObserver` hooks; use `browser_snapshot` element identifiers passed as `target` to `browser_click` / `browser_type` instead.
- **Never call `browser_take_screenshot` while passwords, 2FA/OTP codes, or payment card/CVV numbers are visible**, because screenshots bypass `kernel-mcp`'s text redaction (`--codegen none`, `[REDACTED_CARD]` for 13–16 digit card numbers, process-wide `[REDACTED_SECRET]` for typed/autofilled passwords and sensitive fields, and field-level blanking for sensitive snapshot inputs including short CVV/PIN values) and capture sensitive field pixels.
- **Never issue parallel navigations on the same active tab**, because concurrent requests abort in-flight loads and trigger WAF rate-limiting signatures.
- **Never navigate directly to Amazon product, search, cart, or order-history deep-links** (including user-provided or `search_web`-discovered ones); the PreToolUse guard denies them because cold deep-links trigger AWS WAF checkpoints. Start at `https://www.amazon.com`, click Returns & Orders or search on-page, and use `browser_click`. Only the homepage and sign-in (`/ap/signin`) are allowed for direct navigation.
- **Never navigate to legacy or undocumented integration endpoints (e.g., `/gp/aws/cart/add.html`)**, because bot-detection heuristics flag legacy endpoints as crawler honeypots.
- **Never use `curl`, `wget`, or HTTP client scripts against `reddit.com` or `redd.it`**.
- **Never rewrite Reddit URLs to `old.reddit.com`**—always use regular `www.reddit.com` (legacy `old.reddit.com` triggers Reddit's network security anti-bot block even when `www.reddit.com` loads normally).
- **Never guess or fabricate thread contents from `search_web` when a fetch fails**—report that the link could not be opened instead of speculating.
- **Never attempt programmatic CAPTCHA solving**, because automated challenge solving violates access control guardrails and triggers account security flags.
