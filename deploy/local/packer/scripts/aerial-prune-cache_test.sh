#!/usr/bin/env bash
set -euo pipefail
PRUNER="$(dirname "${BASH_SOURCE[0]}")/aerial-prune-cache.sh"
[[ -x "$PRUNER" ]] || { echo "missing executable pruner: $PRUNER" >&2; exit 1; }
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
K3S_LOG="$TMP/k3s.log"; PROC="$TMP/proc"; mkdir -p "$PROC"
printf '#!/usr/bin/env bash\necho "$*" >> "%s"\nexit 1\n' "$K3S_LOG" > "$TMP/mock-k3s"; chmod +x "$TMP/mock-k3s"
run_p() { AERIAL_K3S_BIN="$TMP/mock-k3s" AERIAL_ROOT_DIR="$TMP" AERIAL_STATE_DIR="$TMP" AERIAL_PROC_DIR="$PROC" "$PRUNER" "$@"; }

# 1. Missing cache dir is a clean no-op
AERIAL_CACHE_DIR="$TMP/missing" AERIAL_EMERGENCY_THRESHOLD=100 run_p

# 2. Fixture setup
C="$TMP/cache"
mkdir -p "$C/bazel-slots/repo/slot-locked" "$C/bazel-slots/repo/slot-old/ro" "$C/bazel-slots/repo/slot-2d" "$C/bazel-slots/repo/slot-with space"
mkdir -p "$C/bazel-repo-contents/old-hash/u1" "$C/bazel-repo-contents/touched-hash/u2" "$C/bazel-repo-cache/content_addressable/sha256/old" "$C/bazel-repo-cache/content_addressable/sha256/fresh"
mkdir -p "$C/go-build/00" "$C/go/pkg/mod/example.com/pkg@v1" "$C/go/bin"
echo x > "$C/bazel-slots/repo/slot-locked/d"; : > "$C/bazel-slots/repo/slot-locked/lock"
echo x > "$C/bazel-slots/repo/slot-old/ro/f"; chmod 0444 "$C/bazel-slots/repo/slot-old/ro/f"; chmod 0555 "$C/bazel-slots/repo/slot-old/ro"
echo x > "$C/bazel-slots/repo/slot-2d/d"; echo x > "$C/bazel-slots/repo/slot-with space/d"
echo x > "$C/bazel-repo-contents/old-hash/u1/f"; echo r > "$C/bazel-repo-contents/old-hash/u1.recorded_inputs"
echo x > "$C/bazel-repo-contents/touched-hash/u2/f"; echo r > "$C/bazel-repo-contents/touched-hash/u2.recorded_inputs"
ln "$C/bazel-repo-contents/old-hash/u1/f" "$C/bazel-repo-cache/content_addressable/sha256/old/file"; echo x > "$C/bazel-repo-cache/content_addressable/sha256/fresh/file"
echo x > "$C/go-build/00/old"; echo x > "$C/go-build/00/fresh"; echo x > "$C/go/pkg/mod/example.com/pkg@v1/a.go"; echo tool > "$C/go/bin/mytool"
: > "$C/bazel-slots/repo/slot-locked.lock"; : > "$C/bazel-slots/repo/slot-old.lock"; : > "$C/bazel-slots/repo/slot-2d.lock"; : > "$C/bazel-slots/repo/slot-with space.lock"; : > "$C/bazel-repo-contents/gc_lock"
touch -d "5 days ago" "$C/bazel-slots/repo/slot-locked" "$C/bazel-slots/repo/slot-locked.lock" "$C/bazel-slots/repo/slot-old" "$C/bazel-slots/repo/slot-old.lock" "$C/bazel-slots/repo/slot-with space" "$C/bazel-slots/repo/slot-with space.lock"
touch -d "2 days ago" "$C/bazel-slots/repo/slot-2d" "$C/bazel-slots/repo/slot-2d.lock"
touch -d "10 days ago" "$C/bazel-repo-contents/old-hash" "$C/bazel-repo-contents/old-hash/u1.recorded_inputs" "$C/bazel-repo-contents/touched-hash" "$C/bazel-repo-cache/content_addressable/sha256/old/file" "$C/go-build/00/old" "$C/go/pkg/mod/example.com/pkg@v1/a.go"

# 3. Active POSIX fcntl locks (gc_lock and <slot>/lock) block Bazel repo-cache pruning, and active go process blocks Go cache pruning
mkdir -p "$PROC/123"; echo go > "$PROC/123/comm"
dd if=/dev/zero of="$C/go/pkg/mod/example.com/pkg@v1/big" bs=1024 count=20 status=none
if command -v python3 >/dev/null 2>&1; then
  exec 7>"$C/bazel-slots/repo/slot-locked.lock"; flock -n 7
  AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=100 AERIAL_GO_PKG_MAX_KB=10 AERIAL_K3S_BIN="$TMP/mock-k3s" AERIAL_ROOT_DIR="$TMP" AERIAL_STATE_DIR="$TMP" AERIAL_PROC_DIR="$PROC" \
    python3 -c 'import fcntl,subprocess,sys; f=open(sys.argv[1],"r+"); fcntl.lockf(f,fcntl.LOCK_SH); sys.exit(subprocess.call([sys.argv[2]]))' "$C/bazel-repo-contents/gc_lock" "$PRUNER"
  test -d "$C/bazel-repo-contents/old-hash"; test -f "$C/bazel-repo-cache/content_addressable/sha256/old/file"; test -d "$C/bazel-slots/repo/slot-locked"
  test -f "$C/go-build/00/old"; test -f "$C/go/pkg/mod/example.com/pkg@v1/big"
  exec 7>&-
  AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=100 AERIAL_GO_PKG_MAX_KB=10 AERIAL_K3S_BIN="$TMP/mock-k3s" AERIAL_ROOT_DIR="$TMP" AERIAL_STATE_DIR="$TMP" AERIAL_PROC_DIR="$PROC" \
    python3 -c 'import fcntl,subprocess,sys; f=open(sys.argv[1],"r+"); fcntl.lockf(f,fcntl.LOCK_EX); sys.exit(subprocess.call([sys.argv[2]]))' "$C/bazel-slots/repo/slot-locked/lock" "$PRUNER"
  test -d "$C/bazel-repo-contents/old-hash"; test -f "$C/bazel-repo-cache/content_addressable/sha256/old/file"; test -d "$C/bazel-slots/repo/slot-locked"
fi
rm -rf "$PROC/123" "$C/go/pkg/mod/example.com/pkg@v1/big"

# 4. Idle CI runner holding slot-locked.lock protects slot-locked ONLY; shared caches still prune; old under-budget gomodcache survives
exec 7>"$C/bazel-slots/repo/slot-locked.lock"; flock -n 7
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=100 run_p
test -d "$C/bazel-slots/repo/slot-locked"; test ! -e "$C/bazel-slots/repo/slot-old"; test ! -e "$C/bazel-slots/repo/slot-with space"; test -d "$C/bazel-slots/repo/slot-2d"
test ! -e "$C/bazel-repo-contents/old-hash"; test -d "$C/bazel-repo-contents/touched-hash"
test ! -e "$C/bazel-repo-cache/content_addressable/sha256/old/file"; test -f "$C/bazel-repo-cache/content_addressable/sha256/fresh/file"
test ! -e "$C/go-build/00/old"; test -f "$C/go-build/00/fresh"; test -f "$C/go/pkg/mod/example.com/pkg@v1/a.go"; test -f "$C/go/bin/mytool"
exec 7>&-

# 5. Pre-rollout removes 2-day-old slot, keeps under-budget old gomodcache, invokes crictl rmi --prune
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=100 run_p --pre-rollout
test ! -e "$C/bazel-slots/repo/slot-2d"; test -f "$C/go/pkg/mod/example.com/pkg@v1/a.go"; grep -q "crictl rmi --prune" "$K3S_LOG"

# 6. Over-budget gomodcache clears atomically while go/bin survives
dd if=/dev/zero of="$C/go/pkg/mod/example.com/pkg@v1/big" bs=1024 count=20 status=none
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=100 AERIAL_GO_PKG_MAX_KB=10 run_p
test ! -e "$C/go/pkg/mod"; test -f "$C/go/bin/mytool"

# 7. Emergency checks share threshold, active bazel lock, active go process, and idle purge
mkdir -p "$C/bazel-disk/sub" "$C/go/pkg/mod/x"; echo x > "$C/bazel-disk/sub/blob"; echo x > "$C/go/pkg/mod/x/f"; : > "$K3S_LOG"
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=0 AERIAL_CACHE_MIN_SHARE_PCT=99 run_p
test -f "$C/bazel-disk/sub/blob"; grep -q "crictl rmi --prune" "$K3S_LOG"
if command -v python3 >/dev/null 2>&1; then
  AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=0 AERIAL_CACHE_MIN_SHARE_PCT=0 AERIAL_K3S_BIN="$TMP/mock-k3s" AERIAL_ROOT_DIR="$TMP" AERIAL_STATE_DIR="$TMP" AERIAL_PROC_DIR="$PROC" \
    python3 -c 'import fcntl,subprocess,sys; f=open(sys.argv[1],"r+"); fcntl.lockf(f,fcntl.LOCK_EX); sys.exit(subprocess.call([sys.argv[2]]))' "$C/bazel-slots/repo/slot-locked/lock" "$PRUNER"
  test -d "$C/bazel-slots/repo/slot-locked"; test -f "$C/bazel-disk/sub/blob"; test ! -e "$C/go/pkg/mod"
fi
mkdir -p "$C/go/pkg/mod/x" "$PROC/456"; echo x > "$C/go/pkg/mod/x/f"; echo go > "$PROC/456/comm"
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=0 AERIAL_CACHE_MIN_SHARE_PCT=0 run_p
test -f "$C/go/pkg/mod/x/f"; test ! -e "$C/bazel-repo-contents/touched-hash"; test -e "$C/bazel-repo-contents/gc_lock"
rm -rf "$PROC/456"
AERIAL_CACHE_DIR="$C" AERIAL_EMERGENCY_THRESHOLD=0 AERIAL_CACHE_MIN_SHARE_PCT=0 run_p
test ! -e "$C/bazel-disk/sub/blob"; test -d "$C/bazel-disk"; test ! -e "$C/go/pkg/mod"; test -f "$C/go/bin/mytool"
echo "ALL PRUNER TESTS PASSED"
