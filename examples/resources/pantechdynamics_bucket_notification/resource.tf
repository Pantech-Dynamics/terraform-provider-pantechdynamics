# Deliver a webhook whenever a JPEG file is uploaded under uploads/.
resource "pantechdynamics_bucket_notification" "image_uploads" {
  bucket_id   = pantechdynamics_bucket.uploads.id
  name        = "image-uploads"
  events      = ["object.created"]
  prefix      = "uploads/"
  suffix      = ".jpg"
  target_type = "webhook"
  target_id   = pantechdynamics_webhook.events.id
  enabled     = true
}
