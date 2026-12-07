data "pantechdynamics_goals" "all" {}

# Warn while a goal is paused because its creator lost a permission it needs.
check "no_goal_lost_its_permission" {
  assert {
    condition     = alltrue([for g in data.pantechdynamics_goals.all.goals : g.paused_reason != "creator_lacks_permission"])
    error_message = "A goal is paused because its creator may no longer make one of its changes."
  }
}

output "goal_names" {
  value = [for g in data.pantechdynamics_goals.all.goals : g.name]
}
