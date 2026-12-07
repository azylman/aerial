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

- **Standard data charts (Vega-Lite)** — line, area, bar, stacked bar/area, scatter, boxplot, histogram, heatmap, waterfall, small multiples:
  ```bash
  vl-convert vl2png -i chart.vl.json -o chart.png --scale 2
  ```
- **Hierarchical, flow, or custom-layout charts (Full Vega)** — treemap, sunburst, Sankey, chord, force-directed, geo:
  ```bash
  vl-convert vg2png -i chart.vg.json -o chart.png --scale 2
  ```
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

- **Render a chart** (`vl-convert vl2png` / `vg2png`) when visual patterns, rankings, distributions, correlations, or time trends carry the insight.
- **Render a styled PNG table** (`vl-convert svg2png --scale 2`) when exact multi-column scorecards, sparse feature matrices, or categorical comparisons read cleaner as a table than a chart. Build a clean SVG using the locked Catppuccin Mocha palette (`#181825` canvas, `#1e1e2e` row/card surface, `#252538` header/zebra surface, `#313244` 1px borders, `#cdd6f4` ink, `#a6adc8` muted ink, `#cba6f7`/`#a6e3a1`/`#f38ba8`/`#89b4fa` status accents, `Liberation Sans` font, tabular numerals) and rasterize at 2x DPI.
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

## 4. Locked Aerial Theme Preset (Catppuccin Mocha Dark)

Matches `web/theme/aerial-tokens.css` (`#181825` canvas, `#1e1e2e` surface, `#313244` border/grid, `#cdd6f4` ink, `#a6adc8` muted ink, `#cba6f7` / `#a6e3a1` / `#f38ba8` / `#fab387` / `#89b4fa` / `#94e2d5` accents).

### Vega-Lite `config` Block

Include this `config` block in every Vega-Lite spec (always set explicit `width`, `height`—inside `spec` for top-level `facet` specs—and a clear `title` + `subtitle` with units/timeframe):

```json
{
  "background": "#1e1e2e",
  "padding": 20,
  "config": {
    "font": "Liberation Sans",
    "background": "#1e1e2e",
    "view": {
      "stroke": "#313244",
      "strokeWidth": 1
    },
    "title": {
      "color": "#cdd6f4",
      "subtitleColor": "#a6adc8",
      "font": "Liberation Sans",
      "fontSize": 16,
      "fontWeight": "bold",
      "subtitleFontSize": 12,
      "subtitlePadding": 6,
      "anchor": "start",
      "offset": 14
    },
    "axis": {
      "domainColor": "#313244",
      "gridColor": "#313244",
      "gridDash": [3, 3],
      "tickColor": "#313244",
      "labelColor": "#a6adc8",
      "titleColor": "#cdd6f4",
      "labelFont": "Liberation Sans",
      "titleFont": "Liberation Sans",
      "labelFontSize": 11,
      "titleFontSize": 12,
      "titlePadding": 10,
      "labelPadding": 6
    },
    "legend": {
      "labelColor": "#cdd6f4",
      "titleColor": "#cdd6f4",
      "labelFont": "Liberation Sans",
      "titleFont": "Liberation Sans",
      "labelFontSize": 11,
      "titleFontSize": 11,
      "orient": "top",
      "direction": "horizontal",
      "symbolSize": 90
    },
    "header": {
      "labelColor": "#cdd6f4",
      "titleColor": "#cdd6f4",
      "labelFontSize": 12,
      "labelFontWeight": "bold"
    },
    "range": {
      "category": ["#cba6f7", "#89b4fa", "#a6e3a1", "#fab387", "#f38ba8", "#94e2d5"],
      "ramp": ["#313244", "#585b70", "#89b4fa", "#cba6f7"],
      "heatmap": ["#1e1e2e", "#313244", "#585b70", "#89b4fa", "#cba6f7"],
      "diverging": ["#f38ba8", "#313244", "#a6e3a1"]
    },
    "mark": {
      "color": "#cba6f7"
    },
    "bar": {
      "cornerRadiusEnd": 3
    },
    "line": {
      "strokeWidth": 2.5
    },
    "point": {
      "filled": true,
      "size": 64
    },
    "text": {
      "color": "#cdd6f4",
      "font": "Liberation Sans",
      "fontSize": 11
    }
  }
}
```

### Faceted Small Multiples Pattern (Vega-Lite)

For `> 5` time series, always use native Vega-Lite faceting rather than `concat`/`vconcat`/`hconcat` (do not abandon `facet` just to draw unfiltered background ghost lines across panels—add a shared threshold `rule` or reference line inside `spec.layer` instead). Place panel `width`, `height`, and `encoding` **inside `spec`** (top-level `encoding` alongside top-level `facet` crashes `vl-convert`):

```json
{
  "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
  "background": "#1e1e2e",
  "padding": 20,
  "title": {"text": "Metric Trend by Entity", "subtitle": "30-day window · shared scale"},
  "data": {"values": []},
  "facet": {"field": "series", "type": "nominal", "title": null},
  "columns": 3,
  "spec": {
    "width": 200,
    "height": 110,
    "layer": [
      {
        "mark": {"type": "line", "color": "#89b4fa", "strokeWidth": 2},
        "encoding": {
          "x": {"field": "date", "type": "temporal", "title": null, "axis": {"format": "%b %d", "tickCount": 4}},
          "y": {"field": "value", "type": "quantitative", "title": "Unit", "scale": {"zero": true}}
        }
      },
      {
        "mark": {"type": "rule", "color": "#f38ba8", "strokeDash": [4, 3], "strokeWidth": 1.2},
        "encoding": {"y": {"datum": 80}}
      }
    ]
  },
  "resolve": {"scale": {"x": "shared", "y": "shared"}},
  "config": {}
}
```

### Full Vega Dark Theme & Expression Rules (Treemaps / Hierarchies)

- Set top-level `"background": "#181825"` and generous `"padding": 24` so dark framing surrounds the plot.
- **Keep area-filling tiles dark**: Never fill treemap/partition leaf rectangles with solid `100%`-opacity pastel accents (`#cba6f7`, `#89b4fa`, `#a6e3a1`, `#fab387`), which overwhelm the dark background canvas and degrade `#cdd6f4` label contrast. Instead, fill leaves with dark surface fills (`#1e1e2e` / `#252538`) or low-opacity accent tints (`fillOpacity: 0.16` over `#181825`) paired with `2px` accent strokes, parent `paddingTop`/`paddingOuter` headers, and `#cdd6f4` labels.
- **Use Vega expression built-ins, never JS methods**: Full Vega rejects member calls such as `datum.val.toFixed(1)` or `Math.round(x)` (`Illegal callee type: MemberExpression`). Use Vega built-in functions (`format(datum.val, ',.0f')`, `round(x)`, `upper(s)`, `truncate(s, 18)`).

### D2 Dark Theme Header

Prefix every `.d2` file with matching Catppuccin Mocha tokens so D2 diagrams share the exact same palette. Use `theme: 200` (never deprecated `theme-id`), integer `stroke-width` in `0`–`15`, and nest styling keys (`font-size`, `bold`, `font-color`, `fill`, `stroke`) inside `style: { ... }`:

```d2
vars: {
  d2-config: {
    theme: 200
    pad: 32
  }
}

style: {
  fill: "#181825"
}

classes: {
  service: {
    style: {
      fill: "#1e1e2e"
      stroke: "#89b4fa"
      stroke-width: 2
      font-color: "#cdd6f4"
      border-radius: 8
    }
  }
  store: {
    shape: cylinder
    style: {
      fill: "#1e1e2e"
      stroke: "#a6e3a1"
      stroke-width: 2
      font-color: "#cdd6f4"
    }
  }
  accent: {
    style: {
      fill: "#27273a"
      stroke: "#cba6f7"
      stroke-width: 2
      font-color: "#cdd6f4"
      border-radius: 8
    }
  }
  warn: {
    style: {
      fill: "#1e1e2e"
      stroke: "#fab387"
      stroke-width: 2
      font-color: "#cdd6f4"
      border-radius: 8
    }
  }
  danger: {
    style: {
      fill: "#1e1e2e"
      stroke: "#f38ba8"
      stroke-width: 2
      font-color: "#cdd6f4"
      border-radius: 8
    }
  }
  edge: {
    style: {
      stroke: "#a6adc8"
      stroke-width: 2
      font-color: "#cdd6f4"
    }
  }
}
```

## 5. Anti-Patterns & Formatting Hygiene

- **No pie/donut charts with `> 5` slices**: Use a sorted horizontal bar chart instead.
- **No spaghetti charts or fake small multiples (`> 5` time series)**: Always use native Vega-Lite `facet`, `row`/`column`, or `repeat`—never plot `> 5` series on one un-faceted axis (even with muted highlight styling), never substitute a `rect` heatmap for multi-entity time trends, and never manually assemble a grid with `concat`/`vconcat`/`hconcat`.
- **No truncated non-zero bar baselines**: Bar and area charts MUST start at `0` (`"scale": {"zero": true}`).
- **No raw unformatted numbers or epochs**: Format large values (`~s`, `,.0f`, `$.2s`, `.1%`) and timestamps (`%b %d`, `%H:%M`, `%Y-%m`) explicitly; never leave raw Unix epochs or `1400000` ticks.
- **No default unstyled Vega-Lite or bright full-bleed tiles**: Never ship default white backgrounds, default steelblue (`#4c78a8`) marks, or `100%`-opacity pastel treemap fills that turn a dark canvas light.
- **No clipped or overlapping text**: Give horizontal bars enough `labelLimit`, rotate or thin dense x-axis ticks, and avoid colliding annotations.
- **No specs hidden in `/tmp/` or deleted after rendering**: For workspace reports, briefings, or multi-chart deliverables, keep declarative specs (`.vl.json`, `.vg.json`, `.d2`) co-located alongside their rendered `.png` outputs in the workspace directory; reserve `/tmp/` strictly for ephemeral one-off Discord reply attachments.
- **No HTML report wrappers**: Deliver static briefs and reports as Markdown referencing standalone 2x `.png` visuals and their co-located declarative specs — never wrap static charts or reports in `.html` files.

## 6. Mandatory Verification Gate

Before delivering any chart or diagram:

1. **Verify spec contract before rendering**: Confirm `> 5` chronological series use native Vega-Lite `facet` / `row` / `column` / `repeat` (not a single axis, `rect` heatmap, or `concat`/`vconcat`/`hconcat`), ranked long-label bars use `y` nominal/ordinal + `x` quantitative from `0`, 2D matrices use `rect` with `x`/`y`/`color`, and D2 files pass `d2 validate <file>.d2` exiting `0` with **zero errors and zero warnings** (`theme: 200`, never `theme-id`).
2. **Render at 2x DPI with co-located specs**: Produce a PNG via `vl-convert` with `--scale 2`. For workspace reports, briefings, or multi-chart deliverables, save both the declarative spec (`.vl.json`, `.vg.json`, `.d2`) and rendered `.png` co-located in the workspace directory and deliver the report as Markdown (never wrapped in `.html`); reserve `/tmp/` strictly for ephemeral one-off Discord reply attachments.
3. **Vision Self-Inspection**: Always call `read_file` on the rendered PNG to inspect it visually. Check for clipped titles/labels, overlapping text, illegible contrast, unformatted ticks, or broken layout—fix and re-render until clean before delivering.
