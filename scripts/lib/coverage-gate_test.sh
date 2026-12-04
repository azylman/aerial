#!/usr/bin/env bash
set -euo pipefail
find_data_file() {
  local rel="$1"
  for c in "${rel}" "${RUNFILES_DIR:-}/_main/${rel}" "${TEST_SRCDIR:-}/_main/${rel}"; do
    [[ -n "${c}" && -f "${c}" ]] && { printf '%s\n' "${c}"; return 0; }
  done
  echo "missing data file: ${rel}" >&2; return 1
}
GATE=$(find_data_file "scripts/lib/coverage-gate.awk")
TMP=$(mktemp -d); trap 'rm -rf "${TMP}"' EXIT
pass_count=0; fail_count=0
expect_pass() {
  local name="$1" mode="$2" filter="$3"; shift 3
  if awk -v mode="${mode}" -v filter="${filter}" -f "${GATE}" "$@" >"${TMP}/out" 2>"${TMP}/err"; then
    echo "PASS [${name}]"; pass_count=$((pass_count + 1))
  else echo "FAIL [${name}]: $(cat "${TMP}/err")" >&2; fail_count=$((fail_count + 1)); fi
}
expect_fail() {
  local name="$1" mode="$2" filter="$3"; shift 3
  if awk -v mode="${mode}" -v filter="${filter}" -f "${GATE}" "$@" >"${TMP}/out" 2>"${TMP}/err"; then
    echo "FAIL [${name}]: expected fail, got pass" >&2; fail_count=$((fail_count + 1))
  else echo "PASS [${name}]"; pass_count=$((pass_count + 1)); fi
}
gen_lines() {
  local file="$1" covered="$2" total="$3" i
  printf 'SF:%s\n' "${file}"
  for ((i = 1; i <= total; i++)); do
    if [ "${i}" -le "${covered}" ]; then printf 'DA:%d,1\n' "${i}"; else printf 'DA:%d,0\n' "${i}"; fi
  done
  printf 'end_of_record\n'
}
gen_lines "pkg/good/good.go" 93 100 > "${TMP}/at93.lcov"
expect_pass "lcov-at-floor-93" "full" "" "${TMP}/at93.lcov"
gen_lines "pkg/good/good.go" 92 100 > "${TMP}/at92.lcov"
expect_fail "lcov-below-floor-92" "full" "" "${TMP}/at92.lcov"
gen_lines "evals/spec01/cmd/pulse-chaos/main.go" 50 54 > "${TMP}/pulse92.lcov"
expect_fail "lcov-92.6-fails" "full" "" "${TMP}/pulse92.lcov"
{ gen_lines "services/console/ui/src/App.tsx" 0 10; gen_lines "pkg/good/good.go" 100 100; } > "${TMP}/mixed.lcov"
expect_pass "non-go-ignored" "full" "" "${TMP}/mixed.lcov"
{
  printf 'SF:github.com/azylman/aerial/pkg/dup/dup.go\nDA:1,1\nDA:2,0\nDA:3,0\nDA:4,0\nend_of_record\n'
  printf 'SF:pkg/dup/dup.go\nDA:1,0\nDA:2,1\nDA:3,1\nDA:4,1\nend_of_record\n'
} > "${TMP}/dup.lcov"
expect_pass "duplicate-sf-merge" "full" "" "${TMP}/dup.lcov"
printf 'SF:./pkg/dot/dot.go\nDA:1,2,abc123\nDA:2,1\nend_of_record\n' > "${TMP}/dot.lcov"
expect_pass "dot-prefix-and-checksum" "full" "" "${TMP}/dot.lcov"
{ gen_lines "pkg/good/good.go" 100 100; gen_lines "pkg/bad/bad.go" 50 100; } > "${TMP}/two.lcov"
expect_fail "mode-full-any-bad" "full" "" "${TMP}/two.lcov"
expect_pass "mode-filter-good-only" "filtered" "pkg/good" "${TMP}/two.lcov"
expect_pass "mode-filter-github-prefix" "filtered" "github.com/azylman/aerial/pkg/good" "${TMP}/two.lcov"
expect_fail "mode-filter-bad" "filtered" "pkg/bad" "${TMP}/two.lcov"
: > "${TMP}/empty.lcov"
expect_fail "empty-fails-closed" "full" "" "${TMP}/empty.lcov"
gen_lines "services/console/ui/src/App.tsx" 5 10 > "${TMP}/nongo.lcov"
expect_fail "non-go-only-fails-closed" "full" "" "${TMP}/nongo.lcov"
{ gen_lines "images/cmd/testsample/main.go" 0 13; gen_lines "pkg/good/good.go" 100 100; } > "${TMP}/testsample.lcov"
expect_pass "testsample-excluded" "full" "" "${TMP}/testsample.lcov"
echo "coverage-gate: ${pass_count} passed, ${fail_count} failed"
[ "${fail_count}" -eq 0 ]
