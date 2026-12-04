# Makes the release live on every primary origin. A changed release, a
# deployment made outside Terraform, or a new primary origin deploys it again.
resource "zitadel_deployment" "primary" {
  release_id = zitadel_release.shop.id
  message    = "Deployed by Terraform"

  # The variables the release references must exist before it is deployed.
  depends_on = [
    zitadel_variable.google_client_id["primary"],
    zitadel_variable.google_client_secret,
  ]

  # Deploy to a new primary origin in the same apply that adds it.
  lifecycle {
    replace_triggered_by = [zitadel_project_origin.app]
  }
}

# A preview of the same release, for a pull request. It needs the preview
# value of every variable the release references.
resource "zitadel_deployment" "pr_42" {
  release_id   = zitadel_release.shop.id
  preview_urls = ["https://pr-42.preview.shop.example.com"]
  ttl          = "P7D"
  depends_on = [
    zitadel_project_origin.previews,
    zitadel_variable.google_client_id["preview"],
    zitadel_variable.google_client_secret_preview,
  ]
}
