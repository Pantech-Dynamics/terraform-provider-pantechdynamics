data "pantechdynamics_resource_map" "all" {}

locals {
  # What each kind has cost this month so far, in minor units (kobo or cents).
  cost_by_kind = {
    for kind in distinct([for n in data.pantechdynamics_resource_map.all.nodes : n.kind]) :
    kind => sum(concat([0], [
      for n in data.pantechdynamics_resource_map.all.nodes : n.monthly_cost.amount_minor
      if n.kind == kind && n.monthly_cost != null
    ]))
  }
}

output "cost_by_kind_minor" {
  value = local.cost_by_kind
}

# Volumes not attached to any instance.
output "unattached_volumes" {
  value = [
    for n in data.pantechdynamics_resource_map.all.nodes : n.name
    if n.kind == "volume" && !contains([for e in data.pantechdynamics_resource_map.all.edges : e.from if e.kind == "attached_to"], n.id)
  ]
}

# Warn when part of the map could not be read in time.
check "map_is_complete" {
  assert {
    condition     = length(data.pantechdynamics_resource_map.all.partial) == 0
    error_message = "Not read in time: ${join(", ", data.pantechdynamics_resource_map.all.partial)}."
  }
}
