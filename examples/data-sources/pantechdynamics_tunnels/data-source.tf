data "pantechdynamics_tunnels" "all" {}

# Tunnels with no client connected.
output "offline_tunnels" {
  value = [for t in data.pantechdynamics_tunnels.all.tunnels : t.url if t.status == "offline"]
}
