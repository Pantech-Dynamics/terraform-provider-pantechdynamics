variable "stripe_secret_key" {
  type      = string
  sensitive = true
}

# Every function of the organization gets STRIPE_SECRET_KEY as an environment
# variable within about a minute, without a deploy.
resource "pantechdynamics_function_secret" "stripe" {
  name  = "STRIPE_SECRET_KEY"
  value = var.stripe_secret_key
}
