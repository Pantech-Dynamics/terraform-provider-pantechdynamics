data "pantechdynamics_apps" "cms" {
  category = "cms"
}

# Each app's slug with the smallest plan it runs on.
output "apps" {
  value = { for a in data.pantechdynamics_apps.cms.apps : a.slug => a.min_plan_slug }
}
