#!/usr/bin/env bash
set -euo pipefail

ENTRYPOINT="${TEST_SRCDIR}/${TEST_WORKSPACE}/services/github-runner/entrypoint.sh"
[[ -f "${ENTRYPOINT}" ]] || ENTRYPOINT="$(cd "$(dirname "$0")" && pwd)/entrypoint.sh"
# shellcheck source=services/github-runner/entrypoint.sh
source "${ENTRYPOINT}"

fail() { echo "FAIL: $*" >&2; exit 1; }
assert_eq() { [[ "$1" == "$2" ]] || fail "$3: expected '$1', got '$2'"; }
hold_lock() {
  local lf="$1"; ( exec 7>>"${lf}"; flock 7; sleep 10 ) &
  HOLDER_PID=$!
  local t=0; while flock -n "${lf}" true 2>/dev/null; do t=$((t+1)); [[ $t -lt 50 ]] || fail "locker failed: ${lf}"; sleep 0.05; done
}

# 1. Slot acquisition, TARGET_REPO sanitization, .bazelrc generation, and skipping roborev
tmp="$(mktemp -d)"; trap 'rm -rf "${tmp}"' EXIT
(
  BAZEL_SLOTS_ROOT="${tmp}/s1" BAZEL_SLOT_COUNT=2 UBUNTU_HOME="${tmp}/h-rr" RUNNER_LABELS="self-hosted,roborev" TARGET_REPO="azylman/aerial"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  [[ -z "${BAZEL_SLOT_DIR:-}" && ! -f "${UBUNTU_HOME}/.bazelrc" ]] || fail "roborev should skip slot"
)
(
  BAZEL_SLOTS_ROOT="${tmp}/s1" BAZEL_SLOT_COUNT=2 UBUNTU_HOME="${tmp}/h-ci" RUNNER_LABELS="self-hosted,ci" TARGET_REPO="azylman/aerial" HOSTNAME="ci-1"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  assert_eq "${tmp}/s1/azylman-aerial/slot-0" "${BAZEL_SLOT_DIR}" "slot-0 path"
  assert_eq "startup --output_base=${tmp}/s1/azylman-aerial/slot-0" "$(cat "${UBUNTU_HOME}/.bazelrc")" "bazelrc"
  assert_eq "ci-1" "$(cat "${tmp}/s1/azylman-aerial/slot-0.lock")" "lock hostname"
  [[ -d "${BAZEL_SLOT_DIR}" ]] || fail "slot-0 dir missing"
  exec 9>&-
)

# 2. Concurrent contention picks next free slot
mkdir -p "${tmp}/s2/aerial"; hold_lock "${tmp}/s2/aerial/slot-0.lock"
(
  BAZEL_SLOTS_ROOT="${tmp}/s2" BAZEL_SLOT_COUNT=2 UBUNTU_HOME="${tmp}/h2" RUNNER_LABELS="self-hosted,deploy" TARGET_REPO="aerial"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  assert_eq "${tmp}/s2/aerial/slot-1" "${BAZEL_SLOT_DIR}" "contended slot-1"
  exec 9>&-
)
kill "${HOLDER_PID}" 2>/dev/null || true; wait "${HOLDER_PID}" 2>/dev/null || true

# 3. Fallback when all slots are busy
mkdir -p "${tmp}/s3/aerial"; hold_lock "${tmp}/s3/aerial/slot-0.lock"
(
  BAZEL_SLOTS_ROOT="${tmp}/s3" BAZEL_SLOT_COUNT=1 UBUNTU_HOME="${tmp}/h3" RUNNER_LABELS="self-hosted,ci" TARGET_REPO="aerial"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  [[ -z "${BAZEL_SLOT_DIR:-}" && ! -f "${UBUNTU_HOME}/.bazelrc" ]] || fail "expected busy fallback"
  ! true >&9 2>/dev/null || fail "FD 9 open on fallback"
)
kill "${HOLDER_PID}" 2>/dev/null || true; wait "${HOLDER_PID}" 2>/dev/null || true

# 4. Production launch_runner does not leak FD 9 to child runner process
fake_runner="${tmp}/fake-runner"
printf '#!/usr/bin/env bash\n! true >&9 2>/dev/null || exit 42\n' > "${fake_runner}"; chmod +x "${fake_runner}"
(
  run_as_ubuntu() { "$@"; }
  BAZEL_SLOTS_ROOT="${tmp}/s4" BAZEL_SLOT_COUNT=1 UBUNTU_HOME="${tmp}/h4" RUNNER_LABELS="self-hosted,ci" TARGET_REPO="aerial" RUNNER_CMD="${fake_runner}"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  launch_runner; wait "${RUNNER_PID}" || fail "launch_runner leaked FD 9 to child"
  exec 9>&-
)

# 5. release_bazel_slot shuts down only when server.pid.txt exists, closes FD 9 for bazel & parent
call_log="${tmp}/bazel-calls.log"; fake_bazel="${tmp}/fake-bazel"
printf '#!/usr/bin/env bash\n! true >&9 2>/dev/null || exit 43\necho "$*" >> "%s"\n' "${call_log}" > "${fake_bazel}"; chmod +x "${fake_bazel}"
(
  run_as_ubuntu() { "$@"; }
  BAZEL_SLOTS_ROOT="${tmp}/s5" BAZEL_SLOT_COUNT=1 UBUNTU_HOME="${tmp}/h5a" RUNNER_LABELS="self-hosted,ci" TARGET_REPO="aerial" BAZEL_BIN="${fake_bazel}"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot; release_bazel_slot
  [[ ! -f "${call_log}" ]] || fail "unexpected shutdown without server.pid.txt"
  ! true >&9 2>/dev/null || fail "FD 9 not closed"
  flock -n "${tmp}/s5/aerial/slot-0.lock" true || fail "lock not released"
)
(
  run_as_ubuntu() { "$@"; }
  BAZEL_SLOTS_ROOT="${tmp}/s5" BAZEL_SLOT_COUNT=1 UBUNTU_HOME="${tmp}/h5b" RUNNER_LABELS="self-hosted,ci" TARGET_REPO="aerial" BAZEL_BIN="${fake_bazel}"
  mkdir -p "${UBUNTU_HOME}"; acquire_bazel_slot
  mkdir -p "${BAZEL_SLOT_DIR}/server"; echo 12345 > "${BAZEL_SLOT_DIR}/server/server.pid.txt"
  release_bazel_slot
  assert_eq "--output_base=${tmp}/s5/aerial/slot-0 shutdown" "$(cat "${call_log}")" "shutdown args"
  ! true >&9 2>/dev/null || fail "FD 9 not closed after shutdown"
  flock -n "${tmp}/s5/aerial/slot-0.lock" true || fail "lock not released after shutdown"
)

# 6. Stale-slot pruning removes unlocked stale dirs, skips locked/fresh dirs, preserves .lock files
sd="${tmp}/s6/aerial"; mkdir -p "${sd}/slot-0" "${sd}/slot-1" "${sd}/slot-2"
touch "${sd}/slot-0.lock" "${sd}/slot-1.lock" "${sd}/slot-2.lock"
touch -d "5 days ago" "${sd}/slot-0.lock" "${sd}/slot-1.lock"
hold_lock "${sd}/slot-1.lock"
BAZEL_SLOTS_ROOT="${tmp}/s6" prune_stale_bazel_slots
kill "${HOLDER_PID}" 2>/dev/null || true; wait "${HOLDER_PID}" 2>/dev/null || true
[[ ! -d "${sd}/slot-0" && -f "${sd}/slot-0.lock" ]] || fail "stale unlocked slot-0 not pruned cleanly"
[[ -d "${sd}/slot-1" && -f "${sd}/slot-1.lock" ]] || fail "stale locked slot-1 should be kept"
[[ -d "${sd}/slot-2" && -f "${sd}/slot-2.lock" ]] || fail "fresh slot-2 should be kept"

echo "All github-runner entrypoint tests passed."
