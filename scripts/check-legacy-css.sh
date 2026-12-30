#!/usr/bin/env bash
# Deterministic design-system CSS, HTML, TSX, and Go guard for first-party apps.
# Delegates scanning to scripts/lib/check-{css,html,tsx-style}-guard.awk.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR/.."

CSS_GUARD="$SCRIPT_DIR/lib/check-css-guard.awk"
HTML_GUARD="$SCRIPT_DIR/lib/check-html-guard.awk"
TSX_GUARD="$SCRIPT_DIR/lib/check-tsx-style-guard.awk"

APPS=(
    "services/console/ui" "services/setup-wizard/ui" "services/preview/ui"
    "services/docs-service/ui" "apps/desktop/frontend" "web/site" "web/ui/oauth"
)
TSX_EXTRA_ROOTS=("web/ui/src/components" "web/ui/src/lib")

check_tsx_tree() {
    local root="$1" f
    [ -d "$root" ] || return 0
    while IFS= read -r -d '' f; do
        awk -v file="$f" -f "$TSX_GUARD" "$f" || failed=1
    done < <(find "$root" -type f \( -name '*.tsx' -o -name '*.ts' \) ! -name '*.test.*' ! -name '*.stories.*' -print0 2>/dev/null || true)
}

failed=0
for app in "${APPS[@]}"; do
    app_src="$app/src"
    if [ -d "$app_src" ]; then
        legacy_css=$(find "$app_src" -type f -name '*.css' ! -path "$app_src/index.css" 2>/dev/null || true)
        if [ -n "$legacy_css" ]; then
            echo "🚨 [Aerial Verify] Legacy CSS files are forbidden (use Tailwind + @aerial/ui): $legacy_css" >&2
            failed=1
        fi
        if [ -f "$app_src/index.css" ]; then
            if ! grep -Eq '^@import "tailwindcss";' "$app_src/index.css"; then
                echo "🚨 [Aerial Verify] $app_src/index.css must use @import \"tailwindcss\"; (Preflight), not the temporary shim." >&2
                failed=1
            fi
            awk -v file="$app_src/index.css" -f "$CSS_GUARD" "$app_src/index.css" || failed=1
        fi
        check_tsx_tree "$app_src"
    fi
    if [ -d "$app/.storybook" ]; then
        sb_css=$(find "$app/.storybook" -type f -name '*.css' 2>/dev/null || true)
        if [ -n "$sb_css" ]; then
            echo "🚨 [Aerial Verify] Extra CSS files under .storybook/ are forbidden (use Tailwind + @aerial/ui): $sb_css" >&2
            failed=1
        fi
    fi
    [ -f "$app/index.html" ] && { awk -v file="$app/index.html" -f "$HTML_GUARD" "$app/index.html" || failed=1; }
done

for root in "${TSX_EXTRA_ROOTS[@]}"; do
    check_tsx_tree "$root"
done

# Guard non-test Go files against hand-written <style> blocks or inline CSS rules.
# Only pkg/oauthpage/page.go's single-line Vite-built CSS placeholder is permitted.
GO_ROOTS=()
for d in services mcp pkg apps; do [ -d "$d" ] && GO_ROOTS+=("$d"); done
if [ "${#GO_ROOTS[@]}" -gt 0 ]; then
    find "${GO_ROOTS[@]}" -type f -name '*.go' ! -name '*_test.go' -print0 2>/dev/null | xargs -0 -r awk '
        /^[ \t]*\/\// { next }
        {
            t = $0; gsub(/^[ \t\r]+|[ \t\r]+$/, "", t)
            if (FILENAME == "pkg/oauthpage/page.go" && t == "<style nonce=\"{{.Nonce}}\">{{.OAuthCSS}}</style>") next
            l = tolower($0)
            if (l ~ /<style([ \t>\/]|$)/) { printf "🚨 [Aerial Verify] %s:%d: hand-written <style> block in Go is forbidden\n", FILENAME, FNR > "/dev/stderr"; e++ }
            if (l ~ /style=(\\"|["\047])/) { printf "🚨 [Aerial Verify] %s:%d: inline HTML style attribute in Go is forbidden\n", FILENAME, FNR > "/dev/stderr"; e++ }
            if (l ~ /(^|[^a-z0-9_-])(background-color|background|border-color|color|fill|stroke|font-family|box-shadow)[ \t]*:[^=]/) { printf "🚨 [Aerial Verify] %s:%d: inline CSS rule in Go is forbidden\n", FILENAME, FNR > "/dev/stderr"; e++ }
        }
        END { exit (e > 0 ? 1 : 0) }
    ' || failed=1
fi

exit "$failed"
