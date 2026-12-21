# Applications in another VPC connect to the database at this hostname.
resource "pantechdynamics_database_private_endpoint" "apps" {
  database_id = pantechdynamics_database.orders.id
  subnet_id   = pantechdynamics_subnet.apps.id
}

output "orders_from_apps" {
  value = pantechdynamics_database_private_endpoint.apps.hostname
}
