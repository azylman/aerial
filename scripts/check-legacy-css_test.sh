#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
[ -f "$SCRIPT_DIR/check-legacy-css.sh" ] || SCRIPT_DIR="${TEST_SRCDIR:-.}/${TEST_WORKSPACE:-_main}/scripts"

if [ -n "${AERIAL_UI_LINT_BIN:-}" ] && [ ! -x "$AERIAL_UI_LINT_BIN" ] && [ -n "${TEST_SRCDIR:-}" ]; then
  if [ -x "$TEST_SRCDIR/$AERIAL_UI_LINT_BIN" ]; then
    export AERIAL_UI_LINT_BIN="$TEST_SRCDIR/$AERIAL_UI_LINT_BIN"
  elif [ -x "$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$AERIAL_UI_LINT_BIN" ]; then
    export AERIAL_UI_LINT_BIN="$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$AERIAL_UI_LINT_BIN"
  fi
fi

APPS="services/console/ui services/setup-wizard/ui services/preview/ui services/docs-service/ui apps/desktop/frontend web/site web/ui/oauth"
TMPDIRS=(); trap 'rm -rf "${TMPDIRS[@]}"' EXIT

new_repo() {
    T=$(mktemp -d); TMPDIRS+=("$T")
    mkdir -p "$T/scripts" "$T/web/ui/src/components" "$T/web/ui/src/lib" "$T/pkg/oauthpage" "$T/services/demo"
    cp "$SCRIPT_DIR/check-legacy-css.sh" "$T/scripts/check-legacy-css.sh"; chmod +x "$T/scripts/check-legacy-css.sh"
    cat > "$T/.aerial-ui-lint.json" <<'JSON'
{
  "tokenDirs": ["web/theme", "web/ui/src/styles"],
  "goExemptions": [
    { "file": "pkg/oauthpage/page.go", "line": "<style nonce=\"{{.Nonce}}\">{{.OAuthCSS}}</style>" }
  ]
}
JSON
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
    for p in "$@"; do grep -E -- "$p" >/dev/null <<<"$ERR_OUT" || { printf 'FAIL [%s]: missing /%s/ in:\n%s\n' "$label" "$p" "$ERR_OUT" >&2; exit 1; }; done
}

# Baseline + valid canonical FOUC <style> and layout-only style checks
new_repo
printf '<!doctype html><html><head><meta name="theme-color" content="#171324"><style>:root { color-scheme: dark; background: #171324; }</style></head><body><div id="root"></div></body></html>\n' > "$T/web/site/index.html"
printf 'export const V = ({ w }: { w: number }) => <div className="bg-surface text-ink rounded-xl rounded-[inherit]" style={{ width: w }} />;\n' > "$T/services/console/ui/src/Valid.tsx"
pass "baseline"
new_repo; echo 'a{}' > "$T/services/console/ui/src/foo.css"; fail_all "extra css" "extra CSS file"
new_repo; mkdir -p "$T/services/console/ui/.storybook"; echo 'a{}' > "$T/services/console/ui/.storybook/preview.css"; fail_all "storybook css" "extra CSS file under \.storybook/"
new_repo; printf '@import "tailwindcss/theme.css" layer(theme);\n' > "$T/apps/desktop/frontend/src/index.css"; fail_all "shim" "must include @import"

# CSS rules
new_repo; printf '@import "tailwindcss";\n.c { color: oklch(0.65 0.2 290); background: #abc; animation: none !important; }\n:root { --custom: 1rem; }\n' > "$T/services/docs-service/ui/src/index.css"; fail_all "css banned" "oklch" "#abc" "!important" "--custom:"

# HTML rules
new_repo; printf '<!doctype html><html><head><link href="https://fonts.googleapis.com"><meta name="theme-color" content="#211c30"><style>body{color:red}</style></head><body class="ae-ambient-backdrop"></body></html>\n' > "$T/web/site/index.html"; fail_all "html banned" "fonts\.googleapis\.com" "#211c30" "<style> block" "ae-ambient-backdrop"

# TSX AST rules (inline style allowlist, local binding, palette, hex, SVG named color)
new_repo
printf 'const bad = { backgroundColor: "red" };\nexport const Bad = () => <div className="bg-emerald-400 bg-[#171324]" style={bad}><svg><path fill="red" /></svg></div>;\n' > "$T/web/ui/src/components/Bad.tsx"
fail_all "tsx banned" "backgroundColor" "bg-emerald-400" "#171324" "named SVG color"

# Go AST guard (with exemption)
new_repo
printf 'module example.com/test\n\ngo 1.24\n' > "$T/go.mod"
printf 'package oauthpage\nconst p = `\n  <style nonce="{{.Nonce}}">{{.OAuthCSS}}</style>\n`\n' > "$T/pkg/oauthpage/page.go"
pass "go exempt"
printf 'package demo\nconst h = `<svg><path fill="#ff0000" /></svg>`\n' > "$T/services/demo/bad.go"
fail_all "go raw hex" "raw hex fill/stroke"
new_repo
printf 'module example.com/test\n\ngo 1.24\n' > "$T/go.mod"
printf 'package demo\nconst h = `<div style="color:red"></div>`\n' > "$T/services/demo/bad.go"
fail_all "go inline attr" "inline HTML style attribute"

echo PASS
