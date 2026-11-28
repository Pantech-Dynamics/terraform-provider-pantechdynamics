# Grant another organization read-only access to the reports/ prefix in a
# bucket until a set expiry date.
resource "pantechdynamics_bucket_share" "partner_reports" {
  bucket_id               = pantechdynamics_bucket.uploads.id
  grantee_organization_id = "org_06ggf6abcdefghjkmnpqrstvw"
  permissions             = "read_only"
  prefixes                = ["reports/"]
  expires_at              = "2027-06-01T00:00:00Z"
}
