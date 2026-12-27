data "pantechdynamics_tunnel_summary" "this" {}

output "tunnels_left" {
  value = data.pantechdynamics_tunnel_summary.this.max_tunnels - data.pantechdynamics_tunnel_summary.this.tunnels
}

# While billing is not set up, tunnels stop at the free data and visitors see a
# warning page first.
output "billing_needed" {
  value = data.pantechdynamics_tunnel_summary.this.data_capped || data.pantechdynamics_tunnel_summary.this.interstitial
}
