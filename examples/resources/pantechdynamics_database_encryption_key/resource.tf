resource "pantechdynamics_database_encryption_key" "payroll" {
  name = "payroll"

  lifecycle {
    prevent_destroy = true
  }
}

resource "pantechdynamics_database" "payroll" {
  name                = "payroll"
  engine              = "postgresql"
  version             = "18"
  plan_slug           = "starter"
  zone_id             = "af-abj-2"
  subnet_id           = pantechdynamics_subnet.data.id
  password_wo         = var.payroll_password
  password_wo_version = 1
  encrypted           = true
  kms_key_id          = pantechdynamics_database_encryption_key.payroll.id
}
