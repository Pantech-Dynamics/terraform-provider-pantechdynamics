data "pantechdynamics_disk_offerings" "all" {}

# Offerings whose volumes can be attached to instances.
output "local_offerings" {
  value = [for o in data.pantechdynamics_disk_offerings.all.disk_offerings : o.slug if o.storage_type == "local"]
}

# Offerings priced by the gigabyte, which take a size_gb.
output "customized_offerings" {
  value = [for o in data.pantechdynamics_disk_offerings.all.disk_offerings : o.slug if o.custom_size]
}

# Monthly prices in US dollars, whatever your billing currency. Prices are in
# minor units (cents); a customized offering's price is per gigabyte.
data "pantechdynamics_disk_offerings" "usd" {
  currency = "USD"
}

output "monthly_usd" {
  value = { for o in data.pantechdynamics_disk_offerings.usd.disk_offerings : o.slug => o.monthly_price_minor / 100 }
}
