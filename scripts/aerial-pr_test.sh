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

eval "$(grep -E '^(norm_repo|parse_repo_spec|resolve_config_repo)\(\)' "$SCRIPT")"
eval "$(sed -n '/^resolve_owner()/,/^}/p' "$SCRIPT")"

reset_repo_state() {
  REPO_OWNER=""
  REPO_NAME="aerial"
  REPO_EXP=0
  OWNER_EXP=0
}

make_git_origin() {
  local dir="$1" url="$2"
  rm -rf "$dir"
  mkdir -p "$dir"
  git -C "$dir" init -q
  git -C "$dir" remote add origin "$url"
}

cfg_dir="$tmp_dir/cfg"

# Bare aerial-config with HTTPS GitHub origin resolves custom repo name.
make_git_origin "$cfg_dir" "https://github.com/acme/custom-cfg.git"
reset_repo_state
parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner
AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
[ "$REPO_OWNER" = "acme" ] || { echo "FAIL https owner: got=$REPO_OWNER" >&2; exit 1; }
[ "$REPO_NAME" = "custom-cfg" ] || { echo "FAIL https repo: got=$REPO_NAME" >&2; exit 1; }

# Bare aerial-config with egress-proxy origin resolves custom repo name.
make_git_origin "$cfg_dir" "http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/acme/aerial-e2e-123.git"
reset_repo_state
parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner
AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
[ "$REPO_OWNER" = "acme" ] || { echo "FAIL egress owner: got=$REPO_OWNER" >&2; exit 1; }
[ "$REPO_NAME" = "aerial-e2e-123" ] || { echo "FAIL egress repo: got=$REPO_NAME" >&2; exit 1; }

# Explicit owner/aerial-config preserves REPO_NAME=aerial-config even when AERIAL_CONFIG_DIR points to a custom repo.
reset_repo_state
parse_repo_spec "other/aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner
AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
[ "$REPO_OWNER" = "other" ] || { echo "FAIL explicit owner: got=$REPO_OWNER" >&2; exit 1; }
[ "$REPO_NAME" = "aerial-config" ] || { echo "FAIL explicit repo: got=$REPO_NAME" >&2; exit 1; }

# Non-config repo preserves REPO_NAME=aerial.
reset_repo_state
parse_repo_spec "aerial"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner
AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
[ "$REPO_NAME" = "aerial" ] || { echo "FAIL non-config repo: got=$REPO_NAME" >&2; exit 1; }

# Missing config dir safely falls back to REPO_NAME=aerial-config.
reset_repo_state
parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$tmp_dir/missing-cfg" resolve_config_repo
[ "$REPO_NAME" = "aerial-config" ] || { echo "FAIL missing cfg fallback: got=$REPO_NAME" >&2; exit 1; }

# Non-matching origin remote safely falls back to REPO_NAME=aerial-config.
make_git_origin "$cfg_dir" "https://gitlab.example.com/acme/custom-cfg.git"
reset_repo_state
parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
[ "$REPO_NAME" = "aerial-config" ] || { echo "FAIL non-matching remote fallback: got=$REPO_NAME" >&2; exit 1; }
