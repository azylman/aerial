#!/usr/bin/env bash
set -euo pipefail

open_setup_wizard_tunnel() {
  local vm_name="$1" vm_zone="$2" project_id="$3" svc_ip="$4" preview_url="$5" preview_host="$6" oauth_consent_url="$7" oauth_creds_url="$8"
  local tunnel_pid="" tunnel_log="" tunnel_ready="false" tunnel_rc=0

  if (exec 3<>/dev/tcp/127.0.0.1/8080) 2>/dev/null; then
    echo "Local port 127.0.0.1:8080 is already in use." >&2
    echo "Close any earlier Setup Wizard tunnel or local process on port 8080 and try again." >&2
    return 1
  fi

  echo "Opening IAP tunnel to ${vm_name} Setup Wizard..."
  tunnel_log="$(mktemp)"
  gcloud compute ssh "${vm_name}" --zone="${vm_zone}" --project="${project_id}" --tunnel-through-iap --quiet \
    -- -N -o ExitOnForwardFailure=yes -L "127.0.0.1:8080:${svc_ip}:8090" >"${tunnel_log}" 2>&1 &
  tunnel_pid=$!
  # shellcheck disable=SC2064
  trap "kill '${tunnel_pid}' >/dev/null 2>&1 || true; rm -f '${tunnel_log}'" EXIT RETURN
  trap 'printf "\nClosing IAP tunnel...\n"; exit 0' INT TERM

  for _ in $(seq 1 30); do
    if ! kill -0 "${tunnel_pid}" 2>/dev/null; then
      echo "IAP tunnel failed to start:" >&2
      cat "${tunnel_log}" >&2
      return 1
    fi
    if curl -fsS "http://127.0.0.1:8080/healthz" >/dev/null 2>&1; then
      tunnel_ready="true"
      break
    fi
    sleep 1
  done
  if [[ "${tunnel_ready}" != "true" ]]; then
    echo "Timed out waiting for local IAP tunnel on http://127.0.0.1:8080/healthz:" >&2
    cat "${tunnel_log}" >&2
    return 1
  fi

  cat <<EOF

======================================================================
  Aerial is running — Setup Wizard tunnel is LIVE!
======================================================================

  NEXT STEP: Open the Setup Wizard in your browser to finish setup:
    ${preview_url}
EOF
  if [[ -n "${preview_host}" ]]; then
    echo "    (or click Web Preview -> \"Preview on port 8080\" in Cloud Shell)"
  fi
  cat <<EOF

  IMPORTANT:
    - Keep this terminal tab open while you complete the Setup Wizard.
    - It is normal for this terminal to sit idle while the tunnel is active.
    - Press Ctrl+C here once you've finished the wizard to close the tunnel.

  Optional Google OAuth links (if connecting Gmail / Calendar / Tasks):
    Consent screen: ${oauth_consent_url}
    Credentials:    ${oauth_creds_url}
======================================================================
EOF

  wait "${tunnel_pid}" || tunnel_rc=$?
  if [[ "${tunnel_rc}" -ne 0 && "${tunnel_rc}" -ne 130 && "${tunnel_rc}" -ne 143 ]]; then
    echo "IAP tunnel exited unexpectedly (status ${tunnel_rc}):" >&2
    [[ -s "${tunnel_log}" ]] && cat "${tunnel_log}" >&2
    return "${tunnel_rc}"
  fi
}

open_setup_wizard_tunnel "$@"
