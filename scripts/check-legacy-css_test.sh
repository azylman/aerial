#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SRC="$SCRIPT_DIR/check-legacy-css.sh"
[ -f "$SRC" ] || SCRIPT_DIR="${TEST_SRCDIR:-.}/${TEST_WORKSPACE:-_main}/scripts"
SRC="$SCRIPT_DIR/check-legacy-css.sh"
APPS="services/console/ui services/setup-wizard/ui services/preview/ui services/docs-service/ui apps/desktop/frontend web/site"

new_repo() {
    T=$(mktemp -d); mkdir -p "$T/scripts/lib"
    cp "$SRC" "$T/scripts/check-legacy-css.sh"
    cp "$SCRIPT_DIR/lib/check-css-guard.awk" "$SCRIPT_DIR/lib/check-html-guard.awk" "$T/scripts/lib/"
    for a in $APPS; do mkdir -p "$T/$a/src"; printf '@import "tailwindcss";\n' > "$T/$a/src/index.css"; done
}
run() { "$T/scripts/check-legacy-css.sh" >/dev/null 2>&1; }

new_repo; run || { echo "FAIL: valid layout rejected"; exit 1; }
new_repo; echo 'a{}' > "$T/services/console/ui/src/foo.css"; run && { echo "FAIL: extra css accepted"; exit 1; }
new_repo; mkdir -p "$T/web/site/src/x/y"; echo 'a{}' > "$T/web/site/src/x/y/z.css"; run && { echo "FAIL: nested css accepted"; exit 1; }
new_repo; printf '@import "tailwindcss/theme.css" layer(theme);\n' > "$T/apps/desktop/frontend/src/index.css"; run && { echo "FAIL: shim accepted"; exit 1; }
echo PASS
