# Block anonymous public access across every object storage bucket in the
# organization. Declare this resource at most once per organization. Destroying
# it removes it from state and leaves the setting as configured.
resource "pantechdynamics_object_storage_settings" "this" {
  block_public_access = true
}
