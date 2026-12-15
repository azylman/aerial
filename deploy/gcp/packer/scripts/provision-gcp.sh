#!/usr/bin/env bash
set -euo pipefail

# Configure GCP-specific kubelet credential provider and IMDS egress block for pods.
provision_gcp_image() {
  install -d -m 0755 /var/lib/rancher/credentialprovider/bin /etc/rancher/k3s
  cat <<'EOF' > /var/lib/rancher/credentialprovider/bin/auth-provider-gcp
#!/usr/bin/env bash
set -euo pipefail
resp="$(curl -fsSL -H 'Metadata-Flavor: Google' 'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token')"
token="$(printf '%s' "${resp}" | jq -r '.access_token')"
cache_secs=$(( $(printf '%s' "${resp}" | jq -r '.expires_in // 0 | floor') - 60 ))
(( cache_secs < 0 )) && cache_secs=0; (( cache_secs > 1800 )) && cache_secs=1800
jq -n --arg token "${token}" --arg dur "${cache_secs}s" '{kind:"CredentialProviderResponse",apiVersion:"credentialprovider.kubelet.k8s.io/v1",cacheKeyType:"Registry",cacheDuration:$dur,auth:{"*.pkg.dev":{username:"oauth2accesstoken",password:$token},"*.gcr.io":{username:"oauth2accesstoken",password:$token},"gcr.io":{username:"oauth2accesstoken",password:$token}}}'
EOF
  chmod 0755 /var/lib/rancher/credentialprovider/bin/auth-provider-gcp
  cat <<'EOF' > /var/lib/rancher/credentialprovider/config.yaml
apiVersion: kubelet.config.k8s.io/v1
kind: CredentialProviderConfig
providers:
  - name: auth-provider-gcp
    args: [get-credentials]
    matchImages: ["*.pkg.dev", "*.gcr.io", "gcr.io"]
    defaultCacheDuration: "30m"
    apiVersion: credentialprovider.kubelet.k8s.io/v1
EOF
  chmod 0644 /var/lib/rancher/credentialprovider/config.yaml
  cat <<'EOF' > /etc/rancher/k3s/config.yaml
disable: [traefik, servicelb, helm-controller]
kubelet-arg:
  - "image-credential-provider-config=/var/lib/rancher/credentialprovider/config.yaml"
  - "image-credential-provider-bin-dir=/var/lib/rancher/credentialprovider/bin"
  - "housekeeping-interval=30s"
EOF
  chmod 0644 /etc/rancher/k3s/config.yaml
  cat <<'EOF' > /etc/systemd/system/aerial-block-pod-imds.service
[Unit]
Description=Block Kubernetes pod HTTP/HTTPS access to GCE instance metadata server
After=network-online.target
Before=k3s.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'iptables -t raw -C PREROUTING -i cni0 -p tcp -m multiport --dports 80,443 -d 169.254.169.254/32 -j DROP 2>/dev/null || iptables -t raw -I PREROUTING 1 -i cni0 -p tcp -m multiport --dports 80,443 -d 169.254.169.254/32 -j DROP'
[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 /etc/systemd/system/aerial-block-pod-imds.service
  systemctl enable aerial-block-pod-imds.service
  echo "[aerial-packer] GCP image provisioning complete."
}
provision_gcp_image "$@"
