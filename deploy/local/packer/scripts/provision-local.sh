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

umask 077
printf 'http://127.0.0.1:30090/setup\n' > /var/lib/aerial/setup-wizard-url.txt
chmod 0600 /var/lib/aerial/setup-wizard-url.txt

if ! /usr/local/bin/k3s kubectl get deployment setup-wizard -n default >/dev/null 2>&1; then
  /usr/local/bin/k3s kubectl apply -f /opt/aerial/bootstrap/setup-wizard.yaml
fi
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

  cat <<'EOF' > /etc/wsl.conf
[boot]
systemd=true
EOF
  chmod 0644 /etc/wsl.conf

  for svc in cloud-init-local.service cloud-init.service cloud-config.service cloud-final.service systemd-remount-fs.service; do
    install -d -m 0755 "/etc/systemd/system/${svc}.d"
    cat <<'EOF' > "/etc/systemd/system/${svc}.d/no-wsl.conf"
[Unit]
ConditionVirtualization=!wsl
EOF
    chmod 0644 "/etc/systemd/system/${svc}.d/no-wsl.conf"
  done

  cat <<'EOF' > /etc/systemd/system/aerial-gateway-proxy.socket
[Unit]
Description=Aerial local gateway socket proxy for WSL2
ConditionVirtualization=wsl

[Socket]
ListenStream=30080

[Install]
WantedBy=sockets.target
EOF
  chmod 0644 /etc/systemd/system/aerial-gateway-proxy.socket

  cat <<'EOF' > /etc/systemd/system/aerial-gateway-proxy.service
[Unit]
Description=Aerial local gateway proxy for WSL2
ConditionVirtualization=wsl
Requires=aerial-gateway-proxy.socket
After=aerial-gateway-proxy.socket network-online.target

[Service]
ExecStart=/usr/lib/systemd/systemd-socket-proxyd 127.0.0.1:80
EOF
  chmod 0644 /etc/systemd/system/aerial-gateway-proxy.service
  systemctl enable aerial-gateway-proxy.socket

  passwd -l ubuntu >/dev/null 2>&1 || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Local VM image provisioning complete."
}
provision_local_image "$@"
