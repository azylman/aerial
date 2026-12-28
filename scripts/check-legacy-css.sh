#!/usr/bin/env bash
# Fails if any first-party React app keeps legacy CSS beyond its single src/index.css (Tailwind v4 + Preflight).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
for app_src in services/console/ui/src services/setup-wizard/ui/src services/preview/ui/src services/docs-service/ui/src apps/desktop/frontend/src web/site/src; do
    [ -d "$app_src" ] || continue
    legacy_css=$(find "$app_src" -type f -name '*.css' ! -path "$app_src/index.css" 2>/dev/null || true)
    [ -z "$legacy_css" ] || { echo "🚨 [Aerial Verify] Legacy CSS files are forbidden (use Tailwind + @aerial/ui): $legacy_css" >&2; exit 1; }
    if [ -f "$app_src/index.css" ] && ! grep -Eq '^@import "tailwindcss";' "$app_src/index.css"; then
        echo "🚨 [Aerial Verify] $app_src/index.css must use @import \"tailwindcss\"; (Preflight), not the temporary shim." >&2; exit 1
    fi
done
