#!/usr/bin/env bash
# Deterministic design-system CSS guard for first-party React apps.
# Delegates AST-light CSS and HTML scanning to scripts/lib/check-{css,html}-guard.awk.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR/.."

CSS_GUARD="$SCRIPT_DIR/lib/check-css-guard.awk"
HTML_GUARD="$SCRIPT_DIR/lib/check-html-guard.awk"

APPS=(
    "services/console/ui"
    "services/setup-wizard/ui"
    "services/preview/ui"
    "services/docs-service/ui"
    "apps/desktop/frontend"
    "web/site"
)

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
            if ! awk -v file="$app_src/index.css" -f "$CSS_GUARD" "$app_src/index.css"; then
                failed=1
            fi
        fi
    fi
    if [ -f "$app/index.html" ]; then
        if ! awk -v file="$app/index.html" -f "$HTML_GUARD" "$app/index.html"; then
            failed=1
        fi
    fi
done

exit "$failed"
