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

Guidelines and procedures for driving headless or containerized Chromium sessions via Chrome DevTools Protocol (CDP) on web properties with active anti-bot fingerprinting and human verification systems.

## Core Principles

- **Native Browser Signals**: Rely on native Chromium feature toggles rather than runtime prototype patching whenever possible. Kernel-browser (onkernel/chromium-headful) owns browser identity, User-Agent, client hints, and runtime stealth flags natively without CDP overrides or runtime prototype patching.
- **Trusted Event Dispatch**: Drive UI actions through CDP input dispatchers to guarantee `event.isTrusted === true`.
- **Per-Tab Isolation & Serialization**: Each managed tab (`tab_id`) runs in its own isolated CDP session multiplexed over Chromium's browser-level WebSocket. Always start with `browser_open_tab(url?)` to obtain a `tab_id`, pass `tab_id` to all subsequent tab-scoped calls, and call `browser_close_tab(tab_id)` when finished (15-minute idle reaper, 8-tab cap). Open separate tabs in parallel for concurrent lookups, and serialize actions only within a single `tab_id`.
- **Autonomous-First Execution**: Complete logins, form fills, and multi-step flows autonomously using the 1Password CLI (`op`) without enforced human-in-the-loop (HITL) gates; reserve live user handoff strictly for when automation is genuinely stuck (e.g., CAPTCHAs, interactive 2FA challenges, or unrecoverable UI blockers).
- **Fail-Closed Page Reads**: A failed fetch, timeout, bot block, or partial DOM render never proves an item is out-of-stock, closed, deleted, or unchanged—surface the read failure explicitly instead of inferring negative state.
- **Cheap HTTP/API Preflight & Remote Image Checks**: Before spinning up a headless browser tab, prefer cheap public HTTP/API endpoints or `search_web` when the target is not bot-protected or JS-rendered. When fetching or inspecting remote images, send an appropriate `Referer` header when hotlink-protected and verify file-magic bytes (e.g., PNG/JPEG/WebP signatures) so HTML error pages or login walls are never treated as valid images.

## Automation Procedure

### 1. Browser Instance & CDP Initialization
1. Launch Chromium without `--enable-automation` so that `navigator.webdriver` defaults naturally to `false`.
2. Configure software WebGL rendering flags when running headless or containerized without dedicated GPUs:
   ```bash
   --use-gl=angle --use-angle=swiftshader --enable-unsafe-swiftshader --ignore-gpu-blocklist --disable-blink-features=AutomationControlled
   ```
3. Connect to Chromium's browser-level CDP WebSocket (`/json/version`) and attach per-tab flattened sessions via `Target.attachToTarget` (`flatten: true`) without calling `Emulation.setUserAgentOverride`, `Emulation.setFocusEmulationEnabled`, `Page.addScriptToEvaluateOnNewDocument`, or `Page.enable`.
4. Avoid invoking `Runtime.enable` on bot-protected domains to avoid triggering anti-bot console and stack trace introspection traps.

### 2. Navigation, Tabs & Page Readiness
1. **Tab Lifecycle**: Always open an isolated tab with `browser_open_tab(url?)` -> `{tab_id, url, title}`, pass that mandatory `tab_id` to every tab-scoped tool, and call `browser_close_tab(tab_id)` when finished (enforced by a 15-minute idle reaper and an 8-tab cap). Use `browser_list_tabs` to inspect managed tabs, and reserve `browser_focus_tab(tab_id)` strictly for bringing a tab to the front in Neko during human CAPTCHA/2FA handoff.
2. **Parallel Tabs vs. Per-Tab Serialization**: For concurrent lookups, open separate tabs via parallel `browser_open_tab` calls instead of serializing onto one shared tab. Serialize navigation and tool actions only within a single `tab_id` to avoid race conditions and abort signals.
3. **Background Reads vs. Foreground Interaction**: Reads and loads (`browser_open_tab`, `browser_navigate`, `browser_back`, `browser_get_content`, `browser_snapshot`) run in the background without stealing focus. Interactive actions (`browser_click`, `browser_type`, `browser_press_key`, `browser_scroll`) and `browser_screenshot` briefly activate the target tab to provide real `visible` / `hasFocus()` signals and reliable compositor rendering.
4. Use top-level page navigation APIs (`browser_navigate`) rather than invoking in-page `fetch` or `XMLHttpRequest` loops.
5. Prefer `browser_back` for in-page history navigation (or in-page `browser_click`) over repeated cold `browser_navigate` calls.
6. When `browser_click` opens a popup or new tab, it returns `opened_tab_id` and `opened_url` automatically—continue interacting with that `opened_tab_id` directly (or inspect managed tabs with `browser_list_tabs`).
7. Await `document.readyState === 'complete'` and verify the presence of explicit target selectors via `browser_get_content` or `browser_snapshot` before proceeding, pacing interactions naturally.
8. **Homepage vs. Explicit / Search-Discovered Links**: For general browsing, shopping, or account/order tasks on bot-protected sites (e.g. Amazon), start from the main landing page (e.g. `https://www.amazon.com`) and navigate via on-page search and clicks rather than guessing or constructing deep-links. When following an explicit user-provided link or a URL discovered via `search_web` (including grounding redirect URLs and Reddit `/s/` shortlinks, which is often faster for search and product/thread analysis), call `browser_navigate` directly with that URL, let redirects resolve, extract text with `browser_get_content` (respecting the 15,000-char truncation / `maxLength` / `selector` rule below), and confirm the resolved URL and title match the target before replying. If a direct deep-link hits a cold-session bot gate on a strict site like Amazon, fall back to loading its homepage first and searching on-page.
9. **Extracting Full Page Content (`browser_get_content`)**:
   - `browser_get_content` defaults to 15,000 characters and appends `...[truncated]` when the page exceeds `maxLength`.
   - After calling `browser_scroll` to load additional content or whenever `...[truncated]` appears, call `browser_get_content` again with a larger `maxLength` or a narrower `selector` targeting the relevant container so newly loaded content is not cut off.
   - If the extracted text is still truncated or incomplete, explicitly state in your reply that the summary is partial.

### 3. User Interaction, Scrolling & Form Submission
1. Use `browser_snapshot` only for read-only interactive element, attribute, and viewport coordinate discovery (such as controls that expand more content) or verification-gate detection without mutating the DOM—not as a substitute for reading full page text.
2. Dispatch mouse interactions via CDP `Input.dispatchMouseEvent` sequence (`mouseMoved`, `mousePressed`, `mouseReleased`) or `kernel-mcp` (`browser_click`), passing either a CSS `selector` (with optional `text` substring and `index`) or direct viewport `x`/`y` coordinates.
3. Scroll pages via `browser_scroll` for native CDP wheel scrolling rather than injecting JS scroll scripts.
4. Type text into input fields using CDP `Input.insertText` or `kernel-mcp` (`browser_type`) rather than assigning DOM node `value` directly.
5. Handle intermediate UI overlays (e.g., warranty add-ons or side-sheets) by inspecting them via `browser_snapshot` and dismissing them explicitly before continuing.
6. **Hybrid Visual Loop Mode (Opt-In)**: Keep DOM-first (`browser_get_content` / `browser_snapshot`) as the fast default. When visual layout, `<canvas>`, WebGL, custom SVG maps, or shadow-DOM overlays matter, opt into single-round-trip captures by passing `screenshot: true` on `browser_click`, `browser_type`, `browser_press_key`, or `browser_scroll` (or calling PNG `browser_screenshot`) with an optional server-side `overlay` (zero DOM mutation):
   - Use `overlay: "grid"` for `<canvas>`, WebGL, custom SVG maps, and shadow-DOM content to read CSS-pixel `x`/`y` coordinates directly (or use the plain screenshot with `x`/`y` clicks).
   - Use `overlay: "boxes"` for complex interactive light-DOM UIs to receive numbered bounding boxes plus compact CSS-pixel `{index, tag, text, x, y}` metadata matching `Input.dispatchMouseEvent`. `boxes` queries light-DOM elements only (`document.querySelectorAll`) and does not pierce shadow roots, so an absent box never proves a shadow-DOM control is missing.
   - When `browser_click` opens a popup (`opened_tab_id`), the returned screenshot still captures the opener tab—switch subsequent calls to `opened_tab_id` (and capture it separately if needed).
   - If a screenshot or overlay fails after an action succeeded, `kernel-mcp` still returns `isError: false` with `screenshot_error` or `overlay_error`—do not blindly retry non-idempotent mutations.
7. **Subagent Offloading for Long Visual Flows**: Offload long (15+ step) visual browsing flows to a short-lived subagent so accumulated PNG screenshots do not bloat the main Discord thread context window. Return only the structured outcome or final URL/confirmation to the parent thread.

### 4. Autonomous Credential Fill via 1Password CLI (`op`)
1. When a site requires authentication, handle login autonomously via `/usr/local/bin/op` rather than prompting the user for credentials or handoff.
2. Resolve the Infisical project slug first via `infisical-mcp` (`list-projects`), then fetch `1PASSWORD_SERVICE_ACCOUNT_TOKEN` via `get-secret` (`projectSlug: "<resolved-slug>"`, `environmentSlug: "default"`, `secretPath: "/"`, `secretName: "1PASSWORD_SERVICE_ACCOUNT_TOKEN"`) and export it as `OP_SERVICE_ACCOUNT_TOKEN` when invoking `op` (do not read `/secrets/1PASSWORD_SERVICE_ACCOUNT_TOKEN` directly, as `/secrets` is `0440` root-only, and never invoke `op` without `OP_SERVICE_ACCOUNT_TOKEN` or it will block on an interactive `[Y/n]` prompt).
3. Discover and retrieve credentials from the `Aerial` vault into a `0600` temp file so plaintext passwords never print to stdout or transcripts:
   ```bash
   umask 077
   OP_SERVICE_ACCOUNT_TOKEN="<token>" op item list --vault Aerial --format json
   OP_SERVICE_ACCOUNT_TOKEN="<token>" op item get "<item>" --vault Aerial --fields label=username,label=password --reveal --format json > /tmp/op-cred.json
   ```
4. Inject credentials into the page via CDP `Input.insertText` or `browser_type`, then immediately remove `/tmp/op-cred.json` (`rm -f /tmp/op-cred.json`).

### 5. Last-Resort Live Browser Handoff
1. Require human intervention as little as possible—never pause for routine logins, navigation, or enforced HITL confirmation steps that can be completed autonomously.
2. Escalate to live handoff **only when genuinely stuck**:
   - Interactive CAPTCHA, Cloudflare Turnstile, or anti-bot human verification screen.
   - Out-of-band MFA/2FA challenge that cannot be satisfied automatically.
   - Unrecoverable UI state after exhausting standard DOM inspection and CDP interaction.
3. When stuck, immediately pause automated actions and call `browser_focus_tab(tab_id)` to bring the tab to the foreground in Neko (suspending its idle reaper during handoff). Check if a public browser stream URL is configured in the cluster (such as an external `HTTPRoute` / `Ingress` hostname for `kernel-browser` in Kubernetes or the browser service entry in `/share/aerial-config/homepage/services.yaml`). Notify the user with that public URL if configured alongside the LAN fallback `http://browser.aerial/`, and wait for confirmation before resuming.

### 6. Checkout & 2FA Hygiene
1. **Close Checkout Tabs Before Manual Handoff**: When handing a manual purchase or checkout link to the user to complete on their own device, close the active automated checkout tab (`browser_close_tab(tab_id)`) first so stale cart locks or competing sessions do not interfere.
2. **Control Return Is Not Purchase Approval**: When the user finishes a CAPTCHA, login, or MFA handoff and returns browser control, treat that strictly as unblocking navigation—never as implicit approval to submit a payment, place an order, or commit a financial transaction.
3. **Scoped 2FA & Zero-OTP Retention**: During scoped 2FA code lookups (e.g., reading a verification email or SMS), request at most **1** resend if no code arrives. Never echo raw OTP codes in chat replies, and never store them in memory, scratch files, or logs.

## Avoid / Friction Rules

- **Never use CDP `Emulation.setUserAgentOverride` or JavaScript prototype-patching init scripts** (such as `Page.addScriptToEvaluateOnNewDocument` patching `Function.prototype.toString`, `navigator.webdriver`, or WebGL/WebGPU proxies), because they desynchronize main-thread and WebWorker fingerprints and introduce detectable prototype leaks.
- **Never subscribe to CDP `Runtime.enable` on anti-bot targets**, because modern anti-bot scripts install getter traps on console/stack trace methods that detect active Runtime domain listeners.
- **Never use synthetic `element.click()` or programmatic value assignment**, because anti-bot event handlers inspect `event.isTrusted` and reject synthetic DOM events.
- **Never stamp temporary `data-*` attributes or mutate third-party DOM nodes to tag click targets**, because DOM mutations can be detected by anti-bot `MutationObserver` hooks; use `browser_snapshot` for read-only discovery and `browser_click` with `selector`+`text`/`index` or direct `x`/`y` coordinates instead.
- **Never pass `screenshot: true` on `browser_type` when entering passwords, 2FA/OTP codes, or payment card/CVV numbers**, because screenshots bypass text PII redaction and would capture sensitive field pixels.
- **Never issue parallel page navigations or bulk fetch requests on a single CDP tab**, because concurrent requests abort in-flight requests and trigger WAF rate-limiting signatures.
- **Never guess or construct Amazon product, search, or cart deep-links from scratch**, because fabricated or cold-session search/cart URLs are more likely to trigger bot challenges and missing session state; use URLs explicitly provided by the user or discovered via `search_web` (falling back to `https://www.amazon.com` if a cold session is challenged).
- **Never navigate to legacy or undocumented integration endpoints (e.g., `/gp/aws/cart/add.html`)**, because bot-detection heuristics flag legacy endpoints as crawler honeypots.
- **Never use `curl`, `wget`, or HTTP client scripts against `reddit.com` or `redd.it`**.
- **Never rewrite Reddit URLs to `old.reddit.com`**—always use regular `www.reddit.com` (legacy `old.reddit.com` triggers Reddit's network security anti-bot block even when `www.reddit.com` loads normally).
- **Never guess or fabricate thread contents from `search_web` when a fetch fails**—report that the link could not be opened instead of speculating.
- **Never attempt programmatic CAPTCHA solving**, because automated challenge solving violates access control guardrails and triggers account security flags.
