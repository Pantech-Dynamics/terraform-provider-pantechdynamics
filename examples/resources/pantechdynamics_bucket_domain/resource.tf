# Serve a static single-page application from a bucket on a custom hostname
# with a Certificate Manager TLS certificate.
resource "pantechdynamics_bucket_domain" "site" {
  bucket_id         = pantechdynamics_bucket.uploads.id
  hostname          = "app.example.com"
  certificate_id    = pantechdynamics_certificate.app.id
  index_document    = "index.html"
  error_document    = "404.html"
  spa_mode          = true
  cache_ttl_seconds = 3600
}
