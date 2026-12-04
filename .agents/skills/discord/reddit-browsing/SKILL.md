---
name: reddit-browsing
description: >-
  Use whenever asked to read, summarize, discuss, or resolve any Reddit URL
  (including /s/ share links, comments, or subreddit posts)—use kernel browser
  tools instead of curl or web search.
---

# Reddit Browsing

Use the `kernel` MCP browser tools to read and summarize Reddit threads, posts, and comments.

## Why Browser Tools Are Required

- Bare HTTP clients (`curl`, `wget`, `python-requests`, etc.) are blocked by Reddit with HTTP 403 via TLS and bot fingerprinting.
- `search_web` does not reliably index `/s/` share shortlinks or freshly posted threads.

## Procedure

1. **Navigate**: Call `browser_navigate` on `ServerName: "kernel"` with the exact Reddit URL (including `/s/...` share links, which redirect to canonical `/comments/...` URLs).
2. **Extract Content**: Call `browser_get_content` on `ServerName: "kernel"` to read post body and comment text.
   - `browser_get_content` defaults to 15,000 characters and appends `...[truncated]` when the page exceeds `maxLength`. After calling `browser_scroll` to load additional comments, or whenever `...[truncated]` appears, call `browser_get_content` again with a larger `maxLength` or a narrower `selector` targeting the comments container so newly loaded comments are not cut off. If the extracted text is still truncated or incomplete, explicitly state in your reply that the summary is partial.
   - Use `browser_snapshot` (`ServerName: "kernel"`) only to locate interactive elements (such as controls that expand more comments) or to recognize a verification gate—not as a substitute for reading post and comment text.
3. **Verify Target**: Confirm the resolved URL and post title match the intended thread before replying.
4. **Serialize Browser Actions & Respect Gates**: Keep browser tab actions serialized so concurrent navigations or snapshots do not race in the shared session. If Reddit presents an interactive CAPTCHA or human-verification gate, stop and report the block rather than attempting to bypass it.

## Hard Prohibitions

- **Never** use `curl`, `wget`, or HTTP client scripts against `reddit.com` or `redd.it`.
- **Never** guess or fabricate thread contents from `search_web` when a fetch fails—report that the link could not be opened instead of speculating.
