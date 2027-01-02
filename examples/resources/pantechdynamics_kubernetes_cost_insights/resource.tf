# Cost collection is on for every cluster until you turn it off. This stops
# it and removes the cluster's read-only cost add-on.
resource "pantechdynamics_kubernetes_cost_insights" "prod" {
  cluster_id = pantechdynamics_kubernetes_cluster.prod.id
  enabled    = false
}
