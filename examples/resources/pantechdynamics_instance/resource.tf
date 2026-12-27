# Creating an instance places an order that is paid from account credit or the
# default card, so it costs money. Look up valid plan and image slugs first.
data "pantechdynamics_plans" "all" {}
data "pantechdynamics_images" "all" {}

resource "pantechdynamics_ssh_key" "admin" {
  name       = "admin"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "pantechdynamics_security_group" "web" {
  name = "web-tier"
  rules = [
    { direction = "ingress", protocol = "icmp", cidr = "0.0.0.0/0" },
    { direction = "ingress", protocol = "tcp", port_range = "22", cidr = "203.0.113.0/24" },
    { direction = "ingress", protocol = "tcp", port_range = "443", cidr = "0.0.0.0/0" },
    { direction = "egress", protocol = "all", cidr = "0.0.0.0/0" },
  ]
}

resource "pantechdynamics_instance" "web" {
  # The name becomes the hostname. Keep it unique: the API accepts a duplicate
  # name and then fails the order, so the provider refuses it up front.
  name = "web-1"

  # Changing the plan to a bigger one resizes the instance in place. It is stopped
  # and restarted, which takes several minutes, and the disk grows. A smaller plan
  # is refused: use `terraform apply -replace` for that, which destroys the disk.
  plan_slug = "individual"

  image_slug = "ubuntu-24-04"

  # Optional: true creates the encrypted version of the image, so the disk,
  # snapshots and backups are encrypted at rest with a key of its own. The
  # instance needs outbound access to Pantech's key servers at every boot.
  # Changing it replaces the instance.
  # encrypted = true

  ssh_key_id = pantechdynamics_ssh_key.admin.id

  # Changing the security group updates the instance in place. The platform only
  # accepts it on a stopped instance, so the instance is stopped, switched, and
  # started again if it should be running.
  security_group_id = pantechdynamics_security_group.web.id

  tags = {
    purpose = "web"
  }

  # "running" (the default) or "stopped". Changing it starts or stops the
  # instance in place. A stopped instance is billed for storage only.
  desired_state = "running"

  # Provisioning usually takes under a minute, deleting a few minutes.
  timeouts = {
    create = "30m"
    update = "10m"
    delete = "30m"
  }
}

output "web_address" {
  value = pantechdynamics_instance.web.private_ipv4
}

# An instance in a VPC subnet instead. It has only a private address, so attach a
# pantechdynamics_public_ip to reach it from outside, and it cannot use a security
# group: the subnet's firewall rules apply. Use a plan from the "vpc" placement.
# resource "pantechdynamics_instance" "private" {
#   name       = "private-1"
#   plan_slug  = "individual"
#   image_slug = "ubuntu-24-04"
#   ssh_key_id = pantechdynamics_ssh_key.admin.id
#   subnet_id  = pantechdynamics_subnet.web.id
# }

# A standard instance on the zone's private database network, so it reaches
# managed databases by their private address. Its security group must let in
# nothing from the private network's range (the standard placement's
# private_network_cidr in pantechdynamics_region, 10.250.0.0/20 in af-abj-1): a group
# applies to every interface, so 0.0.0.0/0 rules, ICMP ones too, are refused with
# SECURITY_GROUP_ALLOWS_PRIVATE_NETWORK, and the error names the rules to narrow.
resource "pantechdynamics_security_group" "app" {
  name = "app-tier"
  rules = [
    { direction = "ingress", protocol = "tcp", port_range = "22", cidr = "203.0.113.0/24" },
    { direction = "ingress", protocol = "tcp", port_range = "443", cidr = "198.51.100.0/24" },
    { direction = "egress", protocol = "all", cidr = "0.0.0.0/0" },
  ]
}

resource "pantechdynamics_instance" "app" {
  name              = "app-1"
  plan_slug         = "individual"
  image_slug        = "ubuntu-24-04"
  ssh_key_id        = pantechdynamics_ssh_key.admin.id
  security_group_id = pantechdynamics_security_group.app.id

  # Attached and detached in place, without a restart. Inside the guest, add the
  # new interface to netplan with dhcp4: true and
  # dhcp4-overrides { use-routes: false, use-dns: false }, then netplan apply.
  private_network = true
}

# Allow this address on a database as a /32 access rule.
output "app_private_network_ip" {
  value = pantechdynamics_instance.app.private_network_ip
}

# An encrypted instance: its disk, snapshots and backups are encrypted at rest,
# with a key of its own. Use an encrypted image's slug (encrypted = true in
# pantechdynamics_images). Encrypted VMs are enabled per organization on request,
# and for now run as standard instances in af-abj-1 only. The first start takes a
# little longer while the disk is encrypted. Data volumes are not encrypted
# automatically; see the encrypted VMs guide in the documentation. The computed
# encrypted attribute is then true.
# resource "pantechdynamics_instance" "vault" {
#   name       = "vault-1"
#   plan_slug  = "individual"
#   image_slug = "ubuntu-24-04-encrypted"
#   ssh_key_id = pantechdynamics_ssh_key.admin.id
# }

# Cloud-init user data, run once at the first boot, after Pantech's own setup
# (SSH key, hostname, agent). Keep it in its own file. It is sensitive: the API
# never returns it, but Terraform keeps it in state, so fetch real secrets at
# boot instead of writing them here. Changing it replaces the instance.
#
# cloud-init.yaml:
#   #cloud-config
#   packages: [nginx]
#   runcmd:
#     - systemctl enable --now nginx
resource "pantechdynamics_instance" "web_init" {
  name       = "web-init-1"
  plan_slug  = "individual"
  image_slug = "ubuntu-24-04"
  ssh_key_id = pantechdynamics_ssh_key.admin.id
  user_data  = file("${path.module}/cloud-init.yaml")
}

# Launch identical servers from your own custom image (pantechdynamics_image)
# with image_id instead of image_slug. The plan's disk must be at least the
# image's min_disk_gb, and the instance must be in the image's region.
resource "pantechdynamics_instance" "from_image" {
  count      = 2
  name       = "golden-${count.index + 1}"
  plan_slug  = "individual"
  image_id   = pantechdynamics_image.golden.id
  ssh_key_id = pantechdynamics_ssh_key.admin.id
}

# A one-click app, installed at the first boot on the app's own image (so no
# image_slug). See pantechdynamics_apps for the slugs, minimum plans and ports.
# For an app whose first visitor becomes the administrator, set
# admin_access_cidr to your own public address: until you open the admin page,
# only that address reaches it and SSH. The generated password of a
# "preseeded" app is never read by Terraform; reveal it once in the console.
resource "pantechdynamics_instance" "blog" {
  name       = "blog-1"
  plan_slug  = "individual"
  app_slug   = "wordpress"
  ssh_key_id = pantechdynamics_ssh_key.admin.id

  app_settings = {
    admin_access_cidr = "203.0.113.7"
    domain            = "blog.example.com"
  }
}

output "blog_url" {
  value = pantechdynamics_instance.blog.app.url
}

# A one-click app in a VPC subnet. A subnet rule admits traffic to every server
# in the subnet, not only the app's, so nothing is opened for the app and the
# provider never adds subnet rules: app.required_subnet_rules lists what the app
# needs, with present = false for the rules still missing. Safest is a subnet of
# the app's own, as here; then add the missing rules yourself. To have Pantech
# add exactly the missing rules instead, once you accept the subnet-wide effect,
# run "pantech vm app subnet-rules <vm> --acknowledge-subnet-wide", or call
# POST /public/v1/instances/{instance_id}/app/subnet-rules with
# {"acknowledge_subnet_wide": true}. Rules added that way are removed with the
# instance; rules you add here stay under Terraform.
# resource "pantechdynamics_instance" "vpc_blog" {
#   name       = "vpc-blog-1"
#   plan_slug  = "individual"
#   ssh_key_id = pantechdynamics_ssh_key.admin.id
#   subnet_id  = pantechdynamics_subnet.vpc_blog.id
#   app_slug   = "wordpress"
#   app_settings = {
#     admin_email = "ops@example.com"
#     public_ip   = true # a static address, billed; it opens nothing by itself
#   }
# }
#
# resource "pantechdynamics_firewall_rule" "vpc_blog_https" {
#   subnet_id  = pantechdynamics_subnet.vpc_blog.id
#   number     = 5000
#   protocol   = "tcp"
#   port_start = 443
#   cidr       = "0.0.0.0/0"
# }
#
# output "vpc_blog_missing_subnet_rules" {
#   value = [for r in coalesce(pantechdynamics_instance.vpc_blog.app.required_subnet_rules, []) : r if !r.present]
# }
