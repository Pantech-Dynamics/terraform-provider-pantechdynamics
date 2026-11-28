# List buckets shared with your organization by other Pantech Dynamics
# organizations.
data "pantechdynamics_shared_buckets" "all" {}

output "shared_bucket_refs" {
  value = [for b in data.pantechdynamics_shared_buckets.all.buckets : b.s3_bucket_ref]
}
