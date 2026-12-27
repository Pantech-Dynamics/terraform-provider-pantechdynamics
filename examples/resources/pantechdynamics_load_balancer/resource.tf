# Spreads HTTP on one public address across two instances in a VPC subnet
# (kind = "vpc_native"). An appliance load balancer for a standard zone follows
# at the end.

resource "pantechdynamics_network" "main" {
  name = "main"
  cidr = "10.0.0.0/16"
}

resource "pantechdynamics_subnet" "web" {
  network_id = pantechdynamics_network.main.id
  name       = "web"
  cidr       = "10.0.1.0/24"
}

# Two targets in the subnet. Use a plan from the "vpc" placement.
resource "pantechdynamics_instance" "web" {
  count      = 2
  name       = "web-${count.index + 1}"
  plan_slug  = "individual"
  image_slug = "ubuntu-24-04"
  subnet_id  = pantechdynamics_subnet.web.id
}

# An address that carries load balancers, one per public port. It is billed as
# a public IP; the load balancer itself has no fee.
resource "pantechdynamics_public_ip" "lb" {
  network_id = pantechdynamics_network.main.id
  purpose    = "load_balancer"
}

# A load balancer opens nothing on its own: the subnet's firewall must allow the
# private port the targets listen on.
resource "pantechdynamics_firewall_rule" "http" {
  subnet_id  = pantechdynamics_subnet.web.id
  number     = 100
  protocol   = "tcp"
  port_start = 8080
  cidr       = "0.0.0.0/0"
}

resource "pantechdynamics_load_balancer" "web" {
  name         = "web"
  public_ip_id = pantechdynamics_public_ip.lb.id
  subnet_id    = pantechdynamics_subnet.web.id
  public_port  = 80
  private_port = 8080        # defaults to public_port
  algorithm    = "leastconn" # roundrobin (default), leastconn or source

  # Targets change in place. The set is the whole list.
  instance_ids = pantechdynamics_instance.web[*].id

  # Only these sources may connect. Omit for any source. Changing it, the
  # ports, the public IP or the subnet replaces the load balancer.
  # cidr_list = ["203.0.113.0/24"]
}

output "web_url" {
  value = "http://${pantechdynamics_load_balancer.web.public_ip_address}"
}

# In a standard zone there is no VPC router: an appliance load balancer is a
# managed load balancer VM with its own public address, billed as that VM. It
# takes zone_id and no public IP or subnet. The targets' security groups must
# allow private_port.
resource "pantechdynamics_instance" "app" {
  count      = 2
  name       = "app-${count.index + 1}"
  plan_slug  = "individual"
  image_slug = "ubuntu-24-04"
  region     = "af-abj"
}

resource "pantechdynamics_load_balancer" "app" {
  name         = "app"
  kind         = "appliance" # inferred from zone_id when left out
  zone_id      = "af-abj-1"
  public_port  = 80
  instance_ids = pantechdynamics_instance.app[*].id
}

output "app_url" {
  value = "http://${pantechdynamics_load_balancer.app.public_ip_address}"
}

# HTTPS on an appliance load balancer: TLS ends on the load balancer with a
# Certificate Manager certificate, renewed by itself, and the targets get
# plain HTTP on port 80 with X-Forwarded-* headers. Port 80 on the same
# address redirects to HTTPS. While the load balancer uses it, the
# certificate cannot be deleted.
resource "pantechdynamics_certificate" "shop" {
  names = ["shop.example.com"]
}

resource "pantechdynamics_load_balancer" "shop" {
  name           = "shop"
  zone_id        = "af-abj-1"
  protocol       = "https"
  public_port    = 443
  certificate_id = pantechdynamics_certificate.shop.id
  tls_policy     = "tls13" # "modern" (the default) also allows TLS 1.2
  redirect_http  = true
  instance_ids   = pantechdynamics_instance.app[*].id
}

output "shop_url" {
  value = "https://shop.example.com" # point shop.example.com at the address below
}

output "shop_address" {
  value = pantechdynamics_load_balancer.shop.public_ip_address
}

# Protect an HTTPS site with the web application firewall, rate limits and IP
# rules. The WAF needs a load balancer built for it, so add the waf block when
# you create the load balancer: turning it on later is refused at plan time.
# Start in "detect" mode, read the WAF events in the console, add exclusions for
# false positives, then switch to "block". The WAF (and country rules) is billed
# per hour while it is on; rate limits, IP lists and trusted proxies are free.
resource "pantechdynamics_load_balancer" "protected" {
  name           = "shop-protected"
  zone_id        = "af-abj-1"
  protocol       = "https"
  public_port    = 443
  certificate_id = pantechdynamics_certificate.shop.id
  instance_ids   = pantechdynamics_instance.app[*].id

  waf {
    mode     = "detect" # then "block"
    paranoia = 1

    # A false positive on the CMS editor: switch two rules off there only.
    exclusion {
      path_prefix = "/wp-admin/"
      rule_ids    = [942190, 941100]
    }
  }

  # At most 10 logins a minute from one address.
  rate_limit {
    path_prefix    = "/login"
    requests       = 10
    window_seconds = 60
  }

  ip_allow = ["203.0.113.0/24"]   # your office: never rate limited
  ip_deny  = ["198.51.100.23/32"] # always refused

  geo {
    block_countries = ["KP"]
  }
}

# Behind Cloudflare: read the visitor's address from CF-Connecting-IP, and let
# only Cloudflare connect at all.
resource "pantechdynamics_load_balancer" "behind_cloudflare" {
  name           = "shop-cf"
  zone_id        = "af-abj-1"
  protocol       = "https"
  public_port    = 443
  certificate_id = pantechdynamics_certificate.shop.id
  instance_ids   = pantechdynamics_instance.app[*].id

  trusted_proxies {
    preset = "cloudflare"
  }
  cidr_presets = ["cloudflare"]

  rate_limit {
    requests       = 300
    window_seconds = 60
  }
}

output "waf_state" {
  value = pantechdynamics_load_balancer.protected.waf_status.state
}
