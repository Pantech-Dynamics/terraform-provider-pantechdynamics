# One file, written inline.
resource "pantechdynamics_function" "hello" {
  name            = "hello"
  zone_id         = "af-abj-1"
  auth            = "public"
  runtime         = "nodejs24"
  source_filename = "index.mjs"
  source_code     = <<-JS
    export async function handler(event) {
      return { status: 200, body: "hello " + (event.query?.name ?? "world") };
    }
  JS
}

# A folder zipped, with its dependencies installed when it builds.
data "archive_file" "api" {
  type        = "zip"
  source_dir  = "${path.module}/api"
  output_path = "${path.module}/api.zip"
}

resource "pantechdynamics_function" "api" {
  name            = "orders-api"
  zone_id         = "af-abj-1"
  runtime         = "go1.25"
  memory_mib      = 256
  timeout_seconds = 10
  source_zip      = data.archive_file.api.output_path
  source_zip_hash = data.archive_file.api.output_base64sha256

  environment        = { API_URL = "https://example.com" }
  secret_environment = { DATABASE_PASSWORD = var.database_password }
}

variable "database_password" {
  type      = string
  sensitive = true
}

output "hello_url" {
  value = pantechdynamics_function.hello.url
}
