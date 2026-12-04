# A secret, referenced by a document of a zitadel_release as ${{ GOOGLE_CLIENT_SECRET }}.
# value_wo is write-only: it is never stored in the Terraform state.
resource "zitadel_variable" "google_client_secret" {
  name             = "GOOGLE_CLIENT_SECRET"
  kind             = "primary"
  value_wo         = var.google_client_secret
  value_wo_version = "2026-12-01"
}

# Previews get a secret of their own, so they never hold the production one.
resource "zitadel_variable" "google_client_secret_preview" {
  name             = "GOOGLE_CLIENT_SECRET"
  kind             = "preview"
  value_wo         = var.google_client_secret_preview
  value_wo_version = "2026-12-01"
}

# A plain value, the same for primary origins and previews.
resource "zitadel_variable" "google_client_id" {
  for_each = toset(["primary", "preview"])

  name  = "GOOGLE_CLIENT_ID"
  kind  = each.key
  value = "1234567890-abc.apps.googleusercontent.com"
}

variable "google_client_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "google_client_secret_preview" {
  type      = string
  sensitive = true
  ephemeral = true
}
