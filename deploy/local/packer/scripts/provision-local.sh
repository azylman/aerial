#!/usr/bin/env bash
set -euo pipefail

# Install idempotent local first-boot bootstrap unit for Flux and Setup Wizard.
provision_local_image() {
  install -d -m 0755 /var/lib/aerial
  cat <<'EOF' > /usr/local/bin/aerial-first-boot.sh
#!/usr/bin/env bash
set -euo pipefail
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
node_registered=0
for _ in $(seq 1 90); do
  /usr/local/bin/k3s kubectl get nodes --no-headers 2>/dev/null | grep -q . && { node_registered=1; break; }
  sleep 2
done
[ "$node_registered" -eq 1 ] || { echo "aerial-first-boot: timed out waiting for k3s node registration" >&2; exit 1; }
/usr/local/bin/k3s kubectl wait --for=condition=Ready node --all --timeout=300s
if ! /usr/local/bin/k3s kubectl get namespace flux-system >/dev/null 2>&1; then
  /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/flux-install.yaml
fi
umask 077
printf 'http://127.0.0.1:30090/setup\n' > /var/lib/aerial/setup-wizard-url.txt
chmod 0600 /var/lib/aerial/setup-wizard-url.txt
/usr/local/bin/k3s kubectl create configmap setup-wizard-env -n default --from-literal=GATEWAY_PORT=30080 --dry-run=client -o yaml | /usr/local/bin/k3s kubectl apply -f -
if ! /usr/local/bin/k3s kubectl get deployment setup-wizard -n default >/dev/null 2>&1; then
  /usr/local/bin/k3s kubectl apply -f /opt/aerial/bootstrap/setup-wizard.yaml
fi
if [[ -f /opt/aerial/bootstrap/preboot-flux.yaml && ! -e /run/aerial-skip-preboot-infra ]]; then
  /usr/local/bin/k3s kubectl wait --for=condition=Established crd/gitrepositories.source.toolkit.fluxcd.io crd/kustomizations.kustomize.toolkit.fluxcd.io --timeout=120s
  /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/preboot-flux.yaml
fi
EOF
  chmod 0755 /usr/local/bin/aerial-first-boot.sh
  cat <<'EOF' > /etc/systemd/system/aerial-first-boot.service
[Unit]
Description=Aerial local VM first-boot Flux and Setup Wizard bootstrap
After=k3s.service
Wants=k3s.service
[Service]
Type=simple
RemainAfterExit=yes
ExecStart=/usr/local/bin/aerial-first-boot.sh
[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 /etc/systemd/system/aerial-first-boot.service
  systemctl enable aerial-first-boot.service
  printf '[boot]\nsystemd=true\n' > /etc/wsl.conf
  chmod 0644 /etc/wsl.conf
  for svc in cloud-init-local.service cloud-init.service cloud-config.service cloud-final.service systemd-remount-fs.service; do
    install -d -m 0755 "/etc/systemd/system/${svc}.d"
    printf '[Unit]\nConditionVirtualization=!wsl\n' > "/etc/systemd/system/${svc}.d/no-wsl.conf"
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
  cat <<'EOF' > /etc/systemd/system/aerial-gateway-proxy.service
[Unit]
Description=Aerial local gateway proxy for WSL2
ConditionVirtualization=wsl
Requires=aerial-gateway-proxy.socket
After=aerial-gateway-proxy.socket network-online.target
[Service]
ExecStart=/usr/lib/systemd/systemd-socket-proxyd 127.0.0.1:80
EOF
  chmod 0644 /etc/systemd/system/aerial-gateway-proxy.socket /etc/systemd/system/aerial-gateway-proxy.service
  systemctl enable aerial-gateway-proxy.socket
  cat <<'EOF' > /etc/systemd/system/aerial-setup-wizard-proxy.socket
[Unit]
Description=Aerial setup wizard socket listener for WSL2
ConditionVirtualization=wsl
[Socket]
ListenStream=0.0.0.0:30090
Accept=yes
[Install]
WantedBy=sockets.target
EOF
  cat <<'EOF' > /etc/systemd/system/aerial-setup-wizard-proxy@.service
[Unit]
Description=Aerial setup wizard dummy socket handler for WSL2
ConditionVirtualization=wsl
StartLimitIntervalSec=0
[Service]
ExecStart=/bin/true
EOF
  chmod 0644 /etc/systemd/system/aerial-setup-wizard-proxy.socket /etc/systemd/system/aerial-setup-wizard-proxy@.service
  systemctl enable aerial-setup-wizard-proxy.socket
  passwd -l ubuntu >/dev/null 2>&1 || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Local VM image provisioning complete."
}
provision_local_image "$@"
