resource "pantechdynamics_function_schedule" "weekday_report" {
  function_id = pantechdynamics_function.api.id
  expression  = "0 6 * * 1-5"
  time_zone   = "Africa/Lagos"
  description = "Weekday report"
  input       = jsonencode({ report = "daily" })
}
