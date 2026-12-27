# A custom image of a configured server, to launch identical instances from.
#
# 1. Build and harden one server (here with user data), then stop it: an image
#    is made from a stopped instance, or from a snapshot of its main disk.
# 2. Before stopping it, remove anything that must not be copied to every
#    instance: secrets, shell history, temporary credentials.
# 3. Launch new instances from the image with image_id.
resource "pantechdynamics_instance" "builder" {
  name          = "image-builder"
  plan_slug     = "individual"
  image_slug    = "ubuntu-24-04"
  ssh_key_id    = pantechdynamics_ssh_key.admin.id
  user_data     = file("${path.module}/harden.sh")
  desired_state = "stopped" # stop it once it is set up
}

resource "pantechdynamics_image" "golden" {
  name               = "web-golden-2026-12"
  description        = "Ubuntu 24.04 + nginx, hardened"
  source_instance_id = pantechdynamics_instance.builder.id

  timeouts = {
    create = "60m"
  }
}

# Or image a running server without stopping it, from a snapshot of its
# main disk.
# resource "pantechdynamics_image" "from_snapshot" {
#   name               = "web-golden-snap"
#   source_snapshot_id = pantechdynamics_snapshot.web_root.id
# }

resource "pantechdynamics_instance" "web" {
  count      = 3
  name       = "web-${count.index + 1}"
  plan_slug  = "individual"
  image_id   = pantechdynamics_image.golden.id
  ssh_key_id = pantechdynamics_ssh_key.admin.id
}

output "image_size_gib" {
  value = ceil(pantechdynamics_image.golden.size_bytes / 1073741824)
}
