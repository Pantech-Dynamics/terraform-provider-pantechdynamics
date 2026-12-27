# Recommended: a one-time login code, typed on the machine within 15 minutes.
# The long-lived secret is then made on the machine and never enters
# Terraform state.
resource "pantechdynamics_tunnel_credential" "laptop" {
  name       = "dev-laptop"
  enrollment = true
}

# For automation (a CI runner, a container): a long-lived secret, shown once
# and kept in Terraform state. Treat the state as a secret and hand the value
# to the machine through your secret store. Destroying the resource revokes it.
resource "pantechdynamics_tunnel_credential" "ci" {
  name = "ci-runner"
}

output "ci_tunnel_secret" {
  value     = pantechdynamics_tunnel_credential.ci.secret
  sensitive = true
}
