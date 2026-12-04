resource "zitadel_user" "ada" {
  # The schema revision the release pins for the human-user schema.
  schema = zitadel_release.shop.revision_ids["schema/human-user"]
  attributes = jsonencode({
    email = "ada@example.com"
  })
}
