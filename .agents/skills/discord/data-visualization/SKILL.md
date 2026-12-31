---
name: data-visualization
description: >-
  TRIGGER — read FIRST when generating static charts, graphs, plots, data
  visualizations, metrics charts, or architecture, topology, flow, sequence,
  and ER diagrams, when authoring data or telemetry briefings,
  operational/reliability reviews, or multi-dataset reports from raw CSV, JSON,
  or notes (even when charts or diagrams are not explicitly requested), OR
  whenever a Discord reply would otherwise reach for a Markdown table or report
  benchmarks, RRSI matrices, latency/memory comparisons, metric trends, feature
  grids, or multi-service topologies — load this skill before writing specs,
  rendering images, or flattening structured data into bullet walls, even if
  you have already started exploring the workspace.
---

# Headless Data Visualization & Diagram Generation

Generate crisp, publication-grade static charts and diagrams headlessly using `vl-convert` and `d2`. Never spin up a headless browser (Playwright, Chromium, or `preview_server.py`) for static charts or diagrams.

## 1. Headless-First Tool Routing

Pick the tool from the artifact type:

- **Standard data charts (Vega-Lite)** — line, area, bar, stacked bar/area, scatter, boxplot, histogram, heatmap, waterfall, small multiples (default Discord frosted-glass workflow: render transparent SVG, wrap in the Section 4 frosted glass SVG frame, then rasterize at 2x):
  ```bash
  vl-convert vl2svg -i chart.vl.json -o chart.svg
  # Wrap chart.svg in the Section 4 frosted glass SVG frame -> framed.svg
  vl-convert svg2png -i framed.svg -o chart.png --scale 2
  ```
  (Quick standalone fallback without framing: `vl-convert vl2png -i chart.vl.json -o chart.png --scale 2` using the flat `#1e1e2e` config note in Section 4.)
- **Hierarchical, flow, or custom-layout charts (Full Vega)** — treemap, sunburst, Sankey, chord, force-directed, geo:
  ```bash
  vl-convert vg2svg -i chart.vg.json -o chart.svg
  # Wrap chart.svg in the Section 4 frosted glass SVG frame -> framed.svg
  vl-convert svg2png -i framed.svg -o chart.png --scale 2
  ```
  (Quick standalone fallback: `vl-convert vg2png -i chart.vg.json -o chart.png --scale 2`.)
- **Custom SVG to PNG**:
  ```bash
  vl-convert svg2png -i diagram.svg -o diagram.png --scale 2
  ```
- **Architecture, topology, sequence, and ER diagrams (D2)**:
  ```bash
  d2 validate diagram.d2
  d2 --layout elk --pad 32 diagram.d2 diagram.svg
  vl-convert svg2png -i diagram.svg -o diagram.png --scale 2
  ```
  Use `--layout dagre` for clean hierarchical trees/flows and `--layout elk` for dense multi-container architectures with cross-boundary edges.

- **Co-located workspace specs**: When producing a report, briefing, or multi-chart deliverable in a workspace, save declarative source specs (`.vl.json`, `.vg.json`, `.d2`) alongside their rendered `.png` outputs in the workspace directory (never hide specs in `/tmp/` or delete them after rendering). Reserve `/tmp/` strictly for ephemeral one-off Discord reply attachments.
- **No HTML report wrappers**: Deliver static briefs and reports as Markdown referencing standalone 2x `.png` visuals and their co-located declarative specs — never wrap static charts or reports in `.html` files.

## 2. Charts vs. Styled PNG Tables vs. Brief Text

Pick the lightest representation that preserves clarity without dumping bullet soup in Discord:

- **Render a chart** (`vl-convert vl2svg` / `vg2svg` + Section 4 frosted glass frame + `svg2png --scale 2`, or `vl2png` / `vg2png` for quick standalone exports) when visual patterns, rankings, distributions, correlations, or time trends carry the insight.
- **Render a styled PNG table** (`vl-convert svg2png --scale 2`) when exact multi-column scorecards, sparse feature matrices, or categorical comparisons read cleaner as a table than a chart. Build the SVG using the Section 4 frosted glass frame (`#181825` mantle backdrop with dual `#cba6f7` mauve / `#89b4fa` sapphire ambient radial glow, rounded `20px` frosted `#1e1e2e` card at `fill-opacity="0.78"` with soft drop shadow, top white specular wash, `1px` `#ffffff` `stroke-opacity="0.12"` hairline border, and `#ffffff` `stroke-opacity="0.18"` top specular rim), and style the table with a translucent inset header (`#ffffff` `fill-opacity="0.045"`, `rx="8"`), subtle zebra rows (`#ffffff` `fill-opacity="0.025"`, `rx="6"`), pill status badges (`0.15` fill, `0.35` stroke), `#cdd6f4` ink, `#a6adc8` muted ink, `#cba6f7`/`#a6e3a1`/`#f38ba8`/`#89b4fa` status accents, `Liberation Sans` font, and tabular numerals, then rasterize at 2x DPI.
- **Keep brief plain text** for 1–3 scalar values or simple pass/fail checks where an image would add friction.

## 3. Data-Driven Chart Selection

Select the visual form directly from the data structure and question—never wait for the user to name a chart type:

- **Change over time (1–5 series)**: Line chart (or subtle area for single cumulative volume). Use direct end-of-line labels or a clean top legend.
- **Ranked categories (especially long labels)**: Always use a sorted horizontal bar chart (`"mark": "bar"`, optionally layered with value `text` labels) with the category on **`y`** (`"type": "nominal"` or `"ordinal"`, `"sort": "-x"`) and the quantitative metric on **`x`** (`"type": "quantitative"`, `"scale": {"zero": true}`). Put shared `y` and `x` encodings at top-level `encoding` with explicit `"type"` and generous `axis.labelLimit` (`240`–`320`); never use vertical bars with rotated labels or dot/lollipop-only plots when comparing ranked bar magnitudes from zero.
- **Part-of-a-whole over time**: Stacked area (continuous/dense time) or stacked bar (discrete periods, `<= 5` segments).
- **Two-variable correlation**: Scatter plot with color/shape grouping and optional regression/reference line.
- **Distribution & outliers**: Boxplot, layered strip/jitter + summary, or faceted histograms.
- **2D discrete/periodic matrix** (e.g., hour-of-day vs. day-of-week, category × bucket): Use a `rect` heatmap with explicit **`x`**, **`y`**, and quantitative **`color`** encodings (never substitute `fill` for `color`, never use bubble-size-only punchcards, and never replace a 2D matrix with separate line charts). When layering `text` cell annotations over `rect`, place `x`, `y`, and quantitative `color` in top-level `encoding` and override text color in the `text` layer with a static/conditional `"value"` so color scales do not conflict. For continuous chronological trends across `> 5` entities, use faceted small multiples instead of a heatmap.
- **Sequential positive/negative bridge** (e.g., revenue/budget/latency delta): Waterfall chart using floating `y` and `y2` bars, distinct positive (`#a6e3a1`), negative (`#f38ba8`), and total (`#89b4fa`) fills, and value labels.
- **`> 5` series over chronological time** (e.g., 6+ hosts, services, regions, or metrics tracked across dates/timestamps): Always use native Vega-Lite faceted small multiples (top-level `facet` with `columns` + `spec`, `row`/`column` encoding, or `repeat`) with shared `x`/`y` axis scales. Never plot `> 5` series on a single un-faceted axis (even with muted highlight styling), never substitute a `rect` heatmap or stacked area chart, and never hand-roll a grid with `concat`/`vconcat`/`hconcat` of filtered sub-views.
- **Hierarchical proportions**: Full Vega treemap or partition (`vl-convert vg2png --scale 2`), or a faceted/grouped Vega-Lite breakdown when exact leaf comparison matters more than nested area.
- **Service topology, request flow, sequence, or ER schema**: D2 (`d2 --layout dagre|elk`) rendered to SVG and rasterized with `vl-convert svg2png --scale 2`.

## 4. Locked Aerial Theme Preset (Catppuccin Mocha Frosted Glass)

Uses a dark Catppuccin Mocha frosted-glass chart palette (`#181825` mantle canvas with ambient mauve/sapphire radial glow, `#1e1e2e` frosted card at `0.78` opacity, `#cdd6f4` ink, `#b4bcd0` / `#a6adc8` muted ink, `#cba6f7` / `#a6e3a1` / `#f38ba8` / `#fab387` / `#89b4fa` / `#94e2d5` accents), distinct from the UI's elevated `#313244` surface and neutral backdrop in `web/theme/aerial-tokens.css`.

Read `references/themes.md` for the full copy-paste templates before authoring specs:
- **Frosted Glass SVG Frame**: Render transparent chart SVG (`"background": "transparent"`, `"view": {"stroke": "transparent", "strokeWidth": 0}`), wrap in the `#181825` mantle + dual-glow + rounded `20px` `#1e1e2e` (`0.78` opacity) SVG frame, then rasterize via `vl-convert svg2png -i framed.svg -o chart.png --scale 2`.
- **Vega-Lite `config` & Faceted Small Multiples**: Use `Liberation Sans`, Catppuccin Mocha category/ramp/diverging ranges, and native `facet` with `width`/`height`/`encoding` inside `spec` (never top-level `encoding` alongside `facet`).
- **Full Vega (Treemaps / Hierarchies)**: Keep leaf fills dark (`#1e1e2e` / `#252538` or `fillOpacity: 0.16`) with `2px` accent strokes, and use Vega expression built-ins (`format()`, `round()`, `upper()`, `truncate()`), never JS member calls.
- **D2 Dark Theme Header**: Use `theme: 200` (never `theme-id`), integer `stroke-width` in `0`–`15`, and the shared `service` / `store` / `accent` / `warn` / `danger` / `edge` classes.

## 5. Analytical Writing Craft

When pairing charts or diagrams with commentary, reports, or telemetry briefings:

- **No boilerplate section headings**: Never use generic `Observation / Analysis / Recommendation` headers; write concrete, insight-led headings or direct prose.
- **No bare adjectives without numeric comparators**: Never write "fast", "slow", "high", "low", or "significant" without the exact value and baseline/comparator (e.g. "p95 latency rose from 140 ms to 410 ms", not "latency was significantly higher").
- **No process narration**: Never narrate tool steps ("I pulled the metrics...", "I checked the logs..."); state the findings directly.
- **Before/after values for `>= 500%` jumps**: Express extreme percentage spikes (`>= 500%`) as concrete before/after values or multiples (e.g. "from 2 to 18 errors (9x)" rather than "+800%").
- **Low-N guards**: Always surface small sample sizes explicitly (e.g. `n = 4`) and avoid extrapolating percentages or trends from tiny denominators.

## 6. Anti-Patterns & Formatting Hygiene

- **No pie/donut charts with `> 5` slices**: Use a sorted horizontal bar chart instead.
- **No spaghetti charts or fake small multiples (`> 5` time series)**: Always use native Vega-Lite `facet`, `row`/`column`, or `repeat`—never plot `> 5` series on one un-faceted axis (even with muted highlight styling), never substitute a `rect` heatmap for multi-entity time trends, and never manually assemble a grid with `concat`/`vconcat`/`hconcat`.
- **No truncated non-zero bar baselines**: Bar and area charts MUST start at `0` (`"scale": {"zero": true}`).
- **No raw unformatted numbers or epochs**: Format large values (`~s`, `,.0f`, `$.2s`, `.1%`) and timestamps (`%b %d`, `%H:%M`, `%Y-%m`) explicitly; never leave raw Unix epochs or `1400000` ticks.
- **No default unstyled Vega-Lite or bright full-bleed tiles**: Never ship default white backgrounds, default steelblue (`#4c78a8`) marks, or `100%`-opacity pastel treemap fills that turn a dark canvas light.
- **No clipped or overlapping text**: Give horizontal bars enough `labelLimit`, rotate or thin dense x-axis ticks, and avoid colliding annotations.
- **No specs hidden in `/tmp/` or deleted after rendering**: For workspace reports, briefings, or multi-chart deliverables, keep declarative specs (`.vl.json`, `.vg.json`, `.d2`) co-located alongside their rendered `.png` outputs in the workspace directory; reserve `/tmp/` strictly for ephemeral one-off Discord reply attachments.
- **No HTML report wrappers**: Deliver static briefs and reports as Markdown referencing standalone 2x `.png` visuals and their co-located declarative specs — never wrap static charts or reports in `.html` files.

## 7. Mandatory Verification Gate

Before delivering any chart or diagram:

1. **Verify spec contract before rendering**: Confirm `> 5` chronological series use native Vega-Lite `facet` / `row` / `column` / `repeat` (not a single axis, `rect` heatmap, or `concat`/`vconcat`/`hconcat`), ranked long-label bars use `y` nominal/ordinal + `x` quantitative from `0`, 2D matrices use `rect` with `x`/`y`/`color`, and D2 files pass `d2 validate <file>.d2` exiting `0` with **zero errors and zero warnings** (`theme: 200`, never `theme-id`).
2. **Render at 2x DPI with co-located specs**: Produce a PNG via `vl-convert` with `--scale 2`. For workspace reports, briefings, or multi-chart deliverables, save both the declarative spec (`.vl.json`, `.vg.json`, `.d2`) and rendered `.png` co-located in the workspace directory and deliver the report as Markdown (never wrapped in `.html`); reserve `/tmp/` strictly for ephemeral one-off Discord reply attachments.
3. **Vision Self-Inspection**: Always call `read_file` on the rendered PNG to inspect it visually. Check for clipped titles/labels, overlapping text, illegible contrast, unformatted ticks, or broken layout—fix and re-render until clean before delivering.
