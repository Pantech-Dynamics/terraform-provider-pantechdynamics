# Serve a tunnel at your own host name. The name is served once both DNS
# records below are found (Pantech checks every 5 minutes for up to 72 hours)
# and an issued certificate covering it is attached.
resource "pantechdynamics_tunnel" "app" {
  name = "my-app"
}

resource "pantechdynamics_dns_zone" "example" {
  name = "example.com"
}

resource "pantechdynamics_certificate" "app" {
  names = ["app.example.com"]
}

resource "pantechdynamics_tunnel_domain" "app" {
  tunnel_id      = pantechdynamics_tunnel.app.id
  hostname       = "app.example.com"
  certificate_id = pantechdynamics_certificate.app.id
}

# With the zone on Pantech DNS, publish both records from the domain itself.
# Elsewhere, create them at your DNS host; the CNAME must be DNS only (not
# proxied by a CDN).
resource "pantechdynamics_dns_record" "tunnel" {
  for_each = { for r in pantechdynamics_tunnel_domain.app.records : r.type => r }

  zone_id = pantechdynamics_dns_zone.example.id
  name    = trimsuffix(each.value.name, ".example.com")
  type    = each.value.type
  ttl     = 300
  values  = [each.value.value]
}

output "serving" {
  value = pantechdynamics_tunnel_domain.app.serving
}
