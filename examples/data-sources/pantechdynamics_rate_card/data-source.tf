data "pantechdynamics_rate_card" "ngn" {
  currency = "NGN"
}

# The monthly price of each plan with its own public address, in naira.
output "plan_prices_ngn" {
  value = {
    for p in data.pantechdynamics_rate_card.ngn.plans :
    p.slug => p.prices[0].server_monthly_minor / 100 if length(p.prices) > 0
  }
}
