#!/usr/bin/env bash
set -euo pipefail

# Install idempotent local first-boot bootstrap unit for Flux and Setup Wizard.
provision_local_image() {
  install -d -m 0755 /var/lib/aerial
  cat <<'EOF' > /usr/local/bin/aerial-first-boot.sh
#!/usr/bin/env bash
set -euo pipefail

export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

for _ in $(seq 1 90); do
  if /usr/local/bin/k3s kubectl get nodes >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
/usr/local/bin/k3s kubectl wait --for=condition=Ready node --all --timeout=300s

if ! /usr/local/bin/k3s kubectl get namespace flux-system >/dev/null 2>&1; then
  /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/flux-install.yaml
fi

if ! /usr/local/bin/k3s kubectl -n default get secret setup-wizard-token >/dev/null 2>&1; then
  token="$(openssl rand -hex 32)"
  /usr/local/bin/k3s kubectl -n default create secret generic setup-wizard-token \
    --from-literal="SETUP_TOKEN=${token}"
else
  token="$(/usr/local/bin/k3s kubectl -n default get secret setup-wizard-token \
    -o jsonpath='{.data.SETUP_TOKEN}' | base64 -d)"
fi

umask 077
printf 'http://127.0.0.1:30090/setup?token=%s\n' "${token}" > /var/lib/aerial/setup-wizard-url.txt
chmod 0600 /var/lib/aerial/setup-wizard-url.txt

/usr/local/bin/k3s kubectl apply -f /opt/aerial/bootstrap/setup-wizard.yaml
EOF
  chmod 0755 /usr/local/bin/aerial-first-boot.sh

  cat <<'EOF' > /etc/systemd/system/aerial-first-boot.service
[Unit]
Description=Aerial local VM first-boot Flux and Setup Wizard bootstrap
After=k3s.service
Wants=k3s.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/bin/aerial-first-boot.sh

[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 /etc/systemd/system/aerial-first-boot.service
  systemctl enable aerial-first-boot.service

  passwd -l ubuntu >/dev/null 2>&1 || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Local VM image provisioning complete."
}
provision_local_image "$@"
