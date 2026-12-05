variable "project_id" {
  description = "Dedicated GCP project for Prova."
  type        = string
}

variable "region" {
  description = "Region for the VM, Artifact Registry, releases bucket and Cloud Build."
  type        = string
  default     = "europe-west1"
}

variable "zone" {
  description = "Zone for the VM and its data disk."
  type        = string
  default     = "europe-west1-b"
}

variable "name" {
  description = "Prefix for resource names."
  type        = string
  default     = "prova"
}

variable "machine_type" {
  description = "VM size. e2-medium (2 vCPU shared, 4 GB) runs Postgres and the Prova services."
  type        = string
  default     = "e2-medium"
}

variable "data_disk_size_gb" {
  description = "Persistent disk for Postgres and Caddy data (evidence goes to the GCS bucket)."
  type        = number
  default     = 20
}

variable "data_disk_snapshot_days" {
  description = "Daily snapshots of the data disk are kept this many days (0 disables snapshots)."
  type        = number
  default     = 7
}

variable "address_name" {
  description = "Name of the static external IP. Empty = var.name. Set it to adopt an address reserved earlier (then terraform import it)."
  type        = string
  default     = ""
}

variable "address_description" {
  description = "Description of the static IP. Match the existing one when adopting an address (a change replaces it)."
  type        = string
  default     = ""
}

variable "evidence_retention_days" {
  description = "Evidence objects older than this are deleted from the bucket (0 keeps them forever)."
  type        = number
  default     = 0
}

variable "domain" {
  description = "Public DNS name for Prova (an A record pointing at the static IP). Empty = <ip>.sslip.io."
  type        = string
  default     = ""
}

variable "ssh_source_ranges" {
  description = "Who may reach port 22. Default: Identity-Aware Proxy only (gcloud compute ssh --tunnel-through-iap)."
  type        = list(string)
  default     = ["35.235.240.0/20"]
}
