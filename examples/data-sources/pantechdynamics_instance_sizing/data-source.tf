# Read what an instance costs and whether its plan is the right size.
data "pantechdynamics_instance_sizing" "web" {
  instance_id = pantechdynamics_instance.web.id
}

# Warn on every plan and apply while the instance is too small for its work.
check "web_is_big_enough" {
  assert {
    condition     = data.pantechdynamics_instance_sizing.web.verdict != "too_small"
    error_message = data.pantechdynamics_instance_sizing.web.reason
  }
}

output "web_monthly_saving_minor" {
  description = "What the suggested plan would save a month, in minor units (kobo or cents); 0 when there is nothing to save."
  value       = max(0, -try(data.pantechdynamics_instance_sizing.web.suggestion.monthly_difference.amount_minor, 0))
}

# Note an instance that has done almost nothing for a week. Nothing is ever
# stopped for you.
check "web_is_not_idle" {
  assert {
    condition     = data.pantechdynamics_instance_sizing.web.verdict != "idle"
    error_message = "web has done almost nothing for a week: stop it if it is not needed."
  }
}
