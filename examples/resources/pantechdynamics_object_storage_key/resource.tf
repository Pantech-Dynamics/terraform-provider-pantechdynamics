# An access key for the application, limited to one bucket and one prefix, with
# an expiry date. Its secret is shown only when the key is created, so it is
# kept in Terraform state: treat the state as a secret. Keys cannot change:
# changing any argument issues a new key.
resource "pantechdynamics_object_storage_key" "app" {
  name        = "app-uploads"
  permissions = "write_only"
  buckets     = [pantechdynamics_bucket.uploads.name]
  prefixes    = ["incoming/"]
  expires_at  = "2027-01-01T00:00:00Z"
}

# A read-only key for every bucket in the organization.
resource "pantechdynamics_object_storage_key" "reader" {
  name        = "backup-reader"
  permissions = "read_only"
}

# Credentials to configure S3-compatible clients targeting endpoint.
output "app_access_key_id" {
  value = pantechdynamics_object_storage_key.app.access_key_id
}

output "app_secret_access_key" {
  value     = pantechdynamics_object_storage_key.app.secret_access_key
  sensitive = true
}
