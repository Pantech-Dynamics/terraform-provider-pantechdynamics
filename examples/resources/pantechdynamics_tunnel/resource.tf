# Publish a web service running on your own machine at a public HTTPS address,
# without opening a port or needing a public IP.
#
# After apply, on the machine:
#   pantech-tunnel login --code <enrollment_code>   (once, within 15 minutes)
#   pantech-tunnel http 3000 --name my-app           (the run_command, with your port)
resource "pantechdynamics_tunnel" "app" {
  name        = "my-app"
  description = "Preview API on the build server"
}

resource "pantechdynamics_tunnel_credential" "build_server" {
  name       = "build-server"
  enrollment = true # a one-time code; the long-lived secret never leaves the machine
}

output "tunnel_url" {
  value = pantechdynamics_tunnel.app.url
}

output "run_command" {
  value = pantechdynamics_tunnel.app.run_command
}

output "enrollment_code" {
  value     = pantechdynamics_tunnel_credential.build_server.enrollment_code
  sensitive = true # terraform output -raw enrollment_code
}
