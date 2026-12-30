#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
[ -f "$SCRIPT_DIR/check-legacy-css.sh" ] || SCRIPT_DIR="${TEST_SRCDIR:-.}/${TEST_WORKSPACE:-_main}/scripts"
APPS="services/console/ui services/setup-wizard/ui services/preview/ui services/docs-service/ui apps/desktop/frontend web/site web/ui/oauth"
TMPDIRS=(); trap 'rm -rf "${TMPDIRS[@]}"' EXIT

new_repo() {
    T=$(mktemp -d); TMPDIRS+=("$T")
    mkdir -p "$T/scripts/lib" "$T/web/ui/src/components" "$T/web/ui/src/lib" "$T/pkg/oauthpage" "$T/services/demo" "$T/mcp/demo" "$T/apps/demo"
    cp "$SCRIPT_DIR/check-legacy-css.sh" "$T/scripts/check-legacy-css.sh"; chmod +x "$T/scripts/check-legacy-css.sh"
    cp "$SCRIPT_DIR"/lib/check-{css,html,tsx-style}-guard.awk "$T/scripts/lib/"
    for a in $APPS; do
        mkdir -p "$T/$a/src"
        printf '@import "tailwindcss";\n' > "$T/$a/src/index.css"
        printf '<!doctype html><html><head><meta name="theme-color" content="#171324"></head><body><div id="root"></div></body></html>\n' > "$T/$a/index.html"
    done
}
pass() { ERR_OUT=$("$T/scripts/check-legacy-css.sh" 2>&1 >/dev/null) || { echo "FAIL [$1]: $ERR_OUT" >&2; exit 1; }; }
fail_all() {
    local label="$1"; shift
    ERR_OUT=$("$T/scripts/check-legacy-css.sh" 2>&1 >/dev/null) && { echo "FAIL [$label]: unexpectedly passed" >&2; exit 1; }
    for p in "$@"; do grep -E "$p" >/dev/null <<<"$ERR_OUT" || { printf 'FAIL [%s]: missing /%s/ in:\n%s\n' "$label" "$p" "$ERR_OUT" >&2; exit 1; }; done
}

# Layout checks
new_repo; pass "baseline"
new_repo; echo 'a{}' > "$T/services/console/ui/src/foo.css"; fail_all "extra css" "Legacy CSS files"
new_repo; mkdir -p "$T/web/site/src/x/y"; echo 'a{}' > "$T/web/site/src/x/y/z.css"; fail_all "nested css" "Legacy CSS files"
new_repo; mkdir -p "$T/services/console/ui/.storybook"; echo 'a{}' > "$T/services/console/ui/.storybook/preview.css"; fail_all "storybook css" "Extra CSS files under \.storybook/"
new_repo; printf '@import "tailwindcss/theme.css" layer(theme);\n' > "$T/apps/desktop/frontend/src/index.css"; fail_all "shim" "must use @import"

# CSS: valid tokens/comments vs unconditional !important, colors, --*:, legacy aliases, body/html backdrop
new_repo; printf '@import "tailwindcss";\n@import "@aerial/ui/styles/theme.css";\n/* #ff0000 oklch(0.5 0.2 120) !important --custom: 1 --bg-base */\n@layer base { body { background-color: rgb(var(--ae-canvas-rgb) / 0.84); color: var(--ae-ink); content: "#ff0000 --foo: bar"; } }\n.my-body { background-image: radial-gradient(circle, var(--ae-accent), transparent); }\n' > "$T/services/console/ui/src/index.css"; pass "css valid"
new_repo; printf '@import "tailwindcss";\n@media (prefers-reduced-motion: reduce) {\n.a { animation: none !important; }\n.b { @apply animate-none!; }\n}\n' > "$T/services/setup-wizard/ui/src/index.css"; fail_all "css reduced-motion !important" "index\.css:3:.*!important" "index\.css:4:.*animate-none!"
new_repo; printf '@import "tailwindcss";\n.c {\ncolor: oklch(0.65 0.2 290);\nbackground: oklab(0.5 0.1 -0.1);\nborder-color: lch(50%% 40 200);\noutline-color: lab(50%% 20 -30);\nfill: #abc;\nstroke: rgb(10, 20, 30);\n@apply bg-[oklch(0.5_0.1_120)];\n}\n' > "$T/services/docs-service/ui/src/index.css"; fail_all "css colors" "index\.css:3:.*oklch" "index\.css:4:.*oklab" "index\.css:5:.*lch" "index\.css:6:.*lab" "index\.css:7:.*#abc" "index\.css:8:.*rgb" "index\.css:9:.*oklch"
new_repo; printf '@import "tailwindcss";\n:root {\n--custom-spacing: 1rem;\n--ae-token: var(--ae-ink);\n}\n' > "$T/web/site/src/index.css"; fail_all "css custom vars" "index\.css:3:.*--custom-spacing:" "index\.css:4:.*--ae-token:"
new_repo; printf '@import "tailwindcss";\n.x {\na: var(--bg-card);\nb: var(--text-muted);\nc: var(--accent-soft);\nd: var(--border-glow);\ne: var(--border-glow-soft);\nf: var(--card-elevated);\ng: var(--font-main);\nh: var(--font-heading);\ni: var(--pill-active-bg);\nj: var(--nav-backdrop);\nk: var(--tab-track-bg);\n}\n' > "$T/services/console/ui/src/index.css"; fail_all "css legacy aliases" "index\.css:3:.*--bg-card" "index\.css:4:.*--text-muted" "index\.css:5:.*--accent-soft" "index\.css:6:.*--border-glow" "index\.css:7:.*--border-glow-soft" "index\.css:8:.*--card-elevated" "index\.css:9:.*--font-main" "index\.css:10:.*--font-heading" "index\.css:11:.*--pill-active-bg" "index\.css:12:.*--nav-backdrop" "index\.css:13:.*--tab-track-bg"
new_repo; printf '@import "tailwindcss";\n@layer base {\nbody {\nbackground-image: var(--ae-ambient-backdrop);\n@media (min-width: 768px) {\nbackground: radial-gradient(circle, var(--ae-accent), transparent);\n}\n}\nhtml {\nbackground-image: radial-gradient(circle, var(--ae-info), transparent);\n}\n}\n' > "$T/services/preview/ui/src/index.css"; fail_all "css body/html backdrop" "index\.css:4:.*--ae-ambient-backdrop" "index\.css:6:.*radial-gradient" "index\.css:10:.*radial-gradient"

# HTML: valid vs fonts.googleapis/fonts.gstatic, non-allowlisted theme-color, missing content, body ae-ambient-backdrop
new_repo; printf '<!doctype html><html><head><meta name="theme-color" content="#171324"><meta name="theme-color" content="#ebe5da"><meta name="theme-color" content="#EBE5DA"><link rel="icon" href="data:image/svg+xml,%%3Crect%%20fill=%%27%%23211c30%%27/%%3E"><!-- <link href="https://fonts.gstatic.com/x"> <meta name="theme-color" content="#211c30"> --></head><body class="min-h-screen"></body></html>\n' > "$T/web/site/index.html"; pass "html valid"
new_repo; printf '<!doctype html><html><head>\n<link href="https://fonts.googleapis.com">\n<link href="https://fonts.gstatic.com">\n<meta name="theme-color" content="#211c30">\n<meta content="#123456" name="theme-color">\n<meta name="theme-color" content="purple">\n<meta name="theme-color">\n</head><body class="min-h-screen ae-ambient-backdrop"></body></html>\n' > "$T/web/site/index.html"; fail_all "html banned" "index\.html:2:.*fonts\.googleapis\.com" "index\.html:3:.*fonts\.gstatic\.com" "index\.html:4:.*#211c30" "index\.html:5:.*#123456" "index\.html:6:.*purple" "index\.html:7:.*missing content" "index\.html:8:.*ae-ambient-backdrop"

# TSX: valid (runtime layout, --* vars, prose refs, private field, underscore fn, canonical useAerialTheme hexes, excluded test/stories)
new_repo
printf '// #ff0000 font-["X"] var(--bg-base) style={{ color: "red" }} bg-emerald-400 el.style.color = "red"\n/* oklch(0.5 0.1 120) */\nclass D { #abc = 1; parse_rgb(a:number,b:number,c:number){return a+b+c;} }\nexport const Good = ({p,el}:{p:number;el:HTMLElement}) => { const r=/["\x27]/g; if (el.style.color === "red") el.style.colorScheme = "dark"; el.style.setProperty("--ae-mx", "0px"); return <div data-r={r.source} className="font-sans bg-surface text-ink border-ok/45 rounded-xl" style={{width:`${p}%%`,top:0,left:0,paddingTop:4,paddingBottom:4,gridTemplateColumns:"1fr",rowGap:4,columnGap:4,transform:"scale(1)","--ae-x":p} as React.CSSProperties}><svg><path fill="currentColor" stroke="var(--ae-accent)"/></svg>PR #412 Order #4819</div>; };\n' > "$T/web/ui/oauth/src/Good.tsx"
printf 'export const AERIAL_THEME_COLORS = { dark: "#171324", light: "#ebe5da" } as const;\n' > "$T/web/ui/src/lib/useAerialTheme.ts"
printf 'export const t = <div className="bg-[#ff0000]" style={{ color: "red" }} />;\n' > "$T/web/ui/src/components/X.test.tsx"
printf 'export const s = <svg><path fill="#4285F4" /></svg>;\n' > "$T/web/ui/src/components/X.stories.tsx"
pass "tsx valid"

# TSX: web/ui/src/lib guards non-canonical hexes even in useAerialTheme.ts
new_repo; printf 'export const BAD = "#211c30";\n' > "$T/web/ui/src/lib/useAerialTheme.ts"; fail_all "lib theme bad hex" "useAerialTheme\.ts:1:.*#211c30"
new_repo; printf 'export const BAD = "#171324";\n' > "$T/web/ui/src/lib/other.ts"; fail_all "lib other hex" "other\.ts:1:.*#171324"

# TSX: negative (hex/fn/SVG/Tailwind/font/legacy vars/inline visual styles/JSX text hex/arbitrary radii in web/ui/palette/DOM style mutations)
new_repo
cat <<'EOF' > "$T/web/ui/src/components/Bad.tsx"
export const Bad = (el: HTMLElement) => {
  el.style.color = 'red'; el.style.background = 'none'; el.style.backgroundColor = 'blue'; el.style.borderColor = 'green';
  el.style.boxShadow = 'none'; el.style.fill = 'red'; el.style.stroke = 'blue'; el?.style.fontFamily = 'serif';
  return (
  <div className="bg-[#171324] shadow-[0_0_0_1px_#abc] text-[rgb(10_20_30)] border-[oklch(0.6_0.2_290)] font-['Inter'] rounded-[26px] rounded-[var(--ae-radius-xl)]"
    style={{ color: 'var(--ae-ink)', backgroundColor: 'x', boxShadow: 'x', fontFamily: 'x', ...(true ? { borderColor: 'x' } : {}), width: '100%' }}>
    <span className='font-["Geist"] text-[var(--ae-subtle-ink)] bg-[var(--ae-inset-fill)] border-[var(--bg-card)] bg-[lch(50%_40_200)] bg-emerald-400 text-pink-700/80 border-[var(--color-sky-500)]'>
      <span className="bg-[var(--ae-segmented-active)]">PR #abc color: #412</span>
    </span>
    <svg><path fill="#4285F4" stroke="rgba(255, 0, 0, 0.5)" /><stop stopColor="oklab(0.5 0.1 -0.1)" /><circle fill="lab(50% 20 -30)" /></svg>
  </div>
  );
};
EOF
fail_all "tsx banned" \
    "Bad\.tsx:2:.*style\.color" "Bad\.tsx:2:.*style\.background\b" "Bad\.tsx:2:.*style\.backgroundColor" "Bad\.tsx:2:.*style\.borderColor" \
    "Bad\.tsx:3:.*style\.boxShadow" "Bad\.tsx:3:.*style\.fill" "Bad\.tsx:3:.*style\.stroke" "Bad\.tsx:3:.*style\.fontFamily" \
    "Bad\.tsx:5:.*#171324" "Bad\.tsx:5:.*#abc" "Bad\.tsx:5:.*rgb\(10 20 30\)" "Bad\.tsx:5:.*oklch\(0\.6 0\.2 290\)" "Bad\.tsx:5:.*font-\['" \
    "Bad\.tsx:5:.*rounded-\[26px\]" "Bad\.tsx:5:.*rounded-\[var\(--ae-radius-xl\)\]" \
    "Bad\.tsx:6:.*\"color\"" "Bad\.tsx:6:.*\"backgroundColor\"" "Bad\.tsx:6:.*\"boxShadow\"" "Bad\.tsx:6:.*\"fontFamily\"" "Bad\.tsx:6:.*\"borderColor\"" \
    "Bad\.tsx:7:.*font-\[\"" "Bad\.tsx:7:.*--ae-subtle-ink" "Bad\.tsx:7:.*--ae-inset-fill" "Bad\.tsx:7:.*--bg-card" "Bad\.tsx:7:.*lch\(50% 40 200\)" \
    "Bad\.tsx:7:.*bg-emerald-400" "Bad\.tsx:7:.*text-pink-700" "Bad\.tsx:7:.*--color-sky-500" \
    "Bad\.tsx:8:.*--ae-segmented-active" "Bad\.tsx:8:.*#abc" "Bad\.tsx:8:.*#412" \
    "Bad\.tsx:10:.*#4285F4" "Bad\.tsx:10:.*rgba\(255, 0, 0, 0\.5\)" "Bad\.tsx:10:.*oklab\(0\.5 0\.1 -0\.1\)" "Bad\.tsx:10:.*lab\(50% 20 -30\)"

# Go: valid oauthpage placeholder/comments/assignments/tests vs <style>, wrong-file placeholder, inline attr, CSS rule
new_repo
printf 'package oauthpage\nconst p = `\n  <style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>\n`\n' > "$T/pkg/oauthpage/page.go"
printf 'package demo\n// <style> ignored\nfunc f() string { style := "secondary"; color := "red"; if style == "" { return color }; return style }\n' > "$T/services/demo/ok.go"
printf 'package demo\nconst h = `<style>body{background-color:red;}</style>`\n' > "$T/services/demo/ok_test.go"
pass "go valid"
new_repo; printf 'package demo\nconst h = `<style>body{color:red;}</style>`\n' > "$T/services/demo/bad.go"; fail_all "go <style>" "bad\.go:2:.*<style>"
new_repo; printf 'package demo\nconst h = `  <style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>`\n' > "$T/mcp/demo/bad.go"; fail_all "go wrong-file placeholder" "bad\.go:2:.*<style>"
new_repo; printf 'package oauthpage\nconst h = `<div style="color:red"></div>`\n' > "$T/pkg/oauthpage/bad.go"; fail_all "go inline attr" "bad\.go:2:.*inline HTML style attribute"
new_repo; printf 'package demo\nconst c = `background-color: #fff; color: red;`\n' > "$T/services/demo/bad.go"; fail_all "go inline css" "bad\.go:2:.*inline CSS rule"
new_repo; printf 'package demo\nconst c = `border-color: red;`\n' > "$T/services/demo/bad.go"; fail_all "go border-color" "bad\.go:2:.*inline CSS rule"
new_repo; printf 'package demo\nconst h = `<style>body{color:red;}</style>`\n' > "$T/apps/demo/bad.go"; fail_all "go apps <style>" "apps/demo/bad\.go:2:.*<style>"
echo PASS
