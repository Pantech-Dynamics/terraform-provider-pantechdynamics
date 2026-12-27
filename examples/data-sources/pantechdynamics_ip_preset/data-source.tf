# Allow Cloudflare's ranges somewhere the presets cannot be used, such as a
# database's access rules. Where a preset can be used (cidr_presets and
# trusted_proxies on a load balancer, source_preset on a security group rule),
# prefer it: the platform keeps it current.
data "pantechdynamics_ip_preset" "cloudflare" {
  name = "cloudflare"
}

output "cloudflare_ipv4" {
  value = [for c in data.pantechdynamics_ip_preset.cloudflare.cidrs : c if !strcontains(c, ":")]
}
