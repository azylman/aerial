# Data Visualization Theme Presets (Catppuccin Mocha Frosted Glass)

Reference theme templates for `data-visualization`. Uses a dark Catppuccin Mocha frosted-glass chart palette (`#181825` mantle canvas with ambient mauve/sapphire radial glow, `#1e1e2e` frosted card at `0.78` opacity, `#cdd6f4` ink, `#b4bcd0` / `#a6adc8` muted ink, `#cba6f7` / `#a6e3a1` / `#f38ba8` / `#fab387` / `#89b4fa` / `#94e2d5` accents), distinct from the UI's elevated `#313244` surface and neutral backdrop in `web/theme/aerial-tokens.css`.

## 1. Frosted Glass SVG Frame (Default for Discord Visuals)

Wrap transparent `chart.svg` (or styled PNG table SVG) inside this outer frame, then rasterize via `vl-convert svg2png -i framed.svg -o chart.png --scale 2`:

```xml
<svg xmlns="http://www.w3.org/2000/svg" width="880" height="560" viewBox="0 0 880 560">
  <defs>
    <radialGradient id="glow-mauve" cx="50%" cy="15%" r="60%">
      <stop offset="0%" stop-color="#cba6f7" stop-opacity="0.22"/>
      <stop offset="45%" stop-color="#cba6f7" stop-opacity="0.04"/>
      <stop offset="100%" stop-color="#cba6f7" stop-opacity="0"/>
    </radialGradient>
    <radialGradient id="glow-sapphire" cx="50%" cy="88%" r="55%">
      <stop offset="0%" stop-color="#89b4fa" stop-opacity="0.10"/>
      <stop offset="100%" stop-color="#89b4fa" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="top-wash" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#ffffff" stop-opacity="0.14"/>
      <stop offset="4%" stop-color="#ffffff" stop-opacity="0.03"/>
      <stop offset="8%" stop-color="#ffffff" stop-opacity="0"/>
    </linearGradient>
    <filter id="glass-shadow" x="-12%" y="-12%" width="124%" height="130%">
      <feDropShadow dx="0" dy="16" stdDeviation="18" flood-color="#000000" flood-opacity="0.48"/>
      <feDropShadow dx="0" dy="2" stdDeviation="4" flood-color="#000000" flood-opacity="0.26"/>
    </filter>
    <clipPath id="card-clip">
      <rect x="32" y="28" width="816" height="500" rx="20"/>
    </clipPath>
  </defs>

  <!-- Mantle backdrop + dual ambient glow -->
  <rect width="880" height="560" fill="#181825"/>
  <rect width="880" height="560" fill="url(#glow-mauve)"/>
  <rect width="880" height="560" fill="url(#glow-sapphire)"/>

  <!-- Frosted glass card -->
  <rect x="32" y="28" width="816" height="500" rx="20" fill="#1e1e2e" fill-opacity="0.78" filter="url(#glass-shadow)"/>
  <rect x="32" y="28" width="816" height="500" rx="20" fill="url(#top-wash)" clip-path="url(#card-clip)"/>
  <rect x="32" y="28" width="816" height="500" rx="20" fill="none" stroke="#ffffff" stroke-opacity="0.12" stroke-width="1"/>
  <line x1="52" y1="28.5" x2="828" y2="28.5" stroke="#ffffff" stroke-opacity="0.18" stroke-width="1"/>

  <!-- Embed chart.svg (or styled table SVG content) inside the card bounds -->
  <g transform="translate(48, 44)">
    <!-- inner chart SVG content -->
  </g>
</svg>
```

## 2. Vega-Lite `config` Block

Include this `config` block in every Vega-Lite spec (always set explicit `width`, `height`—inside `spec` for top-level `facet` specs—and a clear `title` + `subtitle` with units/timeframe). For quick standalone exports via `vl-convert vl2png` without the outer frosted glass frame, swap `"background"` back to `"#1e1e2e"`, `"view"` to `{"stroke": "#313244", "strokeWidth": 1}`, `"gridColor"`/`"domainColor"`/`"tickColor"` to `"#313244"`, and `"labelColor"` to `"#a6adc8"`.

```json
{
  "background": "transparent",
  "padding": 20,
  "config": {
    "font": "Liberation Sans",
    "background": "transparent",
    "view": {
      "stroke": "transparent",
      "strokeWidth": 0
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
      "domainColor": "rgba(255,255,255,0.12)",
      "gridColor": "rgba(255,255,255,0.07)",
      "gridDash": [3, 3],
      "tickColor": "rgba(255,255,255,0.12)",
      "labelColor": "#b4bcd0",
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

## 3. Faceted Small Multiples Pattern (Vega-Lite)

For `> 5` time series, always use native Vega-Lite faceting rather than `concat`/`vconcat`/`hconcat` (do not abandon `facet` just to draw unfiltered background ghost lines across panels—add a shared threshold `rule` or reference line inside `spec.layer` instead). Place panel `width`, `height`, and `encoding` **inside `spec`** (top-level `encoding` alongside top-level `facet` crashes `vl-convert`):

```json
{
  "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
  "background": "transparent",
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

## 4. Full Vega Dark Theme & Expression Rules (Treemaps / Hierarchies)

- Set top-level `"background": "#181825"` and generous `"padding": 24` so dark framing surrounds the plot.
- **Keep area-filling tiles dark**: Never fill treemap/partition leaf rectangles with solid `100%`-opacity pastel accents (`#cba6f7`, `#89b4fa`, `#a6e3a1`, `#fab387`), which overwhelm the dark background canvas and degrade `#cdd6f4` label contrast. Instead, fill leaves with dark surface fills (`#1e1e2e` / `#252538`) or low-opacity accent tints (`fillOpacity: 0.16` over `#181825`) paired with `2px` accent strokes, parent `paddingTop`/`paddingOuter` headers, and `#cdd6f4` labels.
- **Use Vega expression built-ins, never JS methods**: Full Vega rejects member calls such as `datum.val.toFixed(1)` or `Math.round(x)` (`Illegal callee type: MemberExpression`). Use Vega built-in functions (`format(datum.val, ',.0f')`, `round(x)`, `upper(s)`, `truncate(s, 18)`).

## 5. D2 Dark Theme Header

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
