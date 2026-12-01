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
[ -z "$ALL_MAIN_PKGS" ] && exit 0

filter_list=""
main_list=""
for m in $MODS; do
    if [ "$m" = "pkg" ]; then
<<<<<<< HEAD
        if [ -n "$ALL_MAIN_PKGS" ]; then
            dp=$(run_dc deadcode -filter='^github\.com/azylman/aerial/pkg/' $ALL_MAIN_PKGS)
            # CardSyncSubject and IsNotFound are wired by follow-up build chunks.
            dp=$(echo "$dp" | grep -v -E '((^|/)pkg/(.*/)?[^/]*test/[^/]+:|pkg/pubsub/memory\.go:|pkg/restatekit/tracing\.go:|unreachable func: (ResetSensitiveTokensForTest|ValidateSteerChunkInput|CardSyncSubject|IsNotFound)$)' || true)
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
=======
        filter_list="${filter_list}${filter_list:+$'\n'}pkg"
        main_list="${main_list}${main_list:+$'\n'}${ALL_MAIN_PKGS}"
>>>>>>> c6042ade9e2546f5d1984db859a1579438d3da5e
    else
        m_esc="${m//./\\.}"
        if [ "$m" = "services/eri" ]; then
            p=$(printf '%s\n' "$ALL_MAIN_PKGS" | grep -E '^github\.com/azylman/aerial/(services/eri|services/eri-restate)(/|$)' || true)
        else
            p=$(printf '%s\n' "$ALL_MAIN_PKGS" | grep -E "^github\.com/azylman/aerial/${m_esc}(/|$)" || true)
        fi
        if [ -n "$p" ]; then
            filter_list="${filter_list}${filter_list:+$'\n'}${m_esc}"
            main_list="${main_list}${main_list:+$'\n'}${p}"
        fi
    fi
done

[ -z "$filter_list" ] || [ -z "$main_list" ] && exit 0

joined_filters=$(printf '%s\n' "$filter_list" | sort -u | paste -sd'|' -)
MAIN_PKGS=$(printf '%s\n' "$main_list" | sort -u)

# shellcheck disable=SC2086
dp=$(run_dc deadcode -filter="^github\.com/azylman/aerial/(${joined_filters})(/|$)" $MAIN_PKGS)
if [ -n "$dp" ]; then
    # CardSyncSubject is wired by Chunk 2/4/5 producers and consumers.
    # EnablePRAutoMerge is wired by Chunk 2/3 (coven, vanadis-restate).
    # IsNotFound is wired by Chunks 2/3/4 (console, synapse, vanadis-restate).
    dp=$(printf '%s\n' "$dp" | grep -v -E '^pkg/((.*/)?[^/]*test/[^/]+:|pubsub/memory\.go:|restatekit/tracing\.go:|.*unreachable func: (ResetSensitiveTokensForTest|ValidateSteerChunkInput|CardSyncSubject|EnablePRAutoMerge|IsNotFound)$)' || true)
fi
if [ -n "$dp" ]; then
    # Temporary allowlist for Chunk 1 standalone ChecklistUpdater and embed helpers before Chunk 3 wiring.
    dp=$(printf '%s\n' "$dp" | grep -v -E '^services/eri/(pkg/queue/checklist_updater\.go:|pkg/delivery/delivery\.go:.*unreachable func: (truncateRunes|prepareOutboundEmbed|SendEmbed|EditEmbed)$)' || true)
fi
if [ -n "$dp" ]; then
    echo "🚨 [Aerial Verify] Unreachable code detected: $dp" >&2
    exit 1
fi
