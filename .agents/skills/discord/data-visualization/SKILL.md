---
name: data-visualization
description: >-
  TRIGGER — read FIRST when generating static charts, graphs, plots, data
  visualizations, metrics charts, or architecture, topology, flow, sequence,
  and ER diagrams — load this skill before writing specs or rendering images
  even if you have already started exploring the workspace.
---

# Headless Data Visualization & Diagram Generation

Generate crisp, publication-grade static charts and diagrams headlessly using `vl-convert` and `d2`. Never spin up a headless browser (Playwright, Chromium, or `preview_server.py`) for static charts or diagrams.

## 1. Headless-First Tool Routing

Pick the tool from the artifact type:

- **Standard data charts (Vega-Lite)** — line, area, bar, stacked bar/area, scatter, boxplot, histogram, heatmap, waterfall, small multiples:
  ```bash
  vl-convert vl2png -i chart.vl.json -o /tmp/chart.png --scale 2
  ```
- **Hierarchical, flow, or custom-layout charts (Full Vega)** — treemap, sunburst, Sankey, chord, force-directed, geo:
  ```bash
  vl-convert vg2png -i chart.vg.json -o /tmp/chart.png --scale 2
  ```
- **Custom SVG to PNG**:
  ```bash
  vl-convert svg2png -i diagram.svg -o /tmp/diagram.png --scale 2
  ```
- **Architecture, topology, sequence, and ER diagrams (D2)**:
  ```bash
  d2 validate diagram.d2
  d2 --layout elk --pad 32 diagram.d2 /tmp/diagram.svg
  vl-convert svg2png -i /tmp/diagram.svg -o /tmp/diagram.png --scale 2
  ```
  Use `--layout dagre` for clean hierarchical trees/flows and `--layout elk` for dense multi-container architectures with cross-boundary edges.

## 2. Data-Driven Chart Selection

Select the visual form directly from the data structure and question—never wait for the user to name a chart type:

- **Change over time (1–5 series)**: Line chart (or subtle area for single cumulative volume). Use direct end-of-line labels or a clean top legend.
- **Change over time (`> 5` series — small multiples)**: Always count distinct series in time-series data first. Whenever a continuous time trend has `> 5` series, you MUST use Vega-Lite faceted small multiples (top-level `facet` + `columns` + `spec`, `encoding.facet`/`row`/`column` on a single-mark spec, or `repeat`) with shared axis scales. Never plot `> 5` series on a single un-faceted axis (even with highlighted focus + muted gray lines), never substitute a `rect` heatmap/lasagna plot for continuous multi-series time trends, and never hand-build a `vconcat`/`hconcat`/`concat` grid of filtered views.
- **Ranked categories (especially long labels)**: Always use a sorted horizontal bar chart (`"mark": "bar"`, optionally layered with value `text` labels) with the category on **`y`** (`"type": "nominal"` or `"ordinal"`, `"sort": "-x"`) and the quantitative metric on **`x`** (`"type": "quantitative"`, `"scale": {"zero": true}`). Put shared `y` and `x` encodings at top-level `encoding` with explicit `"type"` and generous `axis.labelLimit` (`240`–`320`); never use vertical bars with rotated labels or dot/lollipop-only plots when comparing ranked bar magnitudes from zero.
- **Part-of-a-whole over time**: Stacked area (continuous/dense time) or stacked bar (discrete periods, `<= 5` segments).
- **Two-variable correlation**: Scatter plot with color/shape grouping and optional regression/reference line.
- **Distribution & outliers**: Boxplot, layered strip/jitter + summary, or faceted histograms.
- **2D cyclic or matrix grid** (e.g., day-of-week × hour-of-day, pairwise latency/correlation matrix—NOT `> 5` entities over continuous dates, which require faceted small multiples): Use a `rect` heatmap with explicit **`x`**, **`y`**, and quantitative **`color`** encodings (never substitute `fill` for `color`, never use bubble-size-only punchcards, and never replace a 2D matrix with separate line charts). When layering `text` cell annotations over `rect`, place `x`, `y`, and quantitative `color` in top-level `encoding` and override text color in the `text` layer with a static/conditional `"value"` so color scales do not conflict.
- **Sequential positive/negative bridge** (e.g., revenue/budget/latency delta): Waterfall chart using floating `y` and `y2` bars, distinct positive (`#a6e3a1`), negative (`#f38ba8`), and total (`#89b4fa`) fills, and value labels.
- **Hierarchical proportions**: Full Vega treemap or partition (`vl-convert vg2png --scale 2`), or a faceted/grouped Vega-Lite breakdown when exact leaf comparison matters more than nested area.
- **Service topology, request flow, sequence, or ER schema**: D2 (`d2 --layout dagre|elk`) rendered to SVG and rasterized with `vl-convert svg2png --scale 2`.

## 3. Locked Aerial Theme Preset (Catppuccin Mocha Dark)

Matches `web/theme/aerial-tokens.css` (`#181825` canvas, `#1e1e2e` surface, `#313244` border/grid, `#cdd6f4` ink, `#a6adc8` muted ink, `#cba6f7` / `#a6e3a1` / `#f38ba8` / `#fab387` / `#89b4fa` / `#94e2d5` accents).

### Vega-Lite `config` Block

Include this `config` block in every Vega-Lite spec (always set explicit `width` and `height`—placed inside `"spec"` for top-level `facet` charts—plus a clear `title` and `subtitle` with units/timeframe):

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
      "category": [
        "#cba6f7",
        "#89b4fa",
        "#a6e3a1",
        "#fab387",
        "#f38ba8",
        "#94e2d5"
      ],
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

### Vega-Lite Faceted Small Multiples Pattern (`> 5` Series)

When faceting layered views (e.g., line + threshold `rule` or peak annotation), avoid three Vega-Lite traps:
1. Never place `encoding.facet` on a `"layer"` spec—`vl-convert` exits `0` with no warning while silently dropping faceting into one un-faceted plot.
2. Never put top-level `"encoding"`, `"width"`, or `"height"` beside top-level `"facet"` (`encoding` crashes compilation; `width`/`height` belong inside `"spec"`).
3. Put `"columns"` at top level beside `"facet"`, never nested inside `"facet"`.

```json
{
  "facet": {"field": "series", "type": "nominal", "header": {"title": null}},
  "columns": 3,
  "spec": {
    "width": 220,
    "height": 115,
    "layer": [
      {"mark": {"type": "rule", "color": "#f38ba8", "strokeDash": [4, 3]}, "encoding": {"y": {"datum": 80}}},
      {"mark": {"type": "line", "color": "#89b4fa"}, "encoding": {
        "x": {"field": "date", "type": "temporal", "axis": {"title": null, "format": "%b %d", "tickCount": 4}},
        "y": {"field": "value", "type": "quantitative", "scale": {"zero": true}}
      }}
    ]
  }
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

## 4. Anti-Patterns & Formatting Hygiene

- **No pie/donut charts with `> 5` slices**: Use a sorted horizontal bar chart instead.
- **No spaghetti charts or non-faceted workarounds (`> 5` series over time)**: Always use Vega-Lite faceted small multiples (`facet`, `row`/`column`, or `repeat`) rather than a single un-faceted axis (even with muted gray highlight styling), a `rect` heatmap, or a manual `vconcat`/`hconcat`/`concat` grid.
- **No truncated non-zero bar baselines**: Bar and area charts MUST start at `0` (`"scale": {"zero": true}`).
- **No raw unformatted numbers or epochs**: Format large values (`~s`, `,.0f`, `$.2s`, `.1%`) and timestamps (`%b %d`, `%H:%M`, `%Y-%m`) explicitly; never leave raw Unix epochs or `1400000` ticks.
- **No default unstyled Vega-Lite or bright full-bleed tiles**: Never ship default white backgrounds, default steelblue (`#4c78a8`) marks, or `100%`-opacity pastel treemap fills that turn a dark canvas light.
- **No clipped or overlapping text**: Give horizontal bars enough `labelLimit`, rotate or thin dense x-axis ticks, and avoid colliding annotations.

## 5. Mandatory Verification Gate

Before delivering any chart or diagram:

1. **Validate specs cleanly**:
   - For D2: run `d2 validate <file>.d2` and resolve **both errors and warnings** (such as deprecated config keys) until validation exits `0` with zero warnings before rendering.
   - For Vega-Lite: verify every `> 5`-series time-series spec uses native `facet` (top-level `"facet"` + `"columns"` + `"spec"` when layered), `row`/`column`, or `repeat`—never `encoding.facet` on a `layer`, single-axis lines, a heatmap, or manual `concat`/`vconcat`/`hconcat`.
2. **Render at 2x DPI**: Produce a PNG via `vl-convert` with `--scale 2` saved under `/tmp/` or `scratch/`.
3. **Vision Self-Inspection**: Always call `read_file` on the rendered PNG to inspect it visually. Confirm small-multiple specs actually rendered as a multi-panel grid (not collapsed onto one axis), and check for clipped titles/labels, overlapping text, illegible contrast, unformatted ticks, or broken layout—fix and re-render until clean before delivering to Discord.
