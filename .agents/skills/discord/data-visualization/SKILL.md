---
name: data-visualization
description: >-
  TRIGGER — read FIRST when generating static charts, graphs, plots, data
  visualizations, metrics charts, or architecture, topology, flow, sequence,
  and ER diagrams — load this skill before writing specs or rendering images
  even if you have already started exploring the workspace.
---

# Headless Data Visualization & Diagram Generation

Render publication-grade static charts and diagrams headlessly with `vl-convert` and `d2` at 2x DPI (`--scale 2`). Never launch a headless browser (Playwright, Chromium, `preview_server.py`) for static visuals.

## 1. Headless Tool Routing

- **Standard charts (Vega-Lite)** — line, area, bar, stacked bar/area, scatter, boxplot, histogram, heatmap, waterfall, small multiples: `vl-convert vl2png -i chart.vl.json -o /tmp/chart.png --scale 2`
- **Hierarchical / flow / custom layouts (Full Vega)** — treemap, partition, sunburst, Sankey, chord, force, geo: `vl-convert vg2png -i chart.vg.json -o /tmp/chart.png --scale 2`
- **Custom SVG**: `vl-convert svg2png -i diagram.svg -o /tmp/diagram.png --scale 2`
- **Architecture, topology, sequence, ER (D2)**:
  ```bash
  d2 validate diagram.d2 && d2 --layout elk --pad 32 diagram.d2 /tmp/diagram.svg && vl-convert svg2png -i /tmp/diagram.svg -o /tmp/diagram.png --scale 2
  ```
  Use `--layout dagre` for hierarchical trees/flows; `--layout elk` for dense multi-container graphs with cross-boundary edges.

## 2. Data-Driven Chart Selection

Pick the visual form from the data structure and question—never wait for the user to name a chart type:

- **1–5 series over time**: Line chart (subtle area for single cumulative volume); direct end-of-line labels or top legend.
- **Ranked categories (long labels)**: Always use a sorted horizontal bar chart (`"mark": "bar"`, optional `text` value layer) with category on **`y`** (`"type": "nominal"` or `"ordinal"`, `"sort": "-x"`) and metric on **`x`** (`"type": "quantitative"`, `"scale": {"zero": true}`). Place shared `y`/`x` encodings with explicit `"type"` in top-level `encoding` and set `axis.labelLimit` (`240`–`320`); never vertical bars with rotated labels or dot/lollipop-only plots.
- **Part-of-a-whole over time**: Stacked area (continuous/dense time) or stacked bar (discrete periods, `<= 5` segments).
- **Two-variable correlation**: Scatter plot with color/shape grouping and optional regression/reference line.
- **Distribution & outliers**: Boxplot, layered strip/jitter + summary, or faceted histograms.
- **2D discrete/periodic matrix** (day-of-week × hour-of-day, category × bucket): `rect` heatmap with explicit **`x`**, **`y`**, and quantitative **`color`** encodings (never `fill` instead of `color`, bubble-size-only punchcards, or separate line charts). When layering `text` cell annotations over `rect`, put `x`, `y`, and quantitative `color` at top-level `encoding` and override text color in the `text` layer with a static/conditional `"value"` so scales do not conflict. For `> 5`-entity chronological trends, use faceted small multiples instead.
- **Sequential positive/negative bridge**: Waterfall chart with floating `y`/`y2` bars, positive (`#a6e3a1`), negative (`#f38ba8`), and total (`#89b4fa`) fills, and value labels.
- **`> 5` series over chronological time** (6+ hosts, services, regions, or metrics across dates): Always use native Vega-Lite faceted small multiples (top-level `facet` + `columns` + `spec`, `row`/`column` encoding, or `repeat`) with shared `x`/`y` scales. Never plot `> 5` series on one un-faceted axis (even muted/highlighted), never substitute a `rect` heatmap or stacked area, and never hand-roll grids with `concat`/`vconcat`/`hconcat`.
- **Hierarchical proportions**: Full Vega treemap or partition (`vl-convert vg2png --scale 2`), or a faceted/grouped Vega-Lite breakdown when leaf comparison matters more than area.
- **Topology, request flow, sequence, ER**: D2 (`--layout dagre|elk`) → SVG → `vl-convert svg2png --scale 2`.

## 3. Locked Aerial Theme Preset (Catppuccin Mocha Dark)

Matches `web/theme/aerial-tokens.css` (`#181825` canvas, `#1e1e2e` surface, `#313244` border/grid, `#cdd6f4` ink, `#a6adc8` muted ink, `#cba6f7`/`#89b4fa`/`#a6e3a1`/`#fab387`/`#f38ba8`/`#94e2d5` accents).

### Vega-Lite `config` Block

Include in every Vega-Lite spec, with explicit `width`, `height` (inside `spec` for top-level `facet`), and `title` + `subtitle` stating units/timeframe:

```json
{
  "background": "#1e1e2e", "padding": 20,
  "config": {
    "font": "Liberation Sans", "background": "#1e1e2e",
    "view": {"stroke": "#313244", "strokeWidth": 1},
    "title": {"color": "#cdd6f4", "subtitleColor": "#a6adc8", "fontSize": 16, "fontWeight": "bold", "subtitleFontSize": 12, "subtitlePadding": 6, "anchor": "start", "offset": 14},
    "axis": {"domainColor": "#313244", "gridColor": "#313244", "gridDash": [3, 3], "tickColor": "#313244", "labelColor": "#a6adc8", "titleColor": "#cdd6f4", "labelFontSize": 11, "titleFontSize": 12, "titlePadding": 10, "labelPadding": 6},
    "legend": {"labelColor": "#cdd6f4", "titleColor": "#cdd6f4", "labelFontSize": 11, "titleFontSize": 11, "orient": "top", "direction": "horizontal", "symbolSize": 90},
    "header": {"labelColor": "#cdd6f4", "titleColor": "#cdd6f4", "labelFontSize": 12, "labelFontWeight": "bold"},
    "range": {
      "category": ["#cba6f7", "#89b4fa", "#a6e3a1", "#fab387", "#f38ba8", "#94e2d5"],
      "ramp": ["#313244", "#585b70", "#89b4fa", "#cba6f7"],
      "heatmap": ["#1e1e2e", "#313244", "#585b70", "#89b4fa", "#cba6f7"],
      "diverging": ["#f38ba8", "#313244", "#a6e3a1"]
    },
    "mark": {"color": "#cba6f7"}, "bar": {"cornerRadiusEnd": 3},
    "line": {"strokeWidth": 2.5}, "point": {"filled": true, "size": 64},
    "text": {"color": "#cdd6f4", "fontSize": 11}
  }
}
```

### Faceted Small Multiples Pattern (Vega-Lite)

Keep native `facet` for `> 5` time series (do not abandon `facet` for unfiltered ghost lines—put a threshold `rule` inside `spec.layer`). Put panel `width`, `height`, and `encoding` **inside `spec`** (top-level `encoding` with top-level `facet` crashes `vl-convert`):

```json
{
  "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
  "background": "#1e1e2e", "padding": 20,
  "title": {"text": "Metric Trend by Entity", "subtitle": "30-day window · shared scale"},
  "data": {"values": []},
  "facet": {"field": "series", "type": "nominal", "title": null}, "columns": 3,
  "spec": {
    "width": 200, "height": 110,
    "layer": [
      {"mark": {"type": "line", "color": "#89b4fa", "strokeWidth": 2},
       "encoding": {
         "x": {"field": "date", "type": "temporal", "title": null, "axis": {"format": "%b %d", "tickCount": 4}},
         "y": {"field": "value", "type": "quantitative", "title": "Unit", "scale": {"zero": true}}
       }},
      {"mark": {"type": "rule", "color": "#f38ba8", "strokeDash": [4, 3], "strokeWidth": 1.2}, "encoding": {"y": {"datum": 80}}}
    ]
  },
  "resolve": {"scale": {"x": "shared", "y": "shared"}},
  "config": {}
}
```

### Full Vega Dark Theme & Expressions (Treemaps / Hierarchies)

- Set top-level `"background": "#181825"` and `"padding": 24`.
- **Keep area-filling tiles dark**: Never fill treemap/partition leaves with solid `100%`-opacity pastel accents (`#cba6f7`, `#89b4fa`, `#a6e3a1`, `#fab387`)—they brighten the canvas and hurt `#cdd6f4` contrast. Use `#1e1e2e`/`#252538` fills or low-opacity tints (`fillOpacity: 0.16`) + `2px` accent strokes, parent `paddingTop`/`paddingOuter` headers, and `#cdd6f4` labels.
- **Vega built-in expressions only**: Full Vega rejects JS methods (`datum.val.toFixed(1)`, `Math.round(x)` → `Illegal callee type: MemberExpression`). Use `format(datum.val, ',.0f')`, `round(x)`, `upper(s)`, `truncate(s, 18)`.

### D2 Dark Theme Header

Prefix every `.d2` file with these tokens. Use `theme: 200` (never deprecated `theme-id`), integer `stroke-width` in `0`–`15`, and nest styling keys (`font-size`, `bold`, `font-color`, `fill`, `stroke`) inside `style: { ... }`:

```d2
vars: { d2-config: { theme: 200; pad: 32 } }
style: { fill: "#181825" }
classes: {
  service: { style: { fill: "#1e1e2e"; stroke: "#89b4fa"; stroke-width: 2; font-color: "#cdd6f4"; border-radius: 8 } }
  store:   { shape: cylinder; style: { fill: "#1e1e2e"; stroke: "#a6e3a1"; stroke-width: 2; font-color: "#cdd6f4" } }
  accent:  { style: { fill: "#27273a"; stroke: "#cba6f7"; stroke-width: 2; font-color: "#cdd6f4"; border-radius: 8 } }
  warn:    { style: { fill: "#1e1e2e"; stroke: "#fab387"; stroke-width: 2; font-color: "#cdd6f4"; border-radius: 8 } }
  danger:  { style: { fill: "#1e1e2e"; stroke: "#f38ba8"; stroke-width: 2; font-color: "#cdd6f4"; border-radius: 8 } }
  edge:    { style: { stroke: "#a6adc8"; stroke-width: 2; font-color: "#cdd6f4" } }
}
```

## 4. Anti-Patterns & Formatting Hygiene

- **No pie/donut charts with `> 5` slices**: Use sorted horizontal bars instead.
- **Zero baselines**: Bar and area charts MUST start at `0` (`"scale": {"zero": true}`).
- **Explicit formatting**: Format large numbers (`~s`, `,.0f`, `$.2s`, `.1%`) and dates (`%b %d`, `%H:%M`, `%Y-%m`)—never raw Unix epochs or `1400000` ticks.
- **No unstyled defaults or clipping**: Never ship white canvases, default steelblue (`#4c78a8`) marks, or `100%`-opacity pastel treemap fills; give horizontal bars generous `labelLimit` and thin/rotate dense x-axis ticks.

## 5. Mandatory Verification Gate

Before delivering any visual:

1. **Verify spec contracts**: Confirm `> 5` chronological series use native Vega-Lite `facet`/`row`/`column`/`repeat` (never a single axis, `rect` heatmap, or `concat`/`vconcat`/`hconcat`), ranked long-label bars use `y` nominal/ordinal + `x` quantitative from `0`, 2D matrices use `rect` with `x`/`y`/`color`, and D2 files pass `d2 validate <file>.d2` exiting `0` with **zero errors and zero warnings** (`theme: 200`, never `theme-id`).
2. **Render at 2x DPI**: Save `--scale 2` PNGs under `/tmp/` or `scratch/`.
3. **Vision self-inspection**: Call `read_file` on every rendered PNG to check for clipped labels, overlap, poor contrast, bright canvases, unformatted ticks, or broken layouts—fix and re-render until clean.
