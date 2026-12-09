output "vm_name" {
  description = "Name of the Aerial single-node k3s Compute Engine VM."
  value       = google_compute_instance.aerial_vm.name
}

output "vm_zone" {
  description = "Google Cloud zone of the Aerial VM."
  value       = google_compute_instance.aerial_vm.zone
}

output "backup_bucket_name" {
  description = "GCS bucket name for CloudNativePG PostgreSQL backups."
  value       = google_storage_bucket.cnpg_backups.name
}

output "service_account_email" {
  description = "Least-privilege Service Account email attached to the Aerial VM."
  value       = google_service_account.aerial_vm.email
}

output "iap_tunnel_command" {
  description = "Command to open a zero-trust IAP tunnel to the Aerial Setup Wizard (NodePort 30090 -> localhost:8080)."
  value       = "gcloud compute start-iap-tunnel ${google_compute_instance.aerial_vm.name} 30090 --local-host-port=localhost:8080 --zone=${google_compute_instance.aerial_vm.zone} --project=${var.project_id}"
}

output "setup_token_fetch_command" {
  description = "Command to fetch the one-time Setup Wizard URL and token over IAP SSH."
  value       = "gcloud compute ssh ${google_compute_instance.aerial_vm.name} --zone=${google_compute_instance.aerial_vm.zone} --project=${var.project_id} --tunnel-through-iap --command=\"sudo cat /var/lib/aerial/setup-wizard-url.txt\""
}

output "google_oauth_consent_url" {
  description = "Project-scoped Google Cloud Console URL to configure the OAuth consent screen."
  value       = "https://console.cloud.google.com/apis/credentials/consent?project=${var.project_id}"
}

output "google_oauth_credentials_url" {
  description = "Project-scoped Google Cloud Console URL to create OAuth 2.0 client credentials."
  value       = "https://console.cloud.google.com/apis/credentials?project=${var.project_id}"
}
