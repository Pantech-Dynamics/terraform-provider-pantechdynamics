resource "pantechdynamics_function_key" "ci" {
  function_id = pantechdynamics_function.api.id
  name        = "ci"
}

output "ci_key" {
  value     = pantechdynamics_function_key.ci.key
  sensitive = true
}
