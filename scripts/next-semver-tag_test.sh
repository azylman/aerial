#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
NEXT_TAG="${SCRIPT_DIR}/next-semver-tag.sh"

assert_eq() {
  local got="$1" want="$2" label="$3"
  if [[ "${got}" != "${want}" ]]; then
    echo "FAIL (${label}): got '${got}', want '${want}'" >&2
    exit 1
  fi
}

# 1. Empty input initializes at v0.1.0.
assert_eq "$(printf '' | bash "${NEXT_TAG}" desktop)" "desktop/v0.1.0" "empty desktop"
assert_eq "$(printf '' | bash "${NEXT_TAG}" vm)" "vm/v0.1.0" "empty vm"

# 2. Increments highest numeric SemVer (including multi-digit minor/patch) and ignores other prefixes, prereleases, and legacy tags.
TAGS=$(cat <<'EOF'
refs/tags/desktop/v0.1.0
refs/tags/desktop/v0.2.0
refs/tags/desktop/v0.10.0
refs/tags/desktop/v0.9.9
refs/tags/desktop/v0.11.0-rc.1
refs/tags/desktop-20261209-191529
refs/tags/vm/v1.0.0
EOF
)
assert_eq "$(printf '%s\n' "${TAGS}" | bash "${NEXT_TAG}" desktop)" "desktop/v0.10.1" "desktop numeric sort and filter"
assert_eq "$(printf '%s\n' "${TAGS}" | bash "${NEXT_TAG}" vm)" "vm/v1.0.1" "vm prefix filter"

# 3. Handles bare tag names without refs/tags/ prefix.
assert_eq "$(printf 'desktop/v0.2.0\ndesktop/v0.2.3\n' | bash "${NEXT_TAG}" desktop)" "desktop/v0.2.4" "bare tag names"

echo "PASS: next-semver-tag_test.sh"
