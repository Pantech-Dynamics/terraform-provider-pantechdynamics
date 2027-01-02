# The last 30 days, by namespace.
data "pantechdynamics_kubernetes_cluster_costs" "last_30_days" {
  cluster_id = pantechdynamics_kubernetes_cluster.prod.id
}

# December, by workload.
data "pantechdynamics_kubernetes_cluster_costs" "december" {
  cluster_id = pantechdynamics_kubernetes_cluster.prod.id
  from       = "2026-12-01"
  to         = "2027-01-01"
  group_by   = "workload"
}

# Amounts are in minor units (kobo, cents), excluding VAT, and null when the
# nodes cannot be priced right now.
output "idle_minor" {
  value = data.pantechdynamics_kubernetes_cluster_costs.last_30_days.idle_minor
}

output "projected_month_minor" {
  value = try(data.pantechdynamics_kubernetes_cluster_costs.last_30_days.forecast.projected_month_minor, null)
}
