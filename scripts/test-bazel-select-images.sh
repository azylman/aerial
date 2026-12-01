#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMPDIR_TEST="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_TEST"' EXIT

pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1" >&2; exit 1; }

SANDBOX="$TMPDIR_TEST/repo"
mkdir -p "$SANDBOX/scripts/lib" "$SANDBOX/services/haro" "$SANDBOX/services/eri" "$SANDBOX/bin"
cp "$REPO_ROOT/scripts/bazel-select-images.sh" "$SANDBOX/scripts/bazel-select-images.sh"
chmod +x "$SANDBOX/scripts/bazel-select-images.sh"
touch "$SANDBOX/services/haro/BUILD.bazel" "$SANDBOX/services/eri/BUILD.bazel"

ENSURE_LOG="$TMPDIR_TEST/ensure.log"
cat > "$SANDBOX/scripts/lib/hermetic-go-env.sh" <<EOF
ensure_bazel_build_files() { echo "called" >> "$ENSURE_LOG"; exit 1; }
EOF

CALLS_LOG="$TMPDIR_TEST/calls.log"
cat > "$SANDBOX/bin/bazel" <<EOF
#!/usr/bin/env bash
set -euo pipefail
echo "bazel \$*" >> "$CALLS_LOG"
if [ "\${1:-}" = "query" ]; then
  if [[ "\${2:-}" == "kind(oci_image, //images:all)" ]]; then
    printf '//images:eri\n//images:haro\n'
  elif [[ "\${2:-}" == *"//services/haro:all"* ]]; then
    printf '//images:haro\n'
  fi
  exit 0
fi
exit 1
EOF
cat > "$SANDBOX/bin/crane" <<EOF
#!/usr/bin/env bash
echo "crane \$*" >> "$CALLS_LOG"
exit 1
EOF
chmod +x "$SANDBOX/bin/bazel" "$SANDBOX/bin/crane"

# 1. Changed Go service selects only affected images via bazel query; no bazel build, crane, or ensure_bazel_build_files
OUT1="$TMPDIR_TEST/out1.txt"
: > "$CALLS_LOG"; : > "$ENSURE_LOG"; : > "$OUT1"
printf 'services/haro/main.go\n' | PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/bazel-select-images.sh" --github-output "$OUT1" >/dev/null
grep -Fq 'has_builds=true' "$OUT1" \
  && grep -Fq 'haro=true' "$OUT1" \
  && grep -Fq 'eri=false' "$OUT1" \
  && grep -Fq 'matrix=[{"service":"haro","image_name":"aerial-haro","type":"bazel"}]' "$OUT1" \
  && pass "changed Go service selects only affected image via bazel query" \
  || { cat "$OUT1" >&2; fail "unexpected selection output for changed Go service"; }
! grep -Fq 'bazel build' "$CALLS_LOG" && ! grep -Fq 'crane ' "$CALLS_LOG" && [ ! -s "$ENSURE_LOG" ] \
  && pass "bazel build, crane, and ensure_bazel_build_files are never invoked" \
  || { cat "$CALLS_LOG" >&2; fail "unexpected bazel build, crane, or ensure_bazel_build_files call"; }

# 2. --force-all selects all OCI services without bazel build or crane
OUT2="$TMPDIR_TEST/out2.txt"
: > "$CALLS_LOG"; : > "$ENSURE_LOG"; : > "$OUT2"
printf 'docs/README.md\n' | PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/bazel-select-images.sh" --force-all --github-output "$OUT2" >/dev/null
grep -Fq 'has_builds=true' "$OUT2" \
  && grep -Fq 'eri=true' "$OUT2" \
  && grep -Fq 'haro=true' "$OUT2" \
  && grep -Fq 'matrix=[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"}]' "$OUT2" \
  && ! grep -Fq 'bazel build' "$CALLS_LOG" && ! grep -Fq 'crane ' "$CALLS_LOG" \
  && pass "--force-all selects all OCI services without bazel build or crane" \
  || { cat "$OUT2" >&2; fail "unexpected --force-all selection output"; }

echo "✅ All test-bazel-select-images.sh checks passed."
