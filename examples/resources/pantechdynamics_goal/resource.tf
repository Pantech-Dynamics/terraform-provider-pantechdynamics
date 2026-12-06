# Stop the dev instances at 7pm on weekdays and start them again at 7am.
# Pantech proposes each stop and start; with allow_low_risk they run by
# themselves, as the goal's creator.
resource "pantechdynamics_goal" "dev_nights" {
  name = "Dev VMs at night"
  kind = "stop_on_schedule"
  template = {
    instances = { tag_key = "env", tag_value = "dev" }
    schedule = {
      stop_at  = "19:00"
      start_at = "07:00"
      days     = ["mon", "tue", "wed", "thu", "fri"]
    }
  }
  approval_mode = "allow_low_risk"
}

# Right-size two instances. A resize is proposed for a person to approve; a
# smaller plan is only ever advice.
resource "pantechdynamics_goal" "rightsize_web" {
  name = "Right-size web"
  kind = "rightsize"
  template = {
    instances = { instance_ids = [pantechdynamics_instance.web.id, pantechdynamics_instance.api.id] }
  }
}

# Propose deleting volumes unattached for 14 days and snapshots older than
# 30 days. A delete always needs a person, whatever the approval mode.
resource "pantechdynamics_goal" "old_storage" {
  name     = "Old storage"
  kind     = "cleanup_storage"
  template = { volumes = true, snapshots = true }
  status   = "paused"
}
