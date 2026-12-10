#!/usr/bin/env bash
set -euo pipefail

# Compute the next patch SemVer tag for a prefixed release stream (e.g. desktop/v0.2.0 -> desktop/v0.2.1).
# Reads newline-delimited tag names (or refs/tags/<tag>) from stdin.
next_semver_tag() {
  local prefix="${1:?usage: next-semver-tag.sh <prefix>}"
  awk -v prefix="${prefix}" '
    BEGIN {
      has_any = 0
      max_maj = 0; max_min = 0; max_pat = 0
      re = "^" prefix "/v([0-9]+)\\.([0-9]+)\\.([0-9]+)$"
    }
    {
      line = $0
      sub(/^refs\/tags\//, "", line)
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", line)
      if (line == "") next
      if (index(line, prefix "/v") != 1) next
      rest = substr(line, length(prefix) + 3)
      n = split(rest, parts, ".")
      if (n != 3) next
      if (parts[1] !~ /^[0-9]+$/ || parts[2] !~ /^[0-9]+$/ || parts[3] !~ /^[0-9]+$/) next
      maj = parts[1] + 0
      min = parts[2] + 0
      pat = parts[3] + 0
      if (!has_any || maj > max_maj || (maj == max_maj && min > max_min) || (maj == max_maj && min == max_min && pat > max_pat)) {
        has_any = 1
        max_maj = maj
        max_min = min
        max_pat = pat
      }
    }
    END {
      if (!has_any) {
        printf "%s/v0.1.0\n", prefix
      } else {
        printf "%s/v%d.%d.%d\n", prefix, max_maj, max_min, max_pat + 1
      }
    }
  '
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  next_semver_tag "$@"
fi
