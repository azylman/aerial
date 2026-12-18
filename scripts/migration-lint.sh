#!/usr/bin/env bash
set -euo pipefail

BASE_REF="origin/main"
SKIP_ATLAS="${MIGRATION_LINT_SKIP_ATLAS:-0}"
while [ $# -gt 0 ]; do
    case "$1" in
        --base-ref) BASE_REF="${2:?--base-ref requires a ref}"; shift 2 ;;
        --skip-atlas) SKIP_ATLAS=1; shift ;;
        -h|--help) echo "Usage: $0 [--base-ref <ref>] [--skip-atlas]" >&2; exit 0 ;;
        *) echo "ERROR: unknown argument: $1" >&2; exit 1 ;;
    esac
done

MIGRATIONS_DIR="services/eri/pkg/db/migrations"
CHECKPOINTS_FILE="services/eri/pkg/db/checkpoints.json"
mapfile -t CHANGED_SQL < <(git diff --name-only --diff-filter=AM "${BASE_REF}...HEAD" -- "${MIGRATIONS_DIR}" 2>/dev/null | grep '\.sql$' || true)
[ "${#CHANGED_SQL[@]}" -gt 0 ] || { echo "No added or modified SQL migrations under ${MIGRATIONS_DIR}; skipping."; exit 0; }

has_valid_checkpoint_update() {
    git diff --name-only "${BASE_REF}...HEAD" -- "${CHECKPOINTS_FILE}" | grep -qx "${CHECKPOINTS_FILE}" || return 1
    [ -f "${CHECKPOINTS_FILE}" ] || return 1
    local cur_count prev_count=0
    cur_count=$(jq -e '(.checkpoints | type == "array") and all(.checkpoints[]; (.commit | type == "string" and test("^[0-9a-f]{40}$")) and (.reason | type == "string" and length > 0)) | if . then 1 else error("bad") end' "${CHECKPOINTS_FILE}" >/dev/null 2>&1 && jq -r '.checkpoints | length' "${CHECKPOINTS_FILE}") || return 1
    if git cat-file -e "${BASE_REF}:${CHECKPOINTS_FILE}" 2>/dev/null; then
        prev_count=$(git show "${BASE_REF}:${CHECKPOINTS_FILE}" | jq -r '.checkpoints | length' 2>/dev/null || echo 0)
    fi
    [ "${cur_count}" -gt "${prev_count}" ]
}

check_sql_file() {
    local file="$1" cleaned findings=()
    cleaned=$(sed -E 's/--.*$//' "$file" | tr '\n' ' ' | tr -s '[:space:]' ' ')
    printf '%s\n' "$cleaned" | grep -qiE '\bDROP[[:space:]]+TABLE\b' && findings+=("DROP TABLE")
    printf '%s\n' "$cleaned" | grep -qiE '\bDROP[[:space:]]+COLUMN\b' && findings+=("DROP COLUMN")
    printf '%s\n' "$cleaned" | grep -qiE '\bRENAME[[:space:]]+(COLUMN|TABLE|TO)\b' && findings+=("RENAME COLUMN/TABLE")
    printf '%s\n' "$cleaned" | grep -qiE '\bALTER[[:space:]]+COLUMN\b[^;]*\bTYPE\b' && findings+=("ALTER COLUMN ... TYPE")
    while IFS= read -r stmt; do
        if printf '%s\n' "$stmt" | grep -qiE '\bADD[[:space:]]+COLUMN\b.*\bNOT[[:space:]]+NULL\b' && ! printf '%s\n' "$stmt" | grep -qiE '\bDEFAULT\b'; then
            findings+=("ADD COLUMN ... NOT NULL without DEFAULT"); break
        fi
    done < <(printf '%s\n' "$cleaned" | tr ';' '\n')
    [ "${#findings[@]}" -eq 0 ] && return 0

    local joined; joined=$(IFS=', '; echo "${findings[*]}")
    if ! grep -qE -- '--[[:space:]]*atlas:nolint\b' "$file"; then
        echo "ERROR: ${file}: destructive DDL (${joined}); add '-- atlas:nolint' and update ${CHECKPOINTS_FILE}." >&2
        return 1
    fi
    if ! has_valid_checkpoint_update; then
        echo "ERROR: ${file}: '-- atlas:nolint' for (${joined}) requires a new 40-char commit checkpoint in ${CHECKPOINTS_FILE}." >&2
        return 1
    fi
    echo "WARN: ${file}: destructive DDL (${joined}) allowed via '-- atlas:nolint' + ${CHECKPOINTS_FILE}."
}

DDL_FAILED=0
for f in "${CHANGED_SQL[@]}"; do [ -f "$f" ] && { check_sql_file "$f" || DDL_FAILED=1; }; done
[ "$DDL_FAILED" -eq 0 ] || exit 1
[ "$SKIP_ATLAS" = "1" ] && exit 0

command -v atlas >/dev/null 2>&1 || { echo "ERROR: 'atlas' CLI not found" >&2; exit 1; }
if [ -z "${ATLAS_DEV_URL:-}" ]; then
    PG_BIN=""
    for d in "$(dirname "$(which pg_ctl 2>/dev/null || true)")" /usr/lib/postgresql/19/bin; do
        [ -x "$d/initdb" ] && [ -x "$d/pg_ctl" ] && { PG_BIN="$d"; break; }
    done
    [ -n "$PG_BIN" ] || { echo "ERROR: PostgreSQL 19 tools (initdb, pg_ctl) not found" >&2; exit 1; }
    PG_TMP=$(mktemp -d /tmp/atlas-lint.XXXXXX); PG_CMD=()
    if [ "$(id -u)" -eq 0 ]; then
        id -u postgres >/dev/null 2>&1 || { echo "ERROR: postgres user not found; set ATLAS_DEV_URL" >&2; exit 1; }
        chown -R postgres:postgres "$PG_TMP"; PG_CMD=(runuser -u postgres --)
    fi
    trap '"${PG_CMD[@]}" "$PG_BIN/pg_ctl" -D "$PG_TMP/data" -m immediate stop >/dev/null 2>&1 || true; rm -rf "$PG_TMP"' EXIT
    "${PG_CMD[@]}" "$PG_BIN/initdb" -D "$PG_TMP/data" -U postgres --no-sync --auth=trust >/dev/null
    "${PG_CMD[@]}" "$PG_BIN/pg_ctl" -D "$PG_TMP/data" -l "$PG_TMP/log" -o "-k $PG_TMP -h '' -F" start >/dev/null
    psql -v ON_ERROR_STOP=1 -h "$PG_TMP" -U postgres -d postgres -c "CREATE DATABASE dev;" >/dev/null
    psql -v ON_ERROR_STOP=1 -h "$PG_TMP" -U postgres -d dev -c "CREATE EXTENSION IF NOT EXISTS vector;" >/dev/null
    ATLAS_DEV_URL="postgres://postgres@/dev?host=$PG_TMP&sslmode=disable&search_path=public"
fi
(cd services/eri && atlas migrate lint --env local --git-base "$BASE_REF" --var dev_url="$ATLAS_DEV_URL")
