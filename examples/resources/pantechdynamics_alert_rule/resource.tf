# Monitoring and alerts are part of Pantech Pro. Each type is one rule per
# organization.

# Many servers created in a short time, for example by a leaked API key.
# Parameters left out keep their defaults (window_minutes = 10).
resource "pantechdynamics_alert_rule" "server_burst" {
  type = "vm_burst"

  parameters = {
    count = 10
  }
}

# Spend above a daily budget (in minor units: 5,000,000 kobo is 50,000
# naira), told to two members by email and in the inbox, and to your
# webhooks, at most once every 6 hours.
resource "pantechdynamics_alert_rule" "spend" {
  type             = "spend_spike"
  cooldown_minutes = 360

  parameters = {
    multiplier_percent = 0
    daily_budget_minor = 5000000
  }

  channels = {
    email            = true
    inbox            = true
    webhook          = true
    email_recipients = ["usr_06gk3x9tq7m2v8r4y1c5d0zp8w", "usr_06gk3x9tq7m2v8r4y1c5d0zp8x"]
  }
}

# SSH or RDP opened to the whole internet. This type has no parameters.
resource "pantechdynamics_alert_rule" "risky_network" {
  type = "risky_network"
}
