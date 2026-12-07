# Discord Multimodal Visual Media & Image Delivery Standards

1. **Native Discord Attachments**:
   - Visual media referenced via `![Alt Text](/path/to/image.png)` is sandboxed (`brain/<id>/`, `scratch/`, `/data/brain/`, `/data/runtimes/`, `/tmp/`, `/dev/shm/`, plus internal `http://*.aerial` URLs) and delivered via Discord multipart. Remote URLs remain standard markdown links.

2. **Modality Triage**:
   - **Proactive Visual Default**: Default to rendering a headless PNG via `data-visualization` (`vl-convert` / `d2`) attached via `![Alt Text](/path/to/image.png)` paired with a concise 2–4 line takeaway whenever a reply would otherwise reach for a Markdown table or dump multi-dimensional numeric bullets, topologies, or comparison matrices.
   - **When to Stay Plain Text / Code**: Keep plain text for 1–3 scalar numbers and quick checks, and strictly NEVER embed code snippets, diffs, configs, logs, or stack traces as images (use code blocks).
