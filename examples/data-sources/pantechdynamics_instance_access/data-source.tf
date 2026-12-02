# Read who connected to an instance's SSH and RDP ports over the last seven
# days, the most frequent source first.
data "pantechdynamics_instance_access" "web" {
  instance_id = pantechdynamics_instance.web.id
}

# Sources other than the office address, for a report or a check.
locals {
  office_ip = "203.0.113.10"
  unexpected_sources = [
    for s in data.pantechdynamics_instance_access.web.sources : s
    if s.ip != local.office_ip
  ]
}

output "unexpected_ssh_and_rdp_sources" {
  value = [for s in local.unexpected_sources : "${s.ip} -> ${s.service} (${s.count} connections, last ${s.last_seen})"]
}
