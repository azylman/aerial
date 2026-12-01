#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMPDIR_TEST="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_TEST"' EXIT

pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1" >&2; exit 1; }

SANDBOX="$TMPDIR_TEST/repo"
mkdir -p "$SANDBOX/scripts" "$SANDBOX/services/haro" "$SANDBOX/bin"
cp "$REPO_ROOT/scripts/bazel-select-images.sh" "$SANDBOX/scripts/bazel-select-images.sh"
chmod +x "$SANDBOX/scripts/bazel-select-images.sh"
touch "$SANDBOX/services/haro/BUILD.bazel"

cat > "$SANDBOX/bin/bazel" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "query" ]; then
  if [[ "${2:-}" == "kind(oci_image, //images:all)" ]]; then
    printf '//images:eri\n//images:eri-restate\n//images:github-runner\n//images:haro\n'
  elif [[ "${2:-}" == *"//services/haro:all"* ]]; then
    printf '//images:haro\n'
  elif [[ "${2:-}" == *"//:all-targets"* ]]; then
    printf '//images:eri-restate\n//images:github-runner\n'
  elif [[ "${2:-}" == *"//:all"* ]]; then
    printf '//images:eri-restate\n'
  fi
  exit 0
fi
exit 1
EOF
cat > "$SANDBOX/bin/crane" <<'EOF'
#!/usr/bin/env bash
exit 1
EOF
chmod +x "$SANDBOX/bin/bazel" "$SANDBOX/bin/crane"

run_case() {
  local name="$1" input="$2" extra_flag="${3:-}" out="$TMPDIR_TEST/out.txt"
  shift 3
  rm -f "$out"
  printf '%s\n' "$input" | PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/bazel-select-images.sh" ${extra_flag:+"$extra_flag"} --github-output "$out" >/dev/null
  for pat in "$@"; do
    grep -Fq "$pat" "$out" || { cat "$out" >&2; fail "$name (missing: $pat)"; }
  done
  pass "$name"
}

ALL_MATRIX='matrix=[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"eri-restate","image_name":"aerial-eri-restate","type":"bazel"},{"service":"github-runner","image_name":"aerial-github-runner","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"}]'

run_case "changed Go service selects only affected image via bazel query" \
  "services/haro/main.go" "" \
  "has_builds=true" "haro=true" "eri=false" \
  'matrix=[{"service":"haro","image_name":"aerial-haro","type":"bazel"}]'

run_case "--force-all selects all OCI services" \
  "docs/README.md" "--force-all" \
  "has_builds=true" "eri=true" "eri-restate=true" "github-runner=true" "haro=true" "$ALL_MATRIX"

run_case "docker-publish.yml alone produces no builds" \
  ".github/workflows/docker-publish.yml" "" \
  "has_builds=false" "matrix=[]"

run_case "rules/common/01-identity.md produces no builds" \
  "rules/common/01-identity.md" "" \
  "has_builds=false" "matrix=[]"

run_case ".agents skill file produces no builds" \
  ".agents/skills/discord/system-design-resilience/SKILL.md" "" \
  "has_builds=false" "matrix=[]"

run_case "CI-only scripts/bazel-select-images.sh produces no builds" \
  "scripts/bazel-select-images.sh" "" \
  "has_builds=false" "matrix=[]"

run_case "CI-only scripts/verify.sh produces no builds" \
  "scripts/verify.sh" "" \
  "has_builds=false" "matrix=[]"

run_case "runtime script scripts/aerial-pr.sh queries //:all and selects only eri-restate" \
  "scripts/aerial-pr.sh" "" \
  "has_builds=true" "eri-restate=true" "eri=false" "haro=false" "github-runner=false" \
  'matrix=[{"service":"eri-restate","image_name":"aerial-eri-restate","type":"bazel"}]'

run_case "BUILD.bazel queries //:all-targets and selects eri-restate and github-runner" \
  "BUILD.bazel" "" \
  "has_builds=true" "eri-restate=true" "github-runner=true" "eri=false" "haro=false" \
  'matrix=[{"service":"eri-restate","image_name":"aerial-eri-restate","type":"bazel"},{"service":"github-runner","image_name":"aerial-github-runner","type":"bazel"}]'

run_case "MODULE.bazel triggers chk_all and selects all OCI services" \
  "MODULE.bazel" "" \
  "has_builds=true" "eri=true" "eri-restate=true" "github-runner=true" "haro=true" "$ALL_MATRIX"

echo "✅ All test-bazel-select-images.sh checks passed."
