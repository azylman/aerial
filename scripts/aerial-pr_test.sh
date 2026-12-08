#!/usr/bin/env bash
set -euo pipefail

SCRIPT="$(dirname "$0")/aerial-pr.sh"
eval "$(grep '^resolve_author_email()' "$SCRIPT")"

tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT

# Missing config file falls back to default.
got=$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/missing.yaml" resolve_author_email)
[ "$got" = "aerial@noreply.github.com" ] || { echo "FAIL missing file: got=$got" >&2; exit 1; }

# Config file without git_author_email falls back to default.
printf 'model: foo\n' > "$tmp_dir/config.yaml"
got=$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)
[ "$got" = "aerial@noreply.github.com" ] || { echo "FAIL missing key: got=$got" >&2; exit 1; }

# Quoted and commented YAML value is parsed cleanly.
printf 'model: foo\ngit_author_email: "dev@example.com" # trailing comment\n' > "$tmp_dir/config.yaml"
got=$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)
[ "$got" = "dev@example.com" ] || { echo "FAIL yaml value: got=$got" >&2; exit 1; }

# Environment variable overrides config file.
got=$(AERIAL_GIT_AUTHOR_EMAIL="override@example.com" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)
[ "$got" = "override@example.com" ] || { echo "FAIL env override: got=$got" >&2; exit 1; }
