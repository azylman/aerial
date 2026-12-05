#!/usr/bin/env bash
set -euo pipefail

SCRIPT="$(pwd)/scripts/affected-restate-tests.sh"
[ -x "$SCRIPT" ] || SCRIPT="$(dirname "${BASH_SOURCE[0]}")/affected-restate-tests.sh"
TMP="$(mktemp -d "${TEST_TMPDIR:-/tmp}/affected-restate-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

assert_eq() {
  [ "$1" = "$2" ] || { echo "FAIL ($3): expected='$1' actual='$2'" >&2; exit 1; }
}

setup_repo() {
  mkdir -p "$1/services/eri/pkg/queue" "$1/services/haro" "$1/.github/workflows"
  git -C "$1" init -q
  git -C "$1" config user.email "t@e.com"
  git -C "$1" config user.name "T"
  printf '# r\n' > "$1/BUILD.bazel"
  printf '# q\n' > "$1/services/eri/pkg/queue/BUILD.bazel"
  printf 'package queue\n' > "$1/services/eri/pkg/queue/queue.go"
  printf '# h\n' > "$1/services/haro/BUILD.bazel"
  printf 'package haro\n' > "$1/services/haro/main.go"
  printf 'name: PR CI\n' > "$1/.github/workflows/ci.yml"
  git -C "$1" add . && git -C "$1" commit -q -m "init"
}

mk_stub() { printf '#!/usr/bin/env bash\n%s\n' "$2" > "$1"; chmod +x "$1"; }
FALLBACK="$(printf '//services/eri/pkg/restatetest/...\n//services/eri/pkg/queue/...')"

# 1: Unrelated package returns empty (skips)
R1="$TMP/r1" B1="$TMP/b1"; mkdir -p "$B1"; setup_repo "$R1"
BASE1=$(git -C "$R1" rev-parse HEAD)
printf '// c\n' >> "$R1/services/haro/main.go"
git -C "$R1" commit -qam "haro"
mk_stub "$B1/bazel" '[[ "$2" == *"//services/haro:main.go"* ]] && exit 0 || exit 1'
OUT1=$(cd "$R1" && PATH="$B1:$PATH" "$SCRIPT" --base "$BASE1")
assert_eq "" "$OUT1" "unrelated skips"

# 2: eri/pkg/queue change returns matched test target
R2="$TMP/r2" B2="$TMP/b2"; mkdir -p "$B2"; setup_repo "$R2"
BASE2=$(git -C "$R2" rev-parse HEAD)
printf '// q\n' >> "$R2/services/eri/pkg/queue/queue.go"
git -C "$R2" commit -qam "queue"
mk_stub "$B2/bazel" '[[ "$2" == *"//services/eri/pkg/queue:queue.go"* ]] && echo "//services/eri/pkg/queue:queue_test" || exit 1'
OUT2=$(cd "$R2" && PATH="$B2:$PATH" "$SCRIPT" --base "$BASE2")
assert_eq "//services/eri/pkg/queue:queue_test" "$OUT2" "queue matched"

# 3: ci.yml wiring change returns both patterns without calling bazel
R3="$TMP/r3" B3="$TMP/b3"; mkdir -p "$B3"; setup_repo "$R3"
BASE3=$(git -C "$R3" rev-parse HEAD)
printf '# t\n' >> "$R3/.github/workflows/ci.yml"
git -C "$R3" commit -qam "ci"
mk_stub "$B3/bazel" "touch \"$TMP/b3_called\"; exit 0"
OUT3=$(cd "$R3" && PATH="$B3:$PATH" "$SCRIPT" --base "$BASE3")
assert_eq "$FALLBACK" "$OUT3" "ci.yml fallback"
[ ! -e "$TMP/b3_called" ] || { echo "FAIL: bazel called on ci.yml change" >&2; exit 1; }

# 4: bazel query error falls back safely
B4="$TMP/b4"; mkdir -p "$B4"
mk_stub "$B4/bazel" 'exit 1'
OUT4=$(cd "$R2" && PATH="$B4:$PATH" "$SCRIPT" --base "$BASE2")
assert_eq "$FALLBACK" "$OUT4" "query error fallback"

# 5: BUILD.bazel edit maps to //pkg:* wildcard
R5="$TMP/r5" B5="$TMP/b5"; mkdir -p "$B5"; setup_repo "$R5"
BASE5=$(git -C "$R5" rev-parse HEAD)
printf '# edit\n' >> "$R5/services/eri/pkg/queue/BUILD.bazel"
git -C "$R5" commit -qam "build"
mk_stub "$B5/bazel" '[[ "$2" == *"//services/eri/pkg/queue:*"* ]] && echo "//services/eri/pkg/queue:queue_test" || exit 1'
OUT5=$(cd "$R5" && PATH="$B5:$PATH" "$SCRIPT" --base "$BASE5")
assert_eq "//services/eri/pkg/queue:queue_test" "$OUT5" "BUILD.bazel maps to wildcard"

echo "PASS"
