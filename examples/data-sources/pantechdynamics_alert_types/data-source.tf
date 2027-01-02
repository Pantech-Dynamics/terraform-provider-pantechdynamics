# Every alert type with its parameters, defaults and ranges.
data "pantechdynamics_alert_types" "all" {}

# The defaults of vm_burst, such as { count = 5, window_minutes = 10 }.
output "vm_burst_defaults" {
  value = {
    for p in one([for t in data.pantechdynamics_alert_types.all.alert_types : t if t.type == "vm_burst"]).parameters : p.name => p.default
  }
}
