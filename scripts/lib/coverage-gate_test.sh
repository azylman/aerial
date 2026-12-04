#!/usr/bin/env bash
# coverage-gate_test.sh — hermetic unit test for scripts/lib/coverage-gate.awk.
# Runs the gate against small inline LCOV fixtures (no Bazel, no network, no
# repo state): .go-only filtering, the images/cmd/testsample exclusion, the
# calibrated 93.0% floor (repo-wide and per package), and the empty-report
# failure. Usable directly (`./scripts/lib/coverage-gate_test.sh`) and via
# `bazel test //:coverage_gate_test`.
set -euo pipefail

find_data_file() {
  local rel="$1"
  for candidate in "${rel}" "${RUNFILES_DIR:-}/_main/${rel}" "${TEST_SRCDIR:-}/_main/${rel}"; do
    [[ -n "${candidate}" && -f "${candidate}" ]] && { printf '%s\n' "${candidate}"; return 0; }
  done
  echo "missing data file: ${rel}" >&2; return 1
}

GATE_AWK=$(find_data_file "scripts/lib/coverage-gate.awk")
TMPDIR_WORK=$(mktemp -d)
trap 'rm -rf "$TMPDIR_WORK"' EXIT

# 93 of 100 Go lines hit: exactly the 93.0% floor.
fixture_at_floor() {
  { echo 'TN:'; echo 'SF:/repo/services/foo/server.go'
    for i in $(seq 1 93); do echo "DA:$i,1"; done
    for i in $(seq 94 100); do echo "DA:$i,0"; done
    echo 'LF:100'; echo 'LH:93'; echo 'end_of_record'; }
}

pass_count=0; fail_count=0
check() {
  local name="$1" want_rc="$2" want_text="$3" fixture="$4" got_rc=0 out
  out=$(awk -f "$GATE_AWK" "$fixture" 2>&1) || got_rc=$?
  if [[ "$got_rc" == "$want_rc" && "$out" == *"$want_text"* ]]; then pass_count=$((pass_count + 1))
  else fail_count=$((fail_count + 1)); echo "FAIL [${name}]: want rc=${want_rc} ~'${want_text}', got rc=${got_rc} '${out}'" >&2; fi
}

fixture_at_floor >"$TMPDIR_WORK/at_floor.info"
check "at-floor-passes" 0 "PASS" "$TMPDIR_WORK/at_floor.info"
sed 's/^DA:93,1$/DA:93,0/; s/^LH:93$/LH:92/' "$TMPDIR_WORK/at_floor.info" >"$TMPDIR_WORK/below_floor.info"
check "below-floor-fails" 1 "FAIL" "$TMPDIR_WORK/below_floor.info"
{ fixture_at_floor; printf 'SF:/repo/web/app.py\nDA:1,0\nDA:2,0\nLF:2\nLH:0\nend_of_record\n'; } >"$TMPDIR_WORK/nongo.info"
check "non-go-ignored" 0 "93/100" "$TMPDIR_WORK/nongo.info"
{ fixture_at_floor; printf 'SF:/repo/images/cmd/testsample/main.go\nDA:1,0\nDA:2,0\nLF:2\nLH:0\nend_of_record\n'; } >"$TMPDIR_WORK/testsample.info"
check "testsample-excluded" 0 "93/100" "$TMPDIR_WORK/testsample.info"
printf 'SF:/repo/pkg/util/util.go\nLF:50\nLH:50\nend_of_record\nSF:/repo/pkg/util/other.go\nLF:50\nLH:43\nend_of_record\n' >"$TMPDIR_WORK/summary_only.info"
check "lf-lh-summary-counts" 0 "93.0%" "$TMPDIR_WORK/summary_only.info"
# Total passes (99%) but one package is at 0%: per-package floor must fail.
{ for i in $(seq 1 100); do echo "DA:$i,1"; done | { echo 'TN:'; echo 'SF:/repo/services/big/big.go'; cat; echo 'LF:100'; echo 'LH:100'; echo 'end_of_record'; echo 'SF:/repo/services/small/small.go'; echo 'DA:1,0'; echo 'DA:2,0'; echo 'LF:2'; echo 'LH:0'; echo 'end_of_record'; }; } >"$TMPDIR_WORK/pkg_below.info"
check "weak-package-fails" 1 "services/small" "$TMPDIR_WORK/pkg_below.info"
printf 'TN:\nSF:/repo/web/app.py\nDA:1,1\nLF:1\nLH:1\nend_of_record\n' >"$TMPDIR_WORK/empty.info"
check "no-go-records-fails" 1 "no Go records" "$TMPDIR_WORK/empty.info"
override_out=$(awk -v floor=90.0 -f "$GATE_AWK" "$TMPDIR_WORK/below_floor.info" 2>&1) && override_rc=0 || override_rc=$?
if [[ "$override_rc" == "0" && "$override_out" == *"PASS"* ]]; then pass_count=$((pass_count + 1))
else fail_count=$((fail_count + 1)); echo "FAIL [floor-override]: rc=${override_rc} '${override_out}'" >&2; fi

echo "coverage-gate_test: ${pass_count} passed, ${fail_count} failed"
[[ "$fail_count" -eq 0 ]]
