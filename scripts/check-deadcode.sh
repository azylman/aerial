#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"
export PATH="$(go env GOPATH 2>/dev/null || echo "$HOME/go")/bin:$HOME/go/bin:${GOPATH:-$HOME/go}/bin:$PATH"

MODS="${*:-}"
[ -z "$MODS" ] && exit 0

if ! command -v deadcode >/dev/null 2>&1; then
    echo "🚨 [Aerial Verify] deadcode required" >&2
    exit 1
fi

run_dc() {
    local out
    if ! out="$("$@" 2>&1)"; then
        echo "🚨 [Aerial Verify] deadcode execution failed: $out" >&2
        exit 1
    fi
    printf '%s\n' "$out"
}

ALL_MAIN_PKGS=$(go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...)

for m in $MODS; do
    if [ "$m" = "pkg" ]; then
        if [ -n "$ALL_MAIN_PKGS" ]; then
            dp=$(run_dc deadcode -filter='^github\.com/azylman/aerial/pkg/' $ALL_MAIN_PKGS)
            # CardSyncSubject is wired by Chunk 2/4/5 producers and consumers.
            # EnablePRAutoMerge is wired by Chunk 2/3 (coven, vanadis-restate); RestateMethodEndpoint and ParseRestateEnqueueEnvelope are pre-existing pkg/eriwire helpers.
            dp=$(echo "$dp" | grep -v -E '((^|/)pkg/(.*/)?[^/]*test/[^/]+:|pkg/pubsub/memory\.go:|pkg/restatekit/tracing\.go:|unreachable func: (ResetSensitiveTokensForTest|ValidateSteerChunkInput|CardSyncSubject|EnablePRAutoMerge|RestateMethodEndpoint|ParseRestateEnqueueEnvelope)$)' || true)
            if [ -n "$dp" ]; then
                echo "🚨 [Aerial Verify] Unreachable code in pkg: $dp" >&2
                exit 1
            fi
        fi
        dt=$(run_dc deadcode -test -filter='^github\.com/azylman/aerial/pkg/' ./pkg/...)
        if [ -n "$dt" ]; then
            echo "🚨 [Aerial Verify] Unreachable test code in pkg: $dt" >&2
            exit 1
        fi
    else
        fl="-filter=^github\.com/azylman/aerial/${m}(/|$)"
        if [ "$m" = "services/eri" ]; then
            p=$(echo "$ALL_MAIN_PKGS" | grep -E '^github\.com/azylman/aerial/(services/eri|services/eri-restate)(/|$)' || true)
        else
            p=$(echo "$ALL_MAIN_PKGS" | grep -E "^github\.com/azylman/aerial/${m}(/|$)" || true)
        fi
        if [ -n "$p" ]; then
            dp=$(run_dc deadcode "$fl" $p)
            if [ "$m" = "services/eri" ]; then
                # Temporary allowlist for Chunk 1 standalone ChecklistUpdater and embed helpers before Chunk 3 wiring.
                dp=$(echo "$dp" | grep -v -E '(services/eri/pkg/queue/checklist_updater\.go:|services/eri/pkg/delivery/delivery\.go:.*unreachable func: (truncateRunes|prepareOutboundEmbed|SendEmbed|EditEmbed)$)' || true)
            fi
            if [ -n "$dp" ]; then
                echo "🚨 [Aerial Verify] Unreachable code in $m: $dp" >&2
                exit 1
            fi
        fi
        dt=$(cd "$m" && run_dc deadcode -test "$fl" ./...)
        if [ -n "$dt" ]; then
            echo "🚨 [Aerial Verify] Unreachable test code in $m: $dt" >&2
            exit 1
        fi
    fi
done
