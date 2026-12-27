#!/usr/bin/env bash
set -euo pipefail

# Install idempotent local first-boot bootstrap and data disk mount units.
provision_local_image() {
  install -d -m 0755 /var/lib/aerial
  install -m 0755 /dev/stdin /usr/local/bin/aerial-first-boot.sh <<'EOF'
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
/usr/local/bin/k3s kubectl get configmap setup-wizard-env -n default >/dev/null 2>&1 || /usr/local/bin/k3s kubectl create configmap setup-wizard-env -n default --from-literal=GATEWAY_PORT=30080
[[ -n "$(/usr/local/bin/k3s kubectl get configmap setup-wizard-env -n default -o jsonpath='{.data.GATEWAY_PORT}' 2>/dev/null || true)" ]] || /usr/local/bin/k3s kubectl patch configmap setup-wizard-env -n default --type=merge -p '{"data":{"GATEWAY_PORT":"30080"}}'
if ! /usr/local/bin/k3s kubectl get deployment setup-wizard -n default >/dev/null 2>&1; then
  /usr/local/bin/k3s kubectl apply -f /opt/aerial/bootstrap/setup-wizard.yaml
fi
if [[ -f /opt/aerial/bootstrap/preboot-flux.yaml && ! -e /run/aerial-skip-preboot-infra ]]; then
  /usr/local/bin/k3s kubectl wait --for=condition=Established crd/gitrepositories.source.toolkit.fluxcd.io crd/kustomizations.kustomize.toolkit.fluxcd.io --timeout=120s
  /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/preboot-flux.yaml
fi
EOF
  install -m 0644 /dev/stdin /etc/systemd/system/aerial-first-boot.service <<'EOF'
[Unit]
Description=Aerial local VM first-boot Flux and Setup Wizard bootstrap
After=k3s.service
Wants=k3s.service
[Service]
Type=simple
RemainAfterExit=yes
ExecStart=/usr/local/bin/aerial-first-boot.sh
[Install]
WantedBy=k3s.service
EOF
  install -m 0755 /dev/stdin /usr/local/bin/aerial-mount-data.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
DATA_MNT="/mnt/lima-aerial-data"
if ! mountpoint -q "$DATA_MNT"; then
  if blkid -L lima-aerial-data >/dev/null 2>&1 || compgen -G "/dev/disk/by-id/virtio-lima-aerial-data*" >/dev/null; then
    echo "aerial-mount-data: Lima data disk is attached but $DATA_MNT is not mounted" >&2; exit 1
  fi
  exit 0
fi
mkdir -p "$DATA_MNT/aerial" "$DATA_MNT/k3s-server" "$DATA_MNT/k3s-storage" "$DATA_MNT/k3s-node"
install -d -m 0755 -o 1000 -g 1000 "$DATA_MNT/aerial/brain-data" "$DATA_MNT/aerial/ci-cache" "$DATA_MNT/aerial/codex-auth"
[[ -e "$DATA_MNT/.migrated-v1" || -e "$DATA_MNT/.initialized-v1" ]] || touch "$DATA_MNT/.initialized-v1"
bind_dir() { mkdir -p "$2"; mountpoint -q "$2" || mount --bind "$1" "$2"; }
bind_dir "$DATA_MNT/aerial" /var/lib/aerial
bind_dir "$DATA_MNT/k3s-server" /var/lib/rancher/k3s/server
bind_dir "$DATA_MNT/k3s-storage" /var/lib/rancher/k3s/storage
bind_dir "$DATA_MNT/k3s-node" /etc/rancher/node
EOF
  printf '[Unit]\nDescription=Aerial persistent data disk bind mount\nConditionVirtualization=!wsl\nAfter=cloud-final.service\nWants=cloud-final.service\nBefore=k3s.service\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/usr/local/bin/aerial-mount-data.sh\n[Install]\nRequiredBy=k3s.service\n' > /etc/systemd/system/aerial-data-mount.service
  install -m 0755 /tmp/aerial-prune-cache.sh /usr/local/bin/aerial-prune-cache.sh
  rm -f /tmp/aerial-prune-cache.sh
  printf '[Unit]\nDescription=Aerial local VM cache pruner\nConditionPathExists=/var/lib/aerial/ci-cache\n[Service]\nType=oneshot\nExecStart=/usr/local/bin/aerial-prune-cache.sh\n' > /etc/systemd/system/aerial-prune-cache.service
  printf '[Unit]\nDescription=Hourly Aerial local VM cache pruning\n[Timer]\nOnBootSec=10m\nOnUnitActiveSec=1h\nPersistent=true\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/aerial-prune-cache.timer
  printf '[boot]\nsystemd=true\n' > /etc/wsl.conf
  chmod 0644 /etc/wsl.conf
  for svc in cloud-init-local.service cloud-init.service cloud-config.service cloud-final.service systemd-remount-fs.service; do
    install -d -m 0755 "/etc/systemd/system/${svc}.d"
    printf '[Unit]\nConditionVirtualization=!wsl\n' > "/etc/systemd/system/${svc}.d/no-wsl.conf"
    chmod 0644 "/etc/systemd/system/${svc}.d/no-wsl.conf"
  done
  printf '[Unit]\nDescription=Aerial local gateway socket proxy for WSL2\nConditionVirtualization=wsl\n[Socket]\nListenStream=30080\n[Install]\nWantedBy=sockets.target\n' > /etc/systemd/system/aerial-gateway-proxy.socket
  printf '[Unit]\nDescription=Aerial local gateway proxy for WSL2\nConditionVirtualization=wsl\nRequires=aerial-gateway-proxy.socket\nAfter=aerial-gateway-proxy.socket network-online.target\n[Service]\nExecStart=/usr/lib/systemd/systemd-socket-proxyd 127.0.0.1:80\n' > /etc/systemd/system/aerial-gateway-proxy.service
  printf '[Unit]\nDescription=Aerial setup wizard socket listener for WSL2\nConditionVirtualization=wsl\n[Socket]\nListenStream=0.0.0.0:30090\nAccept=yes\n[Install]\nWantedBy=sockets.target\n' > /etc/systemd/system/aerial-setup-wizard-proxy.socket
  printf '[Unit]\nDescription=Aerial setup wizard dummy socket handler for WSL2\nConditionVirtualization=wsl\nStartLimitIntervalSec=0\n[Service]\nExecStart=/bin/true\n' > /etc/systemd/system/aerial-setup-wizard-proxy@.service
  printf '[Unit]\nDescription=Start k3s after multi-user.target\nAfter=multi-user.target\nWants=k3s.service\n[Service]\nType=oneshot\nExecStart=/bin/true\n' > /etc/systemd/system/aerial-k3s-start.service
  printf '[Unit]\nDescription=Trigger k3s startup after multi-user.target\n[Timer]\nOnActiveSec=0\nAccuracySec=1s\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/aerial-k3s-start.timer
  chmod 0644 /etc/systemd/system/aerial-data-mount.service /etc/systemd/system/aerial-prune-cache.service /etc/systemd/system/aerial-prune-cache.timer /etc/systemd/system/aerial-gateway-proxy.socket /etc/systemd/system/aerial-gateway-proxy.service /etc/systemd/system/aerial-setup-wizard-proxy.socket /etc/systemd/system/aerial-setup-wizard-proxy@.service /etc/systemd/system/aerial-k3s-start.service /etc/systemd/system/aerial-k3s-start.timer
  systemctl disable k3s.service
  systemctl enable aerial-first-boot.service aerial-data-mount.service aerial-k3s-start.timer aerial-prune-cache.timer aerial-gateway-proxy.socket aerial-setup-wizard-proxy.socket
  passwd -l ubuntu >/dev/null 2>&1 || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Local VM image provisioning complete."
}
provision_local_image "$@"
