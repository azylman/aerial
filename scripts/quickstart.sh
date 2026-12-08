#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat << 'EOF'
Usage: quickstart.sh [options]
Bootstrap an Aerial cluster on a single-node k3s host from scratch.
Idempotently verifies/creates the private aerial-config repository,
installs k3s and Flux CLI if missing, seeds bootstrap secrets,
bootstraps Flux CD, and launches agy authentication in eri-restate.

Required: GITHUB_PAT, DISCORD_BOT_TOKEN (read from env or prompted interactively on a TTY)
Optional: GITHUB_OWNER, AERIAL_CONFIG_REPO (aerial-config), AERIAL_TEMPLATE_REPO (azylman/aerial-config-example)
          KUBECONFIG (~/.kube/config), AERIAL_WAIT_TIMEOUT (15m), AERIAL_POD_CREATE_TIMEOUT_SECONDS (1500)
Options:  -h, --help
EOF
}

for a in "$@"; do case "$a" in -h|--help) usage; exit 0;; esac; done
if [ -z "${GITHUB_PAT:-}" ] && (: </dev/tty) 2>/dev/null; then read -rsp "GitHub Personal Access Token (GITHUB_PAT): " GITHUB_PAT </dev/tty || true; echo >&2; fi
if [ -z "${DISCORD_BOT_TOKEN:-}" ] && (: </dev/tty) 2>/dev/null; then read -rsp "Discord Bot Token (DISCORD_BOT_TOKEN): " DISCORD_BOT_TOKEN </dev/tty || true; echo >&2; fi
[ -z "${GITHUB_PAT:-}" ] && { echo "ERROR: GITHUB_PAT environment variable is required" >&2; exit 1; }
[ -z "${DISCORD_BOT_TOKEN:-}" ] && { echo "ERROR: DISCORD_BOT_TOKEN environment variable is required" >&2; exit 1; }
AERIAL_CONFIG_REPO="${AERIAL_CONFIG_REPO:-aerial-config}"
AERIAL_TEMPLATE_REPO="${AERIAL_TEMPLATE_REPO:-azylman/aerial-config-example}"; KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"
export KUBECONFIG; AERIAL_WAIT_TIMEOUT="${AERIAL_WAIT_TIMEOUT:-15m}"
AERIAL_POD_CREATE_TIMEOUT_SECONDS="${AERIAL_POD_CREATE_TIMEOUT_SECONDS:-1500}"
if [ -z "${GITHUB_OWNER:-}" ]; then
  user_json=$(curl -fsS -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "https://api.github.com/user" 2>/dev/null || true)
  [ -z "$user_json" ] && { echo "ERROR: Failed to fetch authenticated user from https://api.github.com/user" >&2; exit 1; }
  GITHUB_OWNER=$(echo "$user_json" | sed -n 's/.*"login"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
  [ -z "$GITHUB_OWNER" ] && { echo "ERROR: Failed to extract login from https://api.github.com/user response" >&2; exit 1; }
fi
[[ "$GITHUB_OWNER" =~ ^[A-Za-z0-9._-]+$ ]] || { echo "ERROR: Invalid GITHUB_OWNER '$GITHUB_OWNER'. Must match ^[A-Za-z0-9._-]+$" >&2; exit 1; }
[[ "$AERIAL_CONFIG_REPO" =~ ^[A-Za-z0-9._-]+$ ]] || { echo "ERROR: Invalid AERIAL_CONFIG_REPO '$AERIAL_CONFIG_REPO'. Must match ^[A-Za-z0-9._-]+$" >&2; exit 1; }
[[ "$AERIAL_TEMPLATE_REPO" =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ ]] || { echo "ERROR: Invalid AERIAL_TEMPLATE_REPO '$AERIAL_TEMPLATE_REPO'. Must match ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$" >&2; exit 1; }
[[ "$AERIAL_POD_CREATE_TIMEOUT_SECONDS" =~ ^[1-9][0-9]*$ ]] || { echo "ERROR: Invalid AERIAL_POD_CREATE_TIMEOUT_SECONDS '$AERIAL_POD_CREATE_TIMEOUT_SECONDS'. Must be a positive integer" >&2; exit 1; }
repo_status=$(curl -sS -o /dev/null -w "%{http_code}" -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$GITHUB_OWNER/$AERIAL_CONFIG_REPO" 2>/dev/null || true)
if [ "$repo_status" = "404" ]; then
  echo "Repository $GITHUB_OWNER/$AERIAL_CONFIG_REPO not found. Generating from template $AERIAL_TEMPLATE_REPO..."
  curl -fsS -X POST -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$AERIAL_TEMPLATE_REPO/generate" -d "{\"owner\":\"$GITHUB_OWNER\",\"name\":\"$AERIAL_CONFIG_REPO\",\"private\":true}" >/dev/null
  echo "Waiting for repository initialization..."; ready=0
  for ((i=1; i<=15; i++)); do
    commit_status=$(curl -sS -o /dev/null -w "%{http_code}" -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$GITHUB_OWNER/$AERIAL_CONFIG_REPO/commits/main" 2>/dev/null || true)
    [ "$commit_status" = "200" ] && { ready=1; break; }
    sleep 1
  done
  [ "$ready" -eq 1 ] || { echo "ERROR: Timed out waiting for repository $GITHUB_OWNER/$AERIAL_CONFIG_REPO to initialize from template" >&2; exit 1; }
  echo "Repository $GITHUB_OWNER/$AERIAL_CONFIG_REPO initialized successfully."
elif [ "$repo_status" = "200" ]; then echo "Repository $GITHUB_OWNER/$AERIAL_CONFIG_REPO exists."
else echo "ERROR: Unexpected HTTP status ${repo_status:-failed} checking https://api.github.com/repos/$GITHUB_OWNER/$AERIAL_CONFIG_REPO" >&2; exit 1; fi
gh_get() {
  local url="https://api.github.com/repos/$GITHUB_OWNER/$AERIAL_CONFIG_REPO/contents/$1" raw code json
  raw=$(curl -sS -w "\n%{http_code}" -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "$url" 2>/dev/null || true)
  code=$(printf '%s\n' "$raw" | tail -n1); [ "$code" = "404" ] && return 1
  [ "$code" = "200" ] || { echo "ERROR: Unexpected HTTP status ${code:-failed} fetching $url" >&2; exit 1; }
  json=$(printf '%s\n' "$raw" | sed '$d'); gh_sha=$(printf '%s' "$json" | sed -n 's/.*"sha"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
  gh_content=$(printf '%s' "$json" | tr -d '\n\r' | sed -n 's/.*"content"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | sed 's/\\n//g' | base64 -d 2>/dev/null || true)
  [ -n "$gh_sha" ] && [ -n "$gh_content" ] || { echo "ERROR: Failed to decode $1 from $GITHUB_OWNER/$AERIAL_CONFIG_REPO" >&2; exit 1; }
}
gh_put() { local b64; b64=$(printf '%s\n' "$3" | base64 | tr -d '\n\r'); curl -fsS -X PUT -H "Authorization: token $GITHUB_PAT" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$GITHUB_OWNER/$AERIAL_CONFIG_REPO/contents/$1" -d "{\"message\":\"$2\",\"content\":\"$b64\",\"sha\":\"$gh_sha\",\"branch\":\"main\"}" >/dev/null; }
if gh_get "services/vanadis/vanadis.yaml" && printf '%s' "$gh_content" | grep -q 'your-github-username'; then
  vanadis_updated=$(printf '%s\n' "$gh_content" | sed "s/your-github-username/$GITHUB_OWNER/g")
  if ! printf '%s\n' "$vanadis_updated" | grep -q 'github_credential:'; then
    if printf '%s\n' "$vanadis_updated" | grep -q '^[[:space:]]*vanadis_restate:'; then vanadis_updated=$(printf '%s\n' "$vanadis_updated" | awk '/^[[:space:]]*vanadis_restate:/{print; match($0, /^[[:space:]]*/); indent=substr($0, 1, RLENGTH) "  "; print indent "github_credential: pat"; next}1')
    else vanadis_updated=$(printf '%s\nvanadis_restate:\n  github_credential: pat\n' "$vanadis_updated"); fi
  fi
  gh_put "services/vanadis/vanadis.yaml" "chore: configure vanadis github_owner" "$vanadis_updated"
fi
if gh_get "k8s/cluster-overrides.yaml"; then
  overrides_updated=$(printf '%s\n' "$gh_content" | sed "s|https://github.com/your-github-username/aerial-config\.git|https://github.com/$GITHUB_OWNER/$AERIAL_CONFIG_REPO.git|g; s|your-github-username|$GITHUB_OWNER|g")
  printf '%s\n' "$overrides_updated" | grep -qE 'GITHUB_APP_ID:|GITSYNC_PAT_KEY:' || overrides_updated=$(printf '%s\n' "$overrides_updated" | awk '/^[[:space:]]*AERIAL_CONFIG_REPO_URL:/{found=1; print; match($0, /^[[:space:]]*/); indent=substr($0, 1, RLENGTH); print indent "GITSYNC_USERNAME: \"x-access-token\"\n" indent "GITSYNC_PAT_KEY: \"GITHUB_PAT\""; next}1; END{if(!found) exit 1}') || { echo "ERROR: Failed to insert GITSYNC_PAT_KEY into k8s/cluster-overrides.yaml" >&2; exit 1; }; [ "$overrides_updated" = "$gh_content" ] || gh_put "k8s/cluster-overrides.yaml" "chore: configure cluster-overrides git-sync auth" "$overrides_updated"
fi
ensure_kubeconfig_readable() { if [ "$(id -u)" -ne 0 ] && [ -e "$KUBECONFIG" ] && [ ! -r "$KUBECONFIG" ] && command -v sudo >/dev/null 2>&1; then sudo chown "$(id -u):$(id -g)" "$KUBECONFIG"; fi; }
if ! command -v k3s >/dev/null 2>&1; then
  echo "k3s not found. Installing single-node k3s..."; mkdir -p "$(dirname "$KUBECONFIG")"
  kubelet_conf_dir="/var/lib/rancher/k3s/agent/etc/kubelet.conf.d"; kubelet_conf=$'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\nmaxParallelImagePulls: 5\n'
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then sudo install -d -m 0755 "$kubelet_conf_dir"; printf '%s' "$kubelet_conf" | sudo tee "$kubelet_conf_dir/10-parallel-pulls.conf" >/dev/null; else install -d -m 0755 "$kubelet_conf_dir"; printf '%s' "$kubelet_conf" > "$kubelet_conf_dir/10-parallel-pulls.conf"; fi
  curl -sfL "https://get.k3s.io" | sh -s - --disable traefik --write-kubeconfig "$KUBECONFIG" --write-kubeconfig-mode 600
  ensure_kubeconfig_readable
  echo "Waiting for k3s API server readiness..."; k3s_ready=0
  for ((i=1; i<=30; i++)); do kubectl get namespace default >/dev/null 2>&1 && { k3s_ready=1; break; }; sleep 1; done
  [ "$k3s_ready" -eq 1 ] || { echo "ERROR: Timed out waiting for k3s API server to become ready" >&2; exit 1; }
fi
ensure_kubeconfig_readable
if ! command -v flux >/dev/null 2>&1; then
  echo "Flux CLI not found. Installing flux..."
  if command -v sudo >/dev/null 2>&1 && [ "$(id -u)" -ne 0 ]; then curl -fsSL "https://fluxcd.io/install.sh" | sudo bash; else curl -fsSL "https://fluxcd.io/install.sh" | bash; fi
fi
echo "Pre-creating hostPath directories..."
if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then sudo install -d -o 1000 -g 1000 -m 0755 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth; else install -d -o 1000 -g 1000 -m 0755 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth; fi
echo "Seeding bootstrap secrets..."; kubectl create secret generic aerial-bootstrap-secrets --from-literal=DISCORD_BOT_TOKEN="$DISCORD_BOT_TOKEN" --from-literal=GITHUB_PAT="$GITHUB_PAT" --dry-run=client -o yaml | kubectl apply -f -
echo "Bootstrapping Flux CD on $GITHUB_OWNER/$AERIAL_CONFIG_REPO..."; GITHUB_TOKEN="$GITHUB_PAT" flux bootstrap github --owner="$GITHUB_OWNER" --repository="$AERIAL_CONFIG_REPO" --branch=main --path=clusters/default --personal
echo "Waiting for eri-restate RestateDeployment to be created..."; deadline=$(( $(date +%s) + AERIAL_POD_CREATE_TIMEOUT_SECONDS ))
while ! kubectl get restatedeployment/eri-restate >/dev/null 2>&1; do [ "$(date +%s)" -ge "$deadline" ] && { echo "ERROR: Timed out after ${AERIAL_POD_CREATE_TIMEOUT_SECONDS}s waiting for eri-restate RestateDeployment to be created by Flux" >&2; exit 1; }; sleep 5; done
echo "Waiting for eri-restate RestateDeployment to become ready..."; kubectl wait --for=condition=Ready restatedeployment/eri-restate --timeout="$AERIAL_WAIT_TIMEOUT"
pod_name=$(kubectl get pod -l app.kubernetes.io/name=eri-restate --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.metadata.name}{"|"}{.metadata.deletionTimestamp}{"|"}{range .status.conditions[?(@.type=="Ready")]}{.status}{end}{"\n"}{end}' 2>/dev/null | awk -F'|' '$2 == "" && $3 == "True" {print $1; exit}')
[ -n "$pod_name" ] || { echo "ERROR: No Ready eri-restate pod found after RestateDeployment became ready" >&2; exit 1; }
if (: </dev/tty) 2>/dev/null; then kubectl exec -it "$pod_name" -c eri-restate -- agy </dev/tty
else echo "To authenticate your execution engine (agy), run:"; echo "kubectl exec -it $pod_name -c eri-restate -- agy"; fi
